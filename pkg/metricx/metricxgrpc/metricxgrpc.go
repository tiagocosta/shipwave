// Package metricxgrpc measures the gRPC calls with the instruments of a
// metricx.Provider, apart from metricx so an app without gRPC does not
// depend on it.
package metricxgrpc

import (
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
)

// Server returns the option that measures each call the server serves
// with the instruments of provider: its duration (rpc.server.call.duration,
// in seconds) by method ("users.v1.Account/Get") and status code ("OK",
// "NOT_FOUND"...), as the semantic conventions name them. The health and
// reflection calls, which probes and tools make all the time, are not
// measured. It makes no span and reads no trace context: with the tracing
// too, put it before tracex.GRPCServer, so the spans of the calls are the
// tracing's.
func Server(provider metric.MeterProvider) grpc.ServerOption {
	return grpc.StatsHandler(otelgrpc.NewServerHandler(append(options(provider),
		otelgrpc.WithFilter(filters.None(filters.HealthCheck(), filters.ServicePrefix("grpc.reflection."))))...))
}

// Client returns the option that measures each call of a client
// connection with the instruments of provider: its duration
// (rpc.client.call.duration) by method and status code. As Server, it makes no span and sends no trace
// context: with the tracing too, put it before tracex.GRPCClient.
func Client(provider metric.MeterProvider) grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler(options(provider)...))
}

// options measure with provider, without the tracing: a no-op tracer and no
// propagation, so the spans and the trace context of the calls are left to
// tracex.
func options(provider metric.MeterProvider) []otelgrpc.Option {
	return []otelgrpc.Option{
		otelgrpc.WithMeterProvider(provider),
		otelgrpc.WithTracerProvider(tracenoop.NewTracerProvider()),
		otelgrpc.WithPropagators(propagation.NewCompositeTextMapPropagator()),
	}
}
