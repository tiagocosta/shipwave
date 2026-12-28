package tracex

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type childOnlyTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
}

func TestChildOnlyTestSuite(t *testing.T) {
	suite.Run(t, new(childOnlyTestSuite))
}

func (suite *childOnlyTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))
}

func (suite *childOnlyTestSuite) Test_GivenNoSpan_WhenStart_ThenNothingIsTraced() {
	ctx := context.Background()

	got, span := ChildOnly(suite.provider).Tracer("test").Start(ctx, "query")
	span.End()

	suite.False(span.IsRecording())
	suite.Equal(ctx, got, "the context is left as it was")
	suite.Empty(suite.spans.Ended())
}

func (suite *childOnlyTestSuite) Test_GivenASpan_WhenStart_ThenItsChildIsTraced() {
	ctx, parent := suite.provider.Tracer("test").Start(context.Background(), "request")

	got, span := ChildOnly(suite.provider).Tracer("test").Start(ctx, "query")
	suite.True(span.IsRecording())
	span.End()
	parent.End()

	suite.Equal(span.SpanContext(), trace.SpanContextFromContext(got))
	suite.Require().Len(suite.spans.Ended(), 2)
	child := suite.spans.Ended()[0]
	suite.Equal("query", child.Name())
	suite.Equal(parent.SpanContext().SpanID(), child.Parent().SpanID())
}

func (suite *childOnlyTestSuite) Test_GivenTheSpanOfACaller_WhenStart_ThenItsChildIsTraced() {
	ctx := trace.ContextWithRemoteSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1},
		SpanID:     trace.SpanID{2},
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	}))

	_, span := ChildOnly(suite.provider).Tracer("test").Start(ctx, "query")
	span.End()

	suite.Require().Len(suite.spans.Ended(), 1)
	suite.Equal(trace.TraceID{1}, suite.spans.Ended()[0].SpanContext().TraceID())
}
