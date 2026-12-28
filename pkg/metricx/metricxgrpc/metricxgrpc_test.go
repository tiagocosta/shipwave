package metricxgrpc

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/metricx"
	"github.com/tiagocosta/shipwave/pkg/metricx/metrictest"
	"github.com/tiagocosta/shipwave/pkg/tracex"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// The names of the durations of the calls in the semantic conventions.
const (
	rpcServerDuration = "rpc.server.call.duration"
	rpcClientDuration = "rpc.client.call.duration"
)

type echoAPI interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
}

// echoServiceDesc is a gRPC service written by hand, so the tests need no
// .proto file. Echo answers its value, "notfound" fails with NotFound, and
// spanned tells whether its context has a recording span.
var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: "shipwave.test.Echo",
	HandlerType: (*echoAPI)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			return srv.(*echoServer).Echo(ctx, in)
		},
	}},
}

type echoServer struct {
	recording bool
}

func (s *echoServer) Echo(ctx context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	s.recording = trace.SpanFromContext(ctx).IsRecording()
	if in.GetValue() == "notfound" {
		return nil, status.Error(codes.NotFound, "no such thing")
	}
	return in, nil
}

type grpcTestSuite struct {
	suite.Suite
	provider *metricx.Provider
	measures *metrictest.Recorder
	echo     *echoServer
}

func TestGRPCTestSuite(t *testing.T) {
	suite.Run(t, new(grpcTestSuite))
}

func (suite *grpcTestSuite) SetupTest() {
	suite.provider, suite.measures = metrictest.New(suite.T())
	suite.echo = &echoServer{}
}

// dial serves the echo and health services with serverOpts and returns a
// client connection with dialOpts.
func (suite *grpcTestSuite) dial(serverOpts []grpc.ServerOption, dialOpts ...grpc.DialOption) *grpc.ClientConn {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	server := grpc.NewServer(serverOpts...)
	server.RegisterService(&echoServiceDesc, suite.echo)
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), append(dialOpts, grpc.WithTransportCredentials(insecure.NewCredentials()))...)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return conn
}

func call(conn *grpc.ClientConn, value string) error {
	return conn.Invoke(context.Background(), "/shipwave.test.Echo/Echo", wrapperspb.String(value), new(wrapperspb.StringValue))
}

// points returns the points of the histogram called name, by status code
// (rpc.status_code, such as "OK").
func (suite *grpcTestSuite) points(name string) map[any]metrictest.HistogramPoint {
	out := map[any]metrictest.HistogramPoint{}
	for _, point := range suite.measures.Histogram(name) {
		out[point.Attrs["rpc.status_code"]] = point
	}
	return out
}

func (suite *grpcTestSuite) Test_GivenCalls_WhenServed_ThenTheServerMeasuresThemByMethodAndCode() {
	conn := suite.dial([]grpc.ServerOption{Server(suite.provider)})

	suite.Require().NoError(call(conn, "hi"))
	suite.Require().NoError(call(conn, "hi"))
	suite.Require().Error(call(conn, "notfound"))

	points := suite.points(rpcServerDuration)
	suite.Require().Len(points, 2, "%v", suite.measures.Metrics())
	suite.Equal(map[string]any{"rpc.system.name": "grpc", "rpc.method": "shipwave.test.Echo/Echo", "rpc.status_code": "OK"},
		points["OK"].Attrs)
	suite.Equal(uint64(2), points["OK"].Count)
	suite.Equal(uint64(1), points["NOT_FOUND"].Count)
}

func (suite *grpcTestSuite) Test_GivenCalls_WhenMade_ThenTheClientMeasuresThem() {
	conn := suite.dial(nil, Client(suite.provider))

	suite.Require().NoError(call(conn, "hi"))

	points := suite.points(rpcClientDuration)
	suite.Require().Len(points, 1, "%v", suite.measures.Metrics())
	suite.Equal("shipwave.test.Echo/Echo", points["OK"].Attrs["rpc.method"])
}

// The probes and tools check the health all the time: those calls are not
// measured.
func (suite *grpcTestSuite) Test_GivenAHealthCheck_WhenServed_ThenItIsNotMeasured() {
	conn := suite.dial([]grpc.ServerOption{Server(suite.provider)})

	_, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})

	suite.Require().NoError(err)
	suite.Empty(suite.points(rpcServerDuration))
}

// With the tracing too, the handler runs in the span of the tracing: the
// measures make no span of their own.
func (suite *grpcTestSuite) Test_GivenTheTracingToo_WhenServed_ThenTheHandlerRunsInTheTracingSpan() {
	spans := tracetest.NewSpanRecorder()
	tracing := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	conn := suite.dial(
		[]grpc.ServerOption{Server(suite.provider), tracex.GRPCServer(tracing)},
		Client(suite.provider), tracex.GRPCClient(tracing))

	suite.Require().NoError(call(conn, "hi"))

	suite.True(suite.echo.recording, "the span of the tracing")
	suite.Require().Len(spans.Ended(), 2, "the client and the server spans, none of the measures")
	suite.Equal(spans.Ended()[0].SpanContext().TraceID(), spans.Ended()[1].SpanContext().TraceID(),
		"the trace went from the client to the server")
	suite.NotEmpty(suite.points(rpcServerDuration))
}
