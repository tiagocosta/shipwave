package tracex

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

type messagingTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
}

func TestMessagingTestSuite(t *testing.T) {
	suite.Run(t, new(messagingTestSuite))
}

func (suite *messagingTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))
}

var message = Message{Exchange: "events", RoutingKey: "users.activated", Queue: "mail.welcome", ID: "42", RequestID: "req-1"}

// request is the span of a request that publishes an event.
func (suite *messagingTestSuite) request() (context.Context, trace.Span) {
	return suite.provider.Tracer("test").Start(context.Background(), "POST /users")
}

func (suite *messagingTestSuite) ended(name string) sdktrace.ReadOnlySpan {
	for _, span := range suite.spans.Ended() {
		if span.Name() == name {
			return span
		}
	}
	suite.FailNow("no span " + name)
	return nil
}

func (suite *messagingTestSuite) Test_GivenASpan_WhenTraceParent_ThenItIsItsW3CTraceParent() {
	ctx, span := suite.request()
	span.End()

	got := TraceParent(ctx)

	sc := span.SpanContext()
	suite.Equal("00-"+sc.TraceID().String()+"-"+sc.SpanID().String()+"-01", got)
}

func (suite *messagingTestSuite) Test_GivenNoSpan_WhenTraceParent_ThenItIsEmpty() {
	suite.Empty(TraceParent(context.Background()))
}

func (suite *messagingTestSuite) Test_GivenTheTraceParentOfARequest_WhenStartPublish_ThenThePublishingIsItsChild() {
	ctx, request := suite.request()
	request.End()
	headers := map[string]any{"x-request-id": "req-1"}

	got, span := StartPublish(context.Background(), suite.provider, TraceParent(ctx), message, headers)
	span.End()

	publish := suite.ended("publish users.activated")
	suite.Equal(trace.SpanKindProducer, publish.SpanKind())
	suite.Equal(request.SpanContext().TraceID(), publish.SpanContext().TraceID())
	suite.Equal(request.SpanContext().SpanID(), publish.Parent().SpanID())
	suite.True(publish.Parent().IsRemote())
	suite.Equal(publish.SpanContext(), trace.SpanContextFromContext(got))
	suite.ElementsMatch([]attribute.KeyValue{
		attribute.String("messaging.system", "rabbitmq"),
		attribute.String("messaging.operation.type", "send"),
		attribute.String("messaging.message.id", "42"),
		attribute.String("request_id", "req-1"),
		attribute.String("messaging.destination.name", "events"),
		attribute.String("messaging.rabbitmq.destination.routing_key", "users.activated"),
	}, publish.Attributes())
	suite.Equal("00-"+publish.SpanContext().TraceID().String()+"-"+publish.SpanContext().SpanID().String()+"-01",
		headers["traceparent"], "the message carries the trace of its publishing")
	suite.Equal("req-1", headers["x-request-id"], "the other headers are kept")
}

func (suite *messagingTestSuite) Test_GivenNoTraceParent_WhenStartPublish_ThenThePublishingHasATraceOfItsOwn() {
	ctx, relay := suite.request()

	_, span := StartPublish(ctx, suite.provider, "", Message{RoutingKey: "users.activated"}, map[string]any{})
	span.End()
	relay.End()

	publish := suite.ended("publish users.activated")
	suite.False(publish.Parent().IsValid(), "not a child of the span of the relay")
	suite.NotEqual(relay.SpanContext().TraceID(), publish.SpanContext().TraceID())
	suite.NotContains(publish.Attributes(), attribute.String("request_id", ""))
}

func (suite *messagingTestSuite) Test_GivenAnInvalidTraceParent_WhenStartPublish_ThenThePublishingHasATraceOfItsOwn() {
	_, span := StartPublish(context.Background(), suite.provider, "not a traceparent", message, map[string]any{})
	span.End()

	suite.False(suite.ended("publish users.activated").Parent().IsValid())
}

func (suite *messagingTestSuite) Test_GivenTheHeadersOfAPublishing_WhenStartProcess_ThenTheProcessingContinuesItsTrace() {
	ctx, request := suite.request()
	request.End()
	headers := map[string]any{}
	_, publish := StartPublish(context.Background(), suite.provider, TraceParent(ctx), message, headers)
	publish.End()

	got, span := StartProcess(context.Background(), suite.provider, message, headers)
	span.End()

	process := suite.ended("process mail.welcome")
	suite.Equal(trace.SpanKindConsumer, process.SpanKind())
	suite.Equal(request.SpanContext().TraceID(), process.SpanContext().TraceID())
	suite.Equal(publish.SpanContext().SpanID(), process.Parent().SpanID())
	suite.Equal(process.SpanContext(), trace.SpanContextFromContext(got), "the handler runs in the span")
	suite.ElementsMatch([]attribute.KeyValue{
		attribute.String("messaging.system", "rabbitmq"),
		attribute.String("messaging.operation.type", "process"),
		attribute.String("messaging.message.id", "42"),
		attribute.String("request_id", "req-1"),
		attribute.String("messaging.destination.name", "mail.welcome"),
	}, process.Attributes())
}

func (suite *messagingTestSuite) Test_GivenTheBaggageOfAPublishing_WhenStartProcess_ThenTheHandlerHasIt() {
	member, err := baggage.NewMember("tenant", "acme")
	suite.Require().NoError(err)
	bag, err := baggage.New(member)
	suite.Require().NoError(err)
	headers := map[string]any{}
	_, publish := StartPublish(baggage.ContextWithBaggage(context.Background(), bag), suite.provider, "", message, headers)
	publish.End()

	got, span := StartProcess(context.Background(), suite.provider, message, headers)
	span.End()

	suite.Equal("acme", baggage.FromContext(got).Member("tenant").Value())
}

func (suite *messagingTestSuite) Test_GivenHeadersWithoutATrace_WhenStartProcess_ThenTheProcessingHasATraceOfItsOwn() {
	headers := map[string]any{"traceparent": 42, "x-request-id": "req-1"}

	_, span := StartProcess(context.Background(), suite.provider, message, headers)
	span.End()

	suite.False(suite.ended("process mail.welcome").Parent().IsValid())
}

func (suite *messagingTestSuite) Test_GivenTracingOff_WhenStartProcess_ThenTheHandlerStillHasTheTraceOfThePublishing() {
	ctx, request := suite.request()
	request.End()
	headers := map[string]any{}
	_, publish := StartPublish(context.Background(), suite.provider, TraceParent(ctx), message, headers)
	publish.End()

	got, span := StartProcess(context.Background(), noop.NewTracerProvider(), message, headers)
	span.End()

	suite.Equal(request.SpanContext().TraceID(), trace.SpanContextFromContext(got).TraceID(),
		"an app without tracing passes the trace on")
}

func (suite *messagingTestSuite) Test_GivenNoProvider_WhenStartPublishAndProcess_ThenNothingIsTracedButTheTraceGoesOn() {
	ctx, request := suite.request()
	request.End()
	headers := map[string]any{}

	_, publish := StartPublish(context.Background(), nil, TraceParent(ctx), message, headers)
	publish.End()
	got, process := StartProcess(context.Background(), nil, message, headers)
	process.End()

	suite.False(publish.IsRecording())
	suite.False(process.IsRecording())
	suite.Len(suite.spans.Ended(), 1, "the request only")
	suite.Equal(request.SpanContext().TraceID(), trace.SpanContextFromContext(got).TraceID())
}

func (suite *messagingTestSuite) Test_GivenHeaders_WhenKeys_ThenTheyAreAllTheKeys() {
	suite.ElementsMatch([]string{"a", "b"}, headerCarrier{"a": "1", "b": 2}.Keys())
}
