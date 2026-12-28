package grpcauth

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// echoAPI is a gRPC service written by hand (as protoc would generate it), so
// the tests need no .proto file. Echo and the Watch stream answer the
// identity in the context of the call, or "anonymous".
type echoAPI interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	Watch(grpc.ServerStream) error
}

const echoServiceName = "shipwave.test.Echo"

var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: echoServiceName,
	HandlerType: (*echoAPI)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			call := func(ctx context.Context, req any) (any, error) {
				return srv.(echoAPI).Echo(ctx, req.(*wrapperspb.StringValue))
			}
			if interceptor == nil {
				return call(ctx, in)
			}
			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + echoServiceName + "/Echo"}, call)
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Watch",
		ServerStreams: true,
		Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(echoAPI).Watch(stream) },
	}},
}

type identityKey struct{}

func identity(ctx context.Context) string {
	if id, ok := ctx.Value(identityKey{}).(string); ok {
		return id
	}
	return "anonymous"
}

type echoServer struct{}

func (echoServer) Echo(ctx context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	return wrapperspb.String(identity(ctx) + ": " + in.GetValue()), nil
}

func (echoServer) Watch(stream grpc.ServerStream) error {
	return stream.SendMsg(wrapperspb.String(identity(stream.Context())))
}

type grpcauthTestSuite struct {
	suite.Suite
	// tokens are the tokens the authenticator received.
	mu     sync.Mutex
	tokens []string
	// authErr is the error the authenticator returns; with none, it puts the
	// identity "user-<token>" in the context.
	authErr error
	// nilContext makes the authenticator return a nil context.
	nilContext bool
}

func TestGrpcauthTestSuite(t *testing.T) {
	suite.Run(t, new(grpcauthTestSuite))
}

func (suite *grpcauthTestSuite) SetupTest() {
	suite.tokens, suite.authErr, suite.nilContext = nil, nil, false
}

func (suite *grpcauthTestSuite) authenticate(ctx context.Context, token string) (context.Context, error) {
	suite.mu.Lock()
	suite.tokens = append(suite.tokens, token)
	suite.mu.Unlock()
	if suite.authErr != nil {
		return nil, suite.authErr
	}
	if suite.nilContext {
		return nil, nil
	}
	return context.WithValue(ctx, identityKey{}, "user-"+token), nil
}

func (suite *grpcauthTestSuite) received() []string {
	suite.mu.Lock()
	defer suite.mu.Unlock()
	return suite.tokens
}

// serve serves the echo service with rule, through the auth interceptors,
// until the test ends, and returns a client connection to it.
func (suite *grpcauthTestSuite) serve(rule Rule) *grpc.ClientConn {
	policy := NewPolicy()
	server := grpc.NewServer(
		grpc.ChainUnaryInterceptor(UnaryServerInterceptor(policy, suite.authenticate)),
		grpc.ChainStreamInterceptor(StreamServerInterceptor(policy, suite.authenticate)),
	)
	server.RegisterService(&echoServiceDesc, echoServer{})
	policy.Service(echoServiceName, rule)
	suite.Require().NoError(policy.Verify(server))

	lis := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return conn
}

// withToken returns a context sending the authorization metadata value.
func withToken(value string) context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), MetadataKey, value)
}

func callEcho(ctx context.Context, conn *grpc.ClientConn) (string, error) {
	out := new(wrapperspb.StringValue)
	err := conn.Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String("hi"), out)
	return out.GetValue(), err
}

func callWatch(ctx context.Context, conn *grpc.ClientConn) (string, error) {
	stream, err := conn.NewStream(ctx, &echoServiceDesc.Streams[0], "/"+echoServiceName+"/Watch")
	if err != nil {
		return "", err
	}
	if err := stream.SendMsg(wrapperspb.String("")); err != nil {
		return "", err
	}
	if err := stream.CloseSend(); err != nil {
		return "", err
	}
	out := new(wrapperspb.StringValue)
	err = stream.RecvMsg(out)
	return out.GetValue(), err
}

func (suite *grpcauthTestSuite) assertCode(err error, code codes.Code, message string) {
	st, ok := status.FromError(err)
	suite.Require().True(ok, "not a gRPC status: %v", err)
	suite.Equal(code, st.Code())
	suite.Equal(message, st.Message())
}

func (suite *grpcauthTestSuite) Test_GivenTheRules_WhenRequires_ThenTellsTheMethodsThatNeedAToken() {
	policy := NewPolicy()
	policy.Service("a.Required", Required)
	policy.Service("a.Public", Public)
	policy.Service("a.RequiredExcept", Required.Except("Login", "Signup"))
	policy.Service("a.PublicExcept", Public.Except("Delete"))

	for method, want := range map[string]bool{
		"/a.Required/Get":          true,
		"/a.Public/Get":            false,
		"/a.RequiredExcept/Get":    true,
		"/a.RequiredExcept/Login":  false,
		"/a.RequiredExcept/Signup": false,
		"/a.PublicExcept/Get":      false,
		"/a.PublicExcept/Delete":   true,
		"/a.Undeclared/Get":        true,
		"/a.Public":                true,
		"a.Public/Get":             false,
		"":                         true,
	} {
		suite.Equal(want, policy.Requires(method), method)
	}
}

func (suite *grpcauthTestSuite) Test_GivenARule_WhenExcept_ThenTheRuleItCameFromIsKept() {
	base := Required.Except("A")
	derived := base.Except("B")

	suite.True(base.requires("B"), "Except returns a copy")
	suite.False(derived.requires("A"))
	suite.False(derived.requires("B"))
	suite.True(Required.requires("A"), "Required is never changed")
	suite.False(Public.requires("A"), "Public is never changed")
}

func (suite *grpcauthTestSuite) Test_GivenEveryServiceDeclared_WhenVerify_ThenSucceeds() {
	server := grpc.NewServer()
	server.RegisterService(&echoServiceDesc, echoServer{})
	policy := NewPolicy()
	policy.Service(echoServiceName, Required.Except("Echo", "Watch"))

	suite.NoError(policy.Verify(server), "a stream is a method too")
}

func (suite *grpcauthTestSuite) Test_GivenPolicyMistakes_WhenVerify_ThenReportsEachOne() {
	server := grpc.NewServer()
	server.RegisterService(&echoServiceDesc, echoServer{})
	other := echoServiceDesc
	other.ServiceName = "shipwave.test.Other"
	server.RegisterService(&other, echoServer{})

	policy := NewPolicy()
	policy.Service("", Public)
	policy.Service(echoServiceName, Public.Except("Ecko"))
	policy.Service(echoServiceName, Required)
	policy.Service("shipwave.test.Missing", Required.Except("Gone"))

	suite.EqualError(policy.Verify(server), `auth policy declared for a service with no name
auth policy of service "shipwave.test.Echo" declared twice
service "shipwave.test.Other" has no auth policy: declare it with Policy.Service
auth policy of service "shipwave.test.Echo" names the method "Ecko", which the service does not have
auth policy of service "shipwave.test.Missing", which is not registered`)
	suite.False(policy.Requires("/"+echoServiceName+"/Echo"), "the first declaration stays")
}

func (suite *grpcauthTestSuite) Test_GivenNoPolicyOrAuthenticator_WhenCreatingTheInterceptors_ThenPanics() {
	suite.PanicsWithValue("grpcauth: nil policy", func() { UnaryServerInterceptor(nil, suite.authenticate) })
	suite.PanicsWithValue("grpcauth: nil authenticator", func() { UnaryServerInterceptor(NewPolicy(), nil) })
	suite.PanicsWithValue("grpcauth: nil policy", func() { StreamServerInterceptor(nil, suite.authenticate) })
	suite.PanicsWithValue("grpcauth: nil authenticator", func() { StreamServerInterceptor(NewPolicy(), nil) })
}

func (suite *grpcauthTestSuite) Test_GivenAPublicMethod_WhenCalledWithoutToken_ThenRunsUnauthenticated() {
	conn := suite.serve(Public)

	out, err := callEcho(context.Background(), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous: hi", out)

	out, err = callWatch(context.Background(), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous", out)

	out, err = callEcho(withToken("Bearer abc"), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous: hi", out, "a public method does not authenticate, even with a token")
	suite.Empty(suite.received())
}

func (suite *grpcauthTestSuite) Test_GivenAProtectedMethod_WhenCalledWithAValidToken_ThenTheHandlerGetsTheIdentity() {
	conn := suite.serve(Required)

	out, err := callEcho(withToken("Bearer abc"), conn)
	suite.Require().NoError(err)
	suite.Equal("user-abc: hi", out)

	out, err = callWatch(withToken("bearer   xyz "), conn)
	suite.Require().NoError(err)
	suite.Equal("user-xyz", out)
	suite.Equal([]string{"abc", "xyz"}, suite.received())
}

func (suite *grpcauthTestSuite) Test_GivenAProtectedMethod_WhenTheTokenIsMissingOrMalformed_ThenUnauthenticated() {
	conn := suite.serve(Required)

	for _, tc := range []struct {
		ctx     context.Context
		message string
	}{
		{context.Background(), "authorization metadata is required"},
		{metadata.AppendToOutgoingContext(context.Background(), MetadataKey, "Bearer a", MetadataKey, "Bearer b"),
			"only one authorization metadata is allowed"},
		{withToken("Bearer"), "invalid authorization metadata format"},
		{withToken("Bearer   "), "invalid authorization metadata format"},
		{withToken("Basic abc"), "invalid authorization metadata format"},
		{withToken("abc"), "invalid authorization metadata format"},
	} {
		_, err := callEcho(tc.ctx, conn)
		suite.assertCode(err, codes.Unauthenticated, tc.message)
		_, err = callWatch(tc.ctx, conn)
		suite.assertCode(err, codes.Unauthenticated, tc.message)
	}
	suite.Empty(suite.received(), "the authenticator is not called without a token")
}

func (suite *grpcauthTestSuite) Test_GivenTheExceptions_WhenCalled_ThenEachMethodFollowsItsRule() {
	conn := suite.serve(Required.Except("Watch"))

	_, err := callEcho(context.Background(), conn)
	suite.assertCode(err, codes.Unauthenticated, "authorization metadata is required")

	out, err := callWatch(context.Background(), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous", out)
}

func (suite *grpcauthTestSuite) Test_GivenTheAuthenticatorRefuses_WhenCalled_ThenTheClientGetsItsStatus() {
	conn := suite.serve(Required)
	suite.authErr = status.Error(codes.PermissionDenied, "account inactive")

	_, err := callEcho(withToken("Bearer abc"), conn)
	suite.assertCode(err, codes.PermissionDenied, "account inactive")
	_, err = callWatch(withToken("Bearer abc"), conn)
	suite.assertCode(err, codes.PermissionDenied, "account inactive")
}

func (suite *grpcauthTestSuite) Test_GivenTheAuthenticatorFails_WhenCalled_ThenTheCauseIsHidden() {
	conn := suite.serve(Required)
	suite.authErr = errors.New("database password is wrong")

	_, err := callEcho(withToken("Bearer abc"), conn)
	suite.assertCode(err, codes.Internal, "internal server error")
	_, err = callWatch(withToken("Bearer abc"), conn)
	suite.assertCode(err, codes.Internal, "internal server error")
}

func (suite *grpcauthTestSuite) Test_GivenTheAuthenticatorReturnsNoContext_WhenCalled_ThenTheCallKeepsItsOwn() {
	conn := suite.serve(Required)
	suite.nilContext = true

	out, err := callEcho(withToken("Bearer abc"), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous: hi", out)

	out, err = callWatch(withToken("Bearer abc"), conn)
	suite.Require().NoError(err)
	suite.Equal("anonymous", out)
}
