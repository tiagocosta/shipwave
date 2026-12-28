package tracex

import (
	"context"

	"github.com/tiagocosta/shipwave/pkg/requestid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"go.opentelemetry.io/otel/attribute"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
)

// GRPCServer returns the server option that makes a span of each call, named
// after its method ("users.v1.Account/Get"), continuing the trace of the
// caller's traceparent metadata. The calls of the health and reflection
// services, which probes and tools make all the time, are not traced. The
// codes of the client's errors (NotFound, InvalidArgument...) leave the span
// unset; Internal, Unknown, Unavailable and the like mark it as an error.
//
// The span is made before the interceptors run: chain GRPCRequestIDUnary
// (and Stream) after grpcx.RequestIDUnary to add the request id to it.
func GRPCServer(provider trace.TracerProvider) grpc.ServerOption {
	return grpc.StatsHandler(otelgrpc.NewServerHandler(
		otelgrpc.WithTracerProvider(provider),
		otelgrpc.WithPropagators(Propagator()),
		otelgrpc.WithMeterProvider(metricnoop.NewMeterProvider()),
		otelgrpc.WithFilter(filters.None(filters.HealthCheck(), filters.ServicePrefix("grpc.reflection."))),
	))
}

// GRPCClient returns the dial option that makes a span of each call to the
// service, a child of the span of the call's ctx, and sends the trace in the
// traceparent metadata, so the service called continues it.
func GRPCClient(provider trace.TracerProvider) grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler(
		otelgrpc.WithTracerProvider(provider),
		otelgrpc.WithPropagators(Propagator()),
		otelgrpc.WithMeterProvider(metricnoop.NewMeterProvider()),
	))
}

// GRPCRequestIDUnary returns the interceptor that adds the request id of the
// call (requestid.From), set by grpcx.RequestIDUnary before it, to the span
// of the call, as an attribute: a trace leads to the logs of its calls.
func GRPCRequestIDUnary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		setRequestID(ctx)
		return handler(ctx, req)
	}
}

// GRPCRequestIDStream is GRPCRequestIDUnary for the streams.
func GRPCRequestIDStream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		setRequestID(ss.Context())
		return handler(srv, ss)
	}
}

// setRequestID adds the request id of ctx to its span.
func setRequestID(ctx context.Context) {
	if id, ok := requestid.From(ctx); ok {
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("request_id", id))
	}
}
