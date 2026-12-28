package tracex

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

// ChildOnly returns a provider whose tracers start a span only inside another
// one, such as the span of a request: a query or a Redis command made outside
// a request, as by a background job polling every second, makes no trace of
// its own. Redis and tracexgorm use it.
func ChildOnly(provider trace.TracerProvider) trace.TracerProvider {
	return childOnlyProvider{TracerProvider: provider}
}

type childOnlyProvider struct {
	trace.TracerProvider
}

func (p childOnlyProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return childOnlyTracer{Tracer: p.TracerProvider.Tracer(name, opts...)}
}

type childOnlyTracer struct {
	trace.Tracer
}

// Start starts the span inside the span of ctx; without one, it starts
// nothing and returns ctx with its no-op span.
func (t childOnlyTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, trace.SpanFromContext(ctx)
	}
	return t.Tracer.Start(ctx, name, opts...)
}
