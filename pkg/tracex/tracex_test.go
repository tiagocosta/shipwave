package tracex

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
)

// fakeCollector is an OTLP collector over gRPC that keeps what it receives.
type fakeCollector struct {
	collectorpb.UnimplementedTraceServiceServer
	mu    sync.Mutex
	spans []*tracepb.ResourceSpans
}

func (c *fakeCollector) Export(_ context.Context, req *collectorpb.ExportTraceServiceRequest) (*collectorpb.ExportTraceServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spans = append(c.spans, req.GetResourceSpans()...)
	return &collectorpb.ExportTraceServiceResponse{}, nil
}

func (c *fakeCollector) received() []*tracepb.ResourceSpans {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.spans
}

type tracexTestSuite struct {
	suite.Suite
}

func TestTracexTestSuite(t *testing.T) {
	suite.Run(t, new(tracexTestSuite))
}

// collect starts a fake collector on a free port, until the test ends, and
// returns its endpoint.
func (suite *tracexTestSuite) collect() (*fakeCollector, string) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	collector := &fakeCollector{}
	server := grpc.NewServer()
	collectorpb.RegisterTraceServiceServer(server, collector)
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)
	return collector, "http://" + lis.Addr().String()
}

func (suite *tracexTestSuite) Test_GivenNoEndpoint_WhenNew_ThenTracingIsOff() {
	provider, err := New(context.Background(), Settings{})

	suite.Require().NoError(err)
	suite.False(provider.Enabled())
	_, span := provider.Tracer("test").Start(context.Background(), "work")
	suite.False(span.IsRecording(), "a no-op span")
	suite.NoError(provider.Shutdown(context.Background()))
}

// The code that runs before the provider is created, or without it, passes
// a nil one on: it is off.
func (suite *tracexTestSuite) Test_GivenANilProvider_WhenUsed_ThenTracingIsOff() {
	var provider *Provider

	suite.False(provider.Enabled())
	_, span := provider.Tracer("test").Start(context.Background(), "work")
	suite.False(span.IsRecording())
	suite.NoError(provider.Shutdown(context.Background()))
	_, span = ChildOnly(provider).Tracer("test").Start(context.Background(), "query")
	suite.False(span.IsRecording())
}

func (suite *tracexTestSuite) Test_GivenACollector_WhenShutdown_ThenTheSpansAreSentWithTheServiceName() {
	collector, endpoint := suite.collect()
	provider, err := New(context.Background(), Settings{Endpoint: endpoint, ServiceName: "shop"})
	suite.Require().NoError(err)
	suite.True(provider.Enabled())

	_, span := provider.Tracer("test").Start(context.Background(), "work")
	span.End()
	suite.Empty(collector.received(), "sent in batches, not one by one")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	suite.Require().NoError(provider.Shutdown(ctx))

	received := collector.received()
	suite.Require().Len(received, 1)
	var service string
	for _, attr := range received[0].GetResource().GetAttributes() {
		if attr.GetKey() == "service.name" {
			service = attr.GetValue().GetStringValue()
		}
	}
	suite.Equal("shop", service)
	spans := received[0].GetScopeSpans()[0].GetSpans()
	suite.Require().Len(spans, 1)
	suite.Equal("work", spans[0].GetName())
}

func (suite *tracexTestSuite) Test_GivenInvalidSettings_WhenNew_ThenFails() {
	for name, tc := range map[string]struct {
		settings Settings
		err      string
	}{
		"endpoint without scheme":    {Settings{Endpoint: "localhost:4317", ServiceName: "shop"}, `invalid endpoint "localhost:4317"`},
		"endpoint of another scheme": {Settings{Endpoint: "ftp://collector:4317", ServiceName: "shop"}, `invalid endpoint "ftp://collector:4317"`},
		"endpoint without host":      {Settings{Endpoint: "http://", ServiceName: "shop"}, `invalid endpoint "http://"`},
		"no service name":            {Settings{Endpoint: "http://localhost:4317"}, "the service name is required"},
	} {
		_, err := New(context.Background(), tc.settings)

		suite.Require().Error(err, name)
		suite.Contains(err.Error(), tc.err, name)
	}
}

func (suite *tracexTestSuite) Test_GivenEachSamplerName_WhenParseSampler_ThenItsSampler() {
	for _, tc := range []struct {
		name, arg, description string
	}{
		{"always_on", "", "AlwaysOnSampler"},
		{"always_on", "not a number", "AlwaysOnSampler"},
		{"always_off", "", "AlwaysOffSampler"},
		{"traceidratio", "0.25", "TraceIDRatioBased{0.25}"},
		{"traceidratio", "", "TraceIDRatioBased{1}"},
		{"", "", "ParentBased{root:AlwaysOnSampler"},
		{"parentbased_always_on", "", "ParentBased{root:AlwaysOnSampler"},
		{"parentbased_always_off", "", "ParentBased{root:AlwaysOffSampler"},
		{"parentbased_traceidratio", "0.1", "ParentBased{root:TraceIDRatioBased{0.1}"},
		{"parentbased_traceidratio", "0", "ParentBased{root:TraceIDRatioBased{0}"},
	} {
		sampler, err := ParseSampler(tc.name, tc.arg)

		suite.Require().NoError(err, tc.name)
		suite.Contains(sampler.Description(), tc.description, tc.name+" "+tc.arg)
	}
}

func (suite *tracexTestSuite) Test_GivenInvalidSamplerValues_WhenParseSampler_ThenFails() {
	for _, tc := range []struct {
		name, arg, err string
		kind           error
	}{
		{"sometimes", "", `unknown sampler "sometimes"`, ErrUnknownSampler},
		{"traceidratio", "2", `invalid sampler ratio "2"`, ErrInvalidSamplerRatio},
		{"traceidratio", "-0.1", `invalid sampler ratio "-0.1"`, ErrInvalidSamplerRatio},
		{"parentbased_traceidratio", "half", `invalid sampler ratio "half"`, ErrInvalidSamplerRatio},
	} {
		_, err := ParseSampler(tc.name, tc.arg)

		suite.Require().Error(err, tc.name)
		suite.Contains(err.Error(), tc.err)
		suite.ErrorIs(err, tc.kind)
	}
}

// The parentbased samplers keep the decision of the caller: a trace is kept
// or dropped as a whole, across the apps.
func (suite *tracexTestSuite) Test_GivenAParentBasedRatioOfZero_WhenSpansStart_ThenOnlyTheSampledCallersAreKept() {
	sampler, err := ParseSampler(SamplerParentBasedTraceIDRatio, "0")
	suite.Require().NoError(err)
	recorder := tracetest.NewSpanRecorder()
	provider, err := newProvider(Settings{ServiceName: "shop", Sampler: sampler}, sdktrace.WithSpanProcessor(recorder))
	suite.Require().NoError(err)
	tracer := provider.Tracer("test")

	_, root := tracer.Start(context.Background(), "new trace")
	sampled := trace.ContextWithRemoteSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1},
		SpanID:     trace.SpanID{2},
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	}))
	_, child := tracer.Start(sampled, "of a sampled caller")

	suite.False(root.SpanContext().IsSampled())
	suite.True(child.SpanContext().IsSampled())
	suite.Equal(trace.TraceID{1}, child.SpanContext().TraceID())
}

// Without a sampler, the provider keeps every new trace and follows the
// caller's decision for the others (parentbased_always_on).
func (suite *tracexTestSuite) Test_GivenNoSampler_WhenSpansStart_ThenTheCallersDecisionIsKept() {
	recorder := tracetest.NewSpanRecorder()
	provider, err := newProvider(Settings{ServiceName: "shop"}, sdktrace.WithSpanProcessor(recorder))
	suite.Require().NoError(err)
	tracer := provider.Tracer("test")
	caller := func(flags trace.TraceFlags) context.Context {
		return trace.ContextWithRemoteSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    trace.TraceID{1},
			SpanID:     trace.SpanID{2},
			TraceFlags: flags,
			Remote:     true,
		}))
	}

	_, root := tracer.Start(context.Background(), "new trace")
	_, ofSampled := tracer.Start(caller(trace.FlagsSampled), "of a sampled caller")
	_, ofDropped := tracer.Start(caller(0), "of a caller that dropped the trace")

	suite.True(root.SpanContext().IsSampled())
	suite.True(ofSampled.SpanContext().IsSampled())
	suite.False(ofDropped.SpanContext().IsSampled())
}

// The version of the build, when given, names the app's version in every
// span, beside its name.
func (suite *tracexTestSuite) Test_GivenAVersionOrNot_WhenSpansEnd_ThenTheirResourceHasItOrLeavesItOut() {
	for version, want := range map[string]string{"v1.2.3": "v1.2.3", "": ""} {
		recorder := tracetest.NewSpanRecorder()
		provider, err := newProvider(Settings{ServiceName: "shop", ServiceVersion: version}, sdktrace.WithSpanProcessor(recorder))
		suite.Require().NoError(err)

		_, span := provider.Tracer("test").Start(context.Background(), "op")
		span.End()

		res := recorder.Ended()[0].Resource().Set()
		name, _ := res.Value("service.name")
		suite.Equal("shop", name.AsString())
		got, ok := res.Value("service.version")
		suite.Equal(want != "", ok, "version %q", version)
		suite.Equal(want, got.AsString())
	}
}

func (suite *tracexTestSuite) Test_GivenASpanAndBaggage_WhenPropagated_ThenTheOtherSideHasThem() {
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled})
	member, err := baggage.NewMember("tenant", "acme")
	suite.Require().NoError(err)
	bag, err := baggage.New(member)
	suite.Require().NoError(err)
	ctx := baggage.ContextWithBaggage(trace.ContextWithSpanContext(context.Background(), sc), bag)
	carrier := propagation.MapCarrier{}

	Propagator().Inject(ctx, carrier)
	got := Propagator().Extract(context.Background(), carrier)

	suite.Equal("00-01000000000000000000000000000000-0200000000000000-01", carrier.Get("traceparent"))
	suite.Equal(sc.TraceID(), trace.SpanContextFromContext(got).TraceID())
	suite.True(trace.SpanContextFromContext(got).IsRemote())
	suite.Equal("acme", baggage.FromContext(got).Member("tenant").Value())
}

func (suite *tracexTestSuite) Test_GivenAProvider_WhenSetGlobals_ThenOpenTelemetryUsesItAndLogsItsErrors() {
	previous, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	suite.T().Cleanup(func() {
		otel.SetTracerProvider(previous)
		otel.SetTextMapPropagator(previousPropagator)
		otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	})
	provider, err := New(context.Background(), Settings{})
	suite.Require().NoError(err)
	log, logs := logtest.New()

	SetGlobals(provider, log)
	otel.Handle(errors.New("collector down"))

	suite.Same(provider, otel.GetTracerProvider())
	suite.ElementsMatch([]string{"traceparent", "tracestate", "baggage"}, otel.GetTextMapPropagator().Fields())
	record, ok := logs.Find("opentelemetry failed")
	suite.Require().True(ok)
	suite.Equal(slog.LevelWarn, record.Level)
	suite.EqualError(record.Attrs["error"].(error), "collector down")
}
