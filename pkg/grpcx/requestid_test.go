package grpcx

import (
	"context"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var newID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// requestIDTestSuite checks the request id and the log of the calls through a
// real server, chained as the app does, and a client of NewClient.
type requestIDTestSuite struct {
	suite.Suite
	logs *logtest.Recorder
	// fail is the error of the next call, after the interceptors
	fail error

	mu sync.Mutex
	// ctx is the context the service got in the last call
	ctx context.Context
}

func TestRequestIDTestSuite(t *testing.T) {
	suite.Run(t, new(requestIDTestSuite))
}

func (suite *requestIDTestSuite) SetupTest() {
	suite.fail = nil
	suite.ctx = nil
}

// served is the context the service got in the last call.
func (suite *requestIDTestSuite) served() context.Context {
	suite.mu.Lock()
	defer suite.mu.Unlock()
	return suite.ctx
}

// connect starts a server with the interceptors of the app and the standard
// health service, and returns a client of NewClient to it.
func (suite *requestIDTestSuite) connect() healthpb.HealthClient {
	log, logs := logtest.New()
	suite.logs = logs
	capture := func(ctx context.Context) {
		suite.mu.Lock()
		suite.ctx = ctx
		suite.mu.Unlock()
	}
	server := grpc.NewServer(
		grpc.ChainUnaryInterceptor(RequestIDUnary(), LoggerUnary(log, logx.Requests{}), RecoveryUnary(log),
			func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				capture(ctx)
				if suite.fail != nil {
					return nil, suite.fail
				}
				return handler(ctx, req)
			}),
		grpc.ChainStreamInterceptor(RequestIDStream(), LoggerStream(log, logx.Requests{}), RecoveryStream(log),
			func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
				capture(ss.Context())
				return handler(srv, ss)
			}),
	)
	healthpb.RegisterHealthServer(server, health.NewServer())
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)

	conn, err := NewClient(ClientSettings{Target: "passthrough:///" + lis.Addr().String(), Timeout: 5 * time.Second})
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return healthpb.NewHealthClient(conn)
}

// check calls the health check with ctx, and returns the request id of the
// response header.
func (suite *requestIDTestSuite) check(client healthpb.HealthClient, ctx context.Context) (string, error) {
	var header metadata.MD
	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.Header(&header))
	if values := header.Get(requestid.MetadataKey); len(values) == 1 {
		return values[0], err
	}
	return "", err
}

func (suite *requestIDTestSuite) Test_GivenACallWithARequestID_WhenServed_ThenTheServiceAndItsLogsHaveIt() {
	client := suite.connect()

	echoed, err := suite.check(client, requestid.With(context.Background(), "r-1"))

	suite.Require().NoError(err)
	suite.Equal("r-1", echoed, "sent back in the header")
	id, _ := requestid.From(suite.served())
	suite.Equal("r-1", id, "sent by the client and read by the server")
	suite.Equal([]slog.Attr{slog.String("request_id", "r-1")}, logx.Attrs(suite.served()), "in the log scope")
	suite.Require().Equal(1, suite.logs.Count("grpc request"))
	record := suite.find(suite.logs, "grpc request")
	suite.Equal(slog.LevelInfo, record.Level)
	suite.Equal("/grpc.health.v1.Health/Check", record.Attrs["method"])
	suite.Equal("OK", record.Attrs["code"])
	suite.Equal("r-1", record.Attrs["request_id"])
	suite.Equal("127.0.0.1", record.Attrs["ip"])
	suite.IsType(float64(0), record.Attrs["duration_ms"])
}

func (suite *requestIDTestSuite) Test_GivenACallWithoutAValidRequestID_WhenServed_ThenItGetsANewOne() {
	client := suite.connect()

	for name, ctx := range map[string]context.Context{
		"none":    context.Background(),
		"invalid": metadata.AppendToOutgoingContext(context.Background(), requestid.MetadataKey, `bad "id"`),
		"too long": metadata.AppendToOutgoingContext(context.Background(), requestid.MetadataKey,
			strings.Repeat("a", requestid.MaxLength+1)),
	} {
		echoed, err := suite.check(client, ctx)

		suite.Require().NoError(err, name)
		suite.Regexp(newID, echoed, name)
		id, _ := requestid.From(suite.served())
		suite.Equal(echoed, id, name)
	}
}

func (suite *requestIDTestSuite) Test_GivenACallThatSetsTheMetadata_WhenSent_ThenTheClientKeepsIt() {
	client := suite.connect()
	ctx := requestid.With(context.Background(), "from-context")
	ctx = metadata.AppendToOutgoingContext(ctx, requestid.MetadataKey, "explicit")

	echoed, err := suite.check(client, ctx)

	suite.Require().NoError(err)
	suite.Equal("explicit", echoed)
	md, _ := metadata.FromIncomingContext(suite.served())
	suite.Equal([]string{"explicit"}, md.Get(requestid.MetadataKey), "sent once")
}

func (suite *requestIDTestSuite) Test_GivenAFailedCall_WhenLogged_ThenTheRecordHasItsCode() {
	client := suite.connect()

	for _, tc := range []struct {
		fail error
		code codes.Code
	}{
		{status.Error(codes.NotFound, "no such thing"), codes.NotFound},
		{status.Error(codes.PermissionDenied, "denied"), codes.PermissionDenied},
	} {
		suite.logs.Reset()
		suite.fail = tc.fail

		echoed, err := suite.check(client, requestid.With(context.Background(), "r-2"))

		suite.Equal(tc.code, status.Code(err))
		suite.Equal("r-2", echoed, "the header goes with the error too")
		suite.Equal(tc.code.String(), suite.find(suite.logs, "grpc request").Attrs["code"])
	}
}

func (suite *requestIDTestSuite) Test_GivenAPanic_WhenLogged_ThenTheRecordHasInternalAndThePanicTheRequestID() {
	log, logs := logtest.New()
	intercept := grpcChain(RequestIDUnary(), LoggerUnary(log, logx.Requests{}), RecoveryUnary(log))
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(requestid.MetadataKey, "r-3"))

	_, err := intercept(ctx, "req", &grpc.UnaryServerInfo{FullMethod: "/shop.Orders/Create"},
		func(context.Context, any) (any, error) { panic("boom") })

	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("Internal", suite.find(logs, "grpc request").Attrs["code"], "the logger is outside the recovery")
	suite.Equal("r-3", suite.find(logs, "grpc panic").Attrs["request_id"])
}

func (suite *requestIDTestSuite) Test_GivenOnlyTheFailedCalls_WhenServed_ThenTheFineAndFastOnesAreLeftOut() {
	which := logx.Requests{Mode: logx.FailedRequests, Slow: 20 * time.Millisecond}
	cases := map[string]struct {
		code   codes.Code
		wait   time.Duration
		logged bool
	}{
		"OK":                {codes.OK, 0, false},
		"NotFound":          {codes.NotFound, 0, false},
		"InvalidArgument":   {codes.InvalidArgument, 0, false},
		"ResourceExhausted": {codes.ResourceExhausted, 0, false},
		"Unauthenticated":   {codes.Unauthenticated, 0, false},
		"Canceled":          {codes.Canceled, 0, false},
		"Unknown":           {codes.Unknown, 0, true},
		"Internal":          {codes.Internal, 0, true},
		"Unavailable":       {codes.Unavailable, 0, true},
		"DataLoss":          {codes.DataLoss, 0, true},
		"DeadlineExceeded":  {codes.DeadlineExceeded, 0, true},
		"Unimplemented":     {codes.Unimplemented, 0, true},
		"slow OK":           {codes.OK, 25 * time.Millisecond, true},
	}
	for name, tc := range cases {
		log, logs := logtest.New()
		_, _ = LoggerUnary(log, which)(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: "/shop.Orders/Get"},
			func(context.Context, any) (any, error) {
				time.Sleep(tc.wait)
				return nil, status.Error(tc.code, "x")
			})

		suite.Len(logs.Records(), map[bool]int{true: 1, false: 0}[tc.logged], name)
	}
}

func (suite *requestIDTestSuite) Test_GivenNoRequests_WhenAStreamFails_ThenNothingIsLogged() {
	log, logs := logtest.New()
	err := LoggerStream(log, logx.Requests{Mode: logx.NoRequests})(nil, &fakeStream{ctx: context.Background()},
		&grpc.StreamServerInfo{FullMethod: "/shop.Orders/Watch"},
		func(any, grpc.ServerStream) error { return status.Error(codes.Internal, "x") })

	suite.Equal(codes.Internal, status.Code(err))
	suite.Empty(logs.Records())
}

func (suite *requestIDTestSuite) Test_GivenAStream_WhenServed_ThenItHasTheRequestIDAndIsLoggedWhenItEnds() {
	client := suite.connect()
	ctx, cancel := context.WithCancel(requestid.With(context.Background(), "r-4"))
	defer cancel()

	stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
	suite.Require().NoError(err)
	_, err = stream.Recv()
	suite.Require().NoError(err)
	header, err := stream.Header()
	suite.Require().NoError(err)

	suite.Equal([]string{"r-4"}, header.Get(requestid.MetadataKey))
	id, _ := requestid.From(suite.served())
	suite.Equal("r-4", id)
	suite.Zero(suite.logs.Count("grpc request"), "not before the stream ends")

	cancel()
	suite.Eventually(func() bool { return suite.logs.Count("grpc request") == 1 }, 5*time.Second, 10*time.Millisecond)
	record := suite.find(suite.logs, "grpc request")
	suite.Equal("/grpc.health.v1.Health/Watch", record.Attrs["method"])
	suite.Equal("Canceled", record.Attrs["code"])
	suite.Equal("r-4", record.Attrs["request_id"])
}

func (suite *requestIDTestSuite) Test_GivenAContextWithoutPeer_WhenPeerIP_ThenEmpty() {
	suite.Empty(peerIP(context.Background()))
}

// find returns the record of message, which must be logged.
func (suite *requestIDTestSuite) find(logs *logtest.Recorder, message string) logtest.Record {
	record, ok := logs.Find(message)
	suite.Require().True(ok, message)
	return record
}

// grpcChain chains unary server interceptors, the first outermost, as
// grpc.ChainUnaryInterceptor does.
func grpcChain(interceptors ...grpc.UnaryServerInterceptor) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		next := handler
		for _, interceptor := range slices.Backward(interceptors) {
			inner := next
			next = func(ctx context.Context, req any) (any, error) { return interceptor(ctx, req, info, inner) }
		}
		return next(ctx, req)
	}
}

// fakeStream is a server stream with ctx as its context.
type fakeStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *fakeStream) Context() context.Context { return s.ctx }
