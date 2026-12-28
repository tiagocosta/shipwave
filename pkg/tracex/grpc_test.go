package tracex

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/grpcx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// echoAPI is a gRPC service written by hand, so the tests need no .proto
// file. Echo answers its value; "notfound" and "boom" fail with NotFound and
// Internal. Count streams one answer.
type echoAPI interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
}

var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: "shipwave.test.Echo",
	HandlerType: (*echoAPI)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/shipwave.test.Echo/Echo"}
			return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
				return srv.(echoAPI).Echo(ctx, req.(*wrapperspb.StringValue))
			})
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Count",
		ServerStreams: true,
		Handler: func(_ any, stream grpc.ServerStream) error {
			return stream.SendMsg(wrapperspb.String("1"))
		},
	}},
}

type echoServer struct{}

func (echoServer) Echo(_ context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	switch in.GetValue() {
	case "notfound":
		return nil, status.Error(grpccodes.NotFound, "no such thing")
	case "boom":
		return nil, status.Error(grpccodes.Internal, "internal error")
	}
	return in, nil
}

type grpcTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
	conn     *grpc.ClientConn
}

func TestGRPCTestSuite(t *testing.T) {
	suite.Run(t, new(grpcTestSuite))
}

// SetupTest serves the echo and health services traced, inside the request
// id interceptor as the app does, and dials them with a traced client.
func (suite *grpcTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	server := grpc.NewServer(
		GRPCServer(suite.provider),
		grpc.ChainUnaryInterceptor(grpcx.RequestIDUnary(), GRPCRequestIDUnary()),
		grpc.ChainStreamInterceptor(grpcx.RequestIDStream(), GRPCRequestIDStream()),
	)
	server.RegisterService(&echoServiceDesc, echoServer{})
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)

	suite.conn, err = grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()), GRPCClient(suite.provider))
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = suite.conn.Close() })
}

func (suite *grpcTestSuite) echo(ctx context.Context, value string) error {
	return suite.conn.Invoke(ctx, "/shipwave.test.Echo/Echo", wrapperspb.String(value), new(wrapperspb.StringValue))
}

// span returns the ended span of kind with name.
func (suite *grpcTestSuite) span(name string, kind trace.SpanKind) sdktrace.ReadOnlySpan {
	for _, span := range suite.spans.Ended() {
		if span.Name() == name && span.SpanKind() == kind {
			return span
		}
	}
	suite.FailNow("no span", "%s of kind %s in %d spans", name, kind, len(suite.spans.Ended()))
	return nil
}

func attrs(span sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	out := map[attribute.Key]attribute.Value{}
	for _, kv := range span.Attributes() {
		out[kv.Key] = kv.Value
	}
	return out
}

func (suite *grpcTestSuite) Test_GivenACallInsideASpan_WhenServed_ThenTheServerContinuesTheClientsTrace() {
	ctx, parent := suite.provider.Tracer("test").Start(context.Background(), "request")
	ctx = requestid.With(ctx, "rid-1")
	ctx = metadata.AppendToOutgoingContext(ctx, requestid.MetadataKey, "rid-1")

	suite.Require().NoError(suite.echo(ctx, "hi"))
	parent.End()

	client := suite.span("shipwave.test.Echo/Echo", trace.SpanKindClient)
	server := suite.span("shipwave.test.Echo/Echo", trace.SpanKindServer)
	suite.Equal(parent.SpanContext().SpanID(), client.Parent().SpanID(), "the client call is a child of the span of its ctx")
	suite.Equal(client.SpanContext().SpanID(), server.Parent().SpanID(), "the server continues it, from the metadata")
	suite.True(server.Parent().IsRemote())
	suite.Equal(parent.SpanContext().TraceID(), server.SpanContext().TraceID())
	suite.Equal("rid-1", attrs(server)["request_id"].AsString())
	suite.Equal(codes.Unset, server.Status().Code)
}

func (suite *grpcTestSuite) Test_GivenNoRequestID_WhenServed_ThenTheSpanHasTheNewOne() {
	var header metadata.MD
	suite.Require().NoError(suite.conn.Invoke(context.Background(), "/shipwave.test.Echo/Echo",
		wrapperspb.String("hi"), new(wrapperspb.StringValue), grpc.Header(&header)))

	server := suite.span("shipwave.test.Echo/Echo", trace.SpanKindServer)
	suite.Require().Len(header.Get(requestid.MetadataKey), 1)
	suite.Equal(header.Get(requestid.MetadataKey)[0], attrs(server)["request_id"].AsString())
}

func (suite *grpcTestSuite) Test_GivenAnErrorOfTheClient_WhenServed_ThenOnlyTheClientSpanIsAnError() {
	suite.Require().Error(suite.echo(context.Background(), "notfound"))

	suite.Equal(codes.Unset, suite.span("shipwave.test.Echo/Echo", trace.SpanKindServer).Status().Code, "NotFound is the client's")
	suite.Equal(codes.Error, suite.span("shipwave.test.Echo/Echo", trace.SpanKindClient).Status().Code, "the call failed")
}

func (suite *grpcTestSuite) Test_GivenAnInternalError_WhenServed_ThenTheServerSpanIsAnError() {
	suite.Require().Error(suite.echo(context.Background(), "boom"))

	server := suite.span("shipwave.test.Echo/Echo", trace.SpanKindServer)
	suite.Equal(codes.Error, server.Status().Code)
	suite.Equal("INTERNAL", attrs(server)["rpc.status_code"].AsString(), "the code of the call: %v", server.Attributes())
}

func (suite *grpcTestSuite) Test_GivenAStream_WhenServed_ThenItsSpanHasTheRequestID() {
	ctx := metadata.AppendToOutgoingContext(context.Background(), requestid.MetadataKey, "rid-2")
	stream, err := suite.conn.NewStream(ctx, &echoServiceDesc.Streams[0], "/shipwave.test.Echo/Count")
	suite.Require().NoError(err)
	suite.Require().NoError(stream.SendMsg(wrapperspb.String("")))
	suite.Require().NoError(stream.CloseSend())
	suite.Require().NoError(stream.RecvMsg(new(wrapperspb.StringValue)))
	suite.Require().Error(stream.RecvMsg(new(wrapperspb.StringValue)), "the end of the stream")

	suite.Eventually(func() bool {
		for _, span := range suite.spans.Ended() {
			if span.Name() == "shipwave.test.Echo/Count" && span.SpanKind() == trace.SpanKindServer {
				return attrs(span)["request_id"].AsString() == "rid-2"
			}
		}
		return false
	}, time.Second, 10*time.Millisecond)
}

func (suite *grpcTestSuite) Test_GivenAHealthCheck_WhenServed_ThenTheServerDoesNotTraceIt() {
	_, err := healthpb.NewHealthClient(suite.conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.echo(context.Background(), "after"))

	for _, span := range suite.spans.Ended() {
		if span.SpanKind() == trace.SpanKindServer {
			suite.Equal("shipwave.test.Echo/Echo", span.Name(), "only the echo is traced by the server")
		}
	}
}
