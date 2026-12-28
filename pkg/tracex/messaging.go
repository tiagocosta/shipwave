package tracex

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// instrumentation names the tracer of the spans of the messages.
const instrumentation = "github.com/tiagocosta/shipwave/pkg/tracex"

// traceParentKey is the W3C header of the trace context.
const traceParentKey = "traceparent"

// Message is a message of RabbitMQ, as its spans describe it: ids and
// names, never its body.
type Message struct {
	// Exchange and RoutingKey are where it is published (StartPublish).
	Exchange   string
	RoutingKey string
	// Queue is where it is consumed (StartProcess).
	Queue string
	// ID is its MessageId.
	ID string
	// RequestID is the request id it carries, "" without one.
	RequestID string
}

// TraceParent returns the W3C traceparent of the span of ctx, such as the
// span of the request that publishes an event, for a message published later:
// the outbox stores it, and the relay continues its trace (StartPublish). It
// is "" without a span.
func TraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier[traceParentKey]
}

// StartPublish starts the span of publishing msg, "publish <routing key>"
// (a producer span), as a child of traceParent, the span that published the
// event (TraceParent); without one, a trace of its own. It writes the trace
// of the span in headers, the headers of the message (an amqp.Table), so the
// consumers continue it (StartProcess). End the span once the broker
// confirmed the message, marking it as an error if it did not.
func StartPublish(ctx context.Context, provider trace.TracerProvider, traceParent string, msg Message, headers map[string]any) (context.Context, trace.Span) {
	parent := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{traceParentKey: traceParent})
	parentSpan := trace.SpanContextFromContext(parent)
	if parentSpan.IsValid() {
		ctx = trace.ContextWithRemoteSpanContext(ctx, parentSpan)
	} else {
		// not the span of ctx, if it has one: the trace of the event only
		ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	}
	ctx, span := tracer(provider).Start(ctx, "publish "+msg.RoutingKey,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(msg.attributes("send")...),
		trace.WithAttributes(attribute.String("messaging.destination.name", msg.Exchange),
			attribute.String("messaging.rabbitmq.destination.routing_key", msg.RoutingKey)))
	Propagator().Inject(ctx, headerCarrier(headers))
	return ctx, span
}

// StartProcess starts the span of processing msg, received with headers,
// "process <queue>" (a consumer span), continuing the trace of its headers,
// the one of the span that published it (StartPublish); without one, a trace
// of its own. The handler runs with the returned ctx, so its queries and the
// events it publishes are part of the trace, and its logs carry trace_id.
func StartProcess(ctx context.Context, provider trace.TracerProvider, msg Message, headers map[string]any) (context.Context, trace.Span) {
	ctx = Propagator().Extract(ctx, headerCarrier(headers))
	return tracer(provider).Start(ctx, "process "+msg.Queue,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(msg.attributes("process")...),
		trace.WithAttributes(attribute.String("messaging.destination.name", msg.Queue)))
}

// tracer is the tracer of the spans of the messages; without a provider, as
// in an app without tracing, a noop one.
func tracer(provider trace.TracerProvider) trace.Tracer {
	if provider == nil {
		return noop.NewTracerProvider().Tracer(instrumentation)
	}
	return provider.Tracer(instrumentation)
}

// attributes are the attributes of the span of msg common to both sides.
func (msg Message) attributes(operation string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("messaging.system", "rabbitmq"),
		attribute.String("messaging.operation.type", operation),
		attribute.String("messaging.message.id", msg.ID),
	}
	if msg.RequestID != "" {
		attrs = append(attrs, attribute.String("request_id", msg.RequestID))
	}
	return attrs
}

// headerCarrier reads and writes the trace in the headers of a message: the
// values of an amqp.Table are of any type, the trace's are strings.
type headerCarrier map[string]any

func (c headerCarrier) Get(key string) string {
	value, _ := c[key].(string)
	return value
}

func (c headerCarrier) Set(key, value string) { c[key] = value }

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}
	return keys
}
