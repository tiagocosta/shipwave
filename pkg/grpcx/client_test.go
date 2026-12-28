package grpcx

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/internal/testcerts"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// echoAPI is a gRPC service written by hand (as protoc would generate it), so
// the tests need no .proto file. Echo answers "echo: <value>"; the value
// "slow" takes slowEchoDelay, and "big" answers 2 MB. The Wait stream blocks
// until the call is canceled.
type echoAPI interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	Wait(grpc.ServerStream) error
}

const (
	echoServiceName = "shipwave.test.Echo"
	slowEchoDelay   = 300 * time.Millisecond
)

var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: echoServiceName,
	HandlerType: (*echoAPI)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			return srv.(echoAPI).Echo(ctx, in)
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Wait",
		ServerStreams: true,
		Handler:       func(srv any, stream grpc.ServerStream) error { return srv.(echoAPI).Wait(stream) },
	}},
}

type echoServer struct {
	// waiting receives a value when a Wait stream starts.
	waiting chan struct{}
	// calls counts the Echo calls.
	calls atomic.Int64
}

func (s *echoServer) Echo(_ context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	s.calls.Add(1)
	switch in.GetValue() {
	case "slow":
		time.Sleep(slowEchoDelay)
	case "big":
		return wrapperspb.String(strings.Repeat("a", 2<<20)), nil
	}
	return wrapperspb.String("echo: " + in.GetValue()), nil
}

func (s *echoServer) Wait(stream grpc.ServerStream) error {
	s.waiting <- struct{}{}
	<-stream.Context().Done()
	return stream.Context().Err()
}

type clientTestSuite struct {
	suite.Suite
	certs testcerts.Certs
}

func TestClientTestSuite(t *testing.T) {
	suite.Run(t, new(clientTestSuite))
}

func (suite *clientTestSuite) SetupTest() {
	suite.certs = testcerts.New(suite.T())
}

// startEcho serves the echo service on a free port of 127.0.0.1, with the
// given server options (such as TLS), until the test ends.
func (suite *clientTestSuite) startEcho(opts ...grpc.ServerOption) (string, *echoServer) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	server := grpc.NewServer(opts...)
	srv := &echoServer{waiting: make(chan struct{}, 10)}
	server.RegisterService(&echoServiceDesc, srv)
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)
	return lis.Addr().String(), srv
}

// serverTLS returns the server credentials of the test certificates; with
// clientCA, clients must present a certificate signed by the CA.
func (suite *clientTestSuite) serverTLS(clientCA bool) grpc.ServerOption {
	return grpc.Creds(credentials.NewTLS(suite.certs.ServerTLS(suite.T(), clientCA)))
}

func (suite *clientTestSuite) client(s ClientSettings, opts ...grpc.DialOption) *grpc.ClientConn {
	conn, err := NewClient(s, opts...)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return conn
}

// callEcho calls Echo through conn with ctx (no deadline unless ctx has one).
func callEcho(ctx context.Context, conn grpc.ClientConnInterface, value string) (string, error) {
	out := new(wrapperspb.StringValue)
	err := conn.Invoke(ctx, "/"+echoServiceName+"/Echo", wrapperspb.String(value), out)
	return out.GetValue(), err
}

func (suite *clientTestSuite) Test_GivenAPlainTextServer_WhenCalled_ThenAnswers() {
	addr, _ := suite.startEcho()

	got, err := callEcho(context.Background(), suite.client(ClientSettings{Target: addr}), "hi")

	suite.Require().NoError(err)
	suite.Equal("echo: hi", got)
}

func (suite *clientTestSuite) Test_GivenATimeout_WhenACallHasNoDeadline_ThenItGetsTheTimeout() {
	addr, _ := suite.startEcho()
	conn := suite.client(ClientSettings{Target: addr, Timeout: 100 * time.Millisecond})

	_, err := callEcho(context.Background(), conn, "slow")

	suite.Equal(codes.DeadlineExceeded, status.Code(err))
}

func (suite *clientTestSuite) Test_GivenATimeout_WhenTheContextHasADeadline_ThenItIsKept() {
	addr, _ := suite.startEcho()
	conn := suite.client(ClientSettings{Target: addr, Timeout: 100 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := callEcho(ctx, conn, "slow")

	suite.NoError(err)
}

func (suite *clientTestSuite) Test_GivenNoTimeout_WhenASlowCall_ThenItFinishes() {
	addr, _ := suite.startEcho()

	_, err := callEcho(context.Background(), suite.client(ClientSettings{Target: addr}), "slow")

	suite.NoError(err)
}

func (suite *clientTestSuite) Test_GivenATimeout_WhenAStreamRunsLonger_ThenItIsNotCut() {
	addr, srv := suite.startEcho()
	conn := suite.client(ClientSettings{Target: addr, Timeout: 100 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/"+echoServiceName+"/Wait")
	suite.Require().NoError(err)
	suite.Require().NoError(stream.CloseSend())
	<-srv.waiting

	recv := make(chan error, 1)
	go func() { recv <- stream.RecvMsg(new(wrapperspb.StringValue)) }()
	select {
	case err := <-recv:
		suite.FailNow("the stream ended", "error: %v", err)
	case <-time.After(400 * time.Millisecond):
	}

	cancel()
	suite.Equal(codes.Canceled, status.Code(<-recv))
}

func (suite *clientTestSuite) Test_GivenAMaxRecvMsgSize_WhenTheAnswerIsLarger_ThenTheCallFails() {
	addr, _ := suite.startEcho()

	_, err := callEcho(context.Background(), suite.client(ClientSettings{Target: addr, MaxRecvMsgSize: 1 << 20}), "big")
	suite.Equal(codes.ResourceExhausted, status.Code(err), "the answer is over 1 MB")

	_, err = callEcho(context.Background(), suite.client(ClientSettings{Target: addr, MaxRecvMsgSize: 4 << 20}), "big")
	suite.NoError(err)
}

func (suite *clientTestSuite) Test_GivenTLS_WhenTheServerIsTrusted_ThenTheCallsWork() {
	addr, _ := suite.startEcho(suite.serverTLS(false))

	got, err := callEcho(context.Background(), suite.client(ClientSettings{
		Target: addr, TLSEnabled: true, TLSCAFile: suite.certs.CAFile,
	}), "secure")
	suite.Require().NoError(err)
	suite.Equal("echo: secure", got)

	_, err = callEcho(context.Background(), suite.client(ClientSettings{Target: addr}), "plain")
	suite.Equal(codes.Unavailable, status.Code(err), "TLS off cannot talk to a TLS server")

	_, err = callEcho(context.Background(), suite.client(ClientSettings{Target: addr, TLSEnabled: true}), "untrusted")
	suite.Equal(codes.Unavailable, status.Code(err), "the test CA is not one of the system's")
}

func (suite *clientTestSuite) Test_GivenMutualTLS_WhenTheClientHasACertificate_ThenTheCallsWork() {
	addr, _ := suite.startEcho(suite.serverTLS(true))

	got, err := callEcho(context.Background(), suite.client(ClientSettings{
		Target: addr, TLSEnabled: true, TLSCAFile: suite.certs.CAFile,
		TLSCertFile: suite.certs.ClientCert, TLSKeyFile: suite.certs.ClientKey,
	}), "mtls")
	suite.Require().NoError(err)
	suite.Equal("echo: mtls", got)

	_, err = callEcho(context.Background(), suite.client(ClientSettings{
		Target: addr, TLSEnabled: true, TLSCAFile: suite.certs.CAFile,
	}), "no cert")
	suite.Error(err, "the server requires a client certificate")
}

// twoServerTarget registers a resolver that resolves its target to two echo
// servers, and returns the target and the servers.
func (suite *clientTestSuite) twoServerTarget(scheme string) (string, *echoServer, *echoServer) {
	addr1, srv1 := suite.startEcho()
	addr2, srv2 := suite.startEcho()
	r := manual.NewBuilderWithScheme(scheme)
	r.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: addr1}, {Addr: addr2}}})
	resolver.Register(r)
	return scheme + ":///echo", srv1, srv2
}

func (suite *clientTestSuite) Test_GivenTwoAddresses_WhenCalled_ThenTheLoadBalancingIsUsed() {
	suffix := fmt.Sprint(time.Now().UnixNano())
	rrTarget, rr1, rr2 := suite.twoServerTarget("shipwaverr" + suffix)
	pfTarget, pf1, pf2 := suite.twoServerTarget("shipwavepf" + suffix)
	rr := suite.client(ClientSettings{Target: rrTarget})
	pf := suite.client(ClientSettings{Target: pfTarget, LoadBalancing: LoadBalancingPickFirst})

	for range 10 {
		_, err := callEcho(context.Background(), rr, "x")
		suite.Require().NoError(err)
		_, err = callEcho(context.Background(), pf, "x")
		suite.Require().NoError(err)
	}

	suite.Positive(rr1.calls.Load(), "round_robin (the default) uses every address")
	suite.Positive(rr2.calls.Load(), "round_robin (the default) uses every address")
	suite.Equal(int64(10), max(pf1.calls.Load(), pf2.calls.Load()), "pick_first uses one address")
}

func (suite *clientTestSuite) Test_GivenAppInterceptors_WhenCalled_ThenTheyRunInOrderAfterTheTimeout() {
	addr, _ := suite.startEcho()
	var mu sync.Mutex
	var calls []string
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, s)
	}
	conn := suite.client(ClientSettings{Target: addr, Timeout: 5 * time.Second},
		grpc.WithChainUnaryInterceptor(
			func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
				_, hasDeadline := ctx.Deadline()
				record(fmt.Sprintf("first %s deadline=%v", method, hasDeadline))
				return invoker(ctx, method, req, reply, cc, opts...)
			},
			func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
				record("second")
				return invoker(ctx, method, req, reply, cc, opts...)
			},
		),
		grpc.WithChainStreamInterceptor(
			func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
				record("stream " + method)
				return streamer(ctx, desc, cc, method, opts...)
			},
		),
	)

	_, err := callEcho(context.Background(), conn, "x")
	suite.Require().NoError(err)
	ctx, cancel := context.WithCancel(context.Background())
	_, err = conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/"+echoServiceName+"/Wait")
	cancel()
	suite.Require().NoError(err)

	mu.Lock()
	defer mu.Unlock()
	suite.Equal([]string{
		"first /shipwave.test.Echo/Echo deadline=true", "second",
		"stream /shipwave.test.Echo/Wait",
	}, calls)
}

func (suite *clientTestSuite) Test_GivenInvalidSettings_WhenNewClient_ThenFails() {
	missing := suite.T().TempDir() + "/missing.crt"
	cases := map[string]struct {
		settings ClientSettings
		want     string
	}{
		"unknown load balancing": {
			ClientSettings{Target: "b:1", LoadBalancing: "random"},
			`load balancing "random": use round_robin or pick_first`,
		},
		"keepalive too short": {
			ClientSettings{Target: "b:1", KeepaliveTime: 9 * time.Second},
			"keepalive time 9s: must be 0 (off) or at least 10s",
		},
		"negative keepalive": {
			ClientSettings{Target: "b:1", KeepaliveTime: -time.Second},
			"keepalive time -1s: must be 0 (off) or at least 10s",
		},
		"CA with TLS off": {
			ClientSettings{Target: "b:1", TLSCAFile: "ca.crt"},
			"TLS files set with TLS off",
		},
		"certificate with TLS off": {
			ClientSettings{Target: "b:1", TLSCertFile: "me.crt"},
			"TLS files set with TLS off",
		},
		"key with TLS off": {
			ClientSettings{Target: "b:1", TLSKeyFile: "me.key"},
			"TLS files set with TLS off",
		},
		"missing CA": {
			ClientSettings{Target: "b:1", TLSEnabled: true, TLSCAFile: missing},
			"read CA",
		},
		"certificate without its key": {
			ClientSettings{Target: "b:1", TLSEnabled: true, TLSCertFile: suite.certs.ClientCert},
			"load certificate",
		},
	}

	for name, tc := range cases {
		conn, err := NewClient(tc.settings)

		suite.Nil(conn, name)
		suite.Require().Error(err, name)
		suite.Contains(err.Error(), tc.want, name)
	}
}

func (suite *clientTestSuite) Test_GivenTheKeepaliveMinimum_WhenNewClient_ThenSucceeds() {
	conn := suite.client(ClientSettings{Target: "b:1", KeepaliveTime: MinClientKeepaliveTime})

	suite.NotNil(conn)
}
