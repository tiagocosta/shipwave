// Package tracex has the pieces of OpenTelemetry tracing that are easy to get
// wrong: the provider that exports the spans to an OTLP collector (or a no-op
// one when tracing is off), the sampler of the OTEL_TRACES_SAMPLER values, the
// W3C propagation, the trace_id and span_id in the logs, and the HTTP
// middleware that names each span after its route.
//
//	sampler, err := tracex.ParseSampler(os.Getenv("OTEL_TRACES_SAMPLER"), os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
//	provider, err := tracex.New(ctx, tracex.Settings{
//		Endpoint:    "http://localhost:4317",
//		ServiceName: "shop",
//		Sampler:     sampler,
//	})
//	defer provider.Shutdown(ctx)
//	tracex.SetGlobals(provider, log)
//	log = slog.New(tracex.LogHandler(log.Handler()))
//	handler = tracex.HTTP(provider)(router)
package tracex

import (
	"context"
	"errors"
	"fmt"
	"github.com/tiagocosta/shipwave/pkg/internal/otelres"
	"log/slog"
	"net/url"
	"strconv"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// The samplers of ParseSampler, as the OpenTelemetry specification names them
// in OTEL_TRACES_SAMPLER.
const (
	SamplerAlwaysOn                = "always_on"
	SamplerAlwaysOff               = "always_off"
	SamplerTraceIDRatio            = "traceidratio"
	SamplerParentBasedAlwaysOn     = "parentbased_always_on"
	SamplerParentBasedAlwaysOff    = "parentbased_always_off"
	SamplerParentBasedTraceIDRatio = "parentbased_traceidratio"
)

// The errors of ParseSampler.
var (
	ErrUnknownSampler      = errors.New("unknown sampler")
	ErrInvalidSamplerRatio = errors.New("invalid sampler ratio")
)

// Settings are where the spans go and which ones are kept.
type Settings struct {
	// Endpoint is the URL of the OTLP collector, over gRPC, such as
	// http://localhost:4317 (http: without TLS; https: with it). Empty turns
	// tracing off.
	Endpoint string
	// ServiceName names the app in the traces (service.name); required with
	// an Endpoint.
	ServiceName string
	// ServiceVersion is the version of the app in the traces
	// (service.version), such as the tag of its build; empty leaves it out.
	ServiceVersion string
	// Sampler decides which traces are kept (see ParseSampler); nil keeps
	// all, except those the caller did not sample.
	Sampler sdktrace.Sampler
}

// Provider creates the spans: an OpenTelemetry SDK provider that exports them
// in batches to the collector, or a no-op one when tracing is off. Shutdown
// sends the spans still in memory. A nil *Provider is off too, so the code
// that runs before it is created, or without it (such as a command of the
// app), can pass it on.
type Provider struct {
	trace.TracerProvider
	sdk *sdktrace.TracerProvider
}

// New returns the provider of s; a no-op one when s.Endpoint is empty. It does
// not connect yet: the exporter connects when it sends the first batch, and a
// collector that is down only drops the spans (see SetGlobals for the errors).
func New(ctx context.Context, s Settings) (*Provider, error) {
	if s.Endpoint == "" {
		return &Provider{TracerProvider: noop.NewTracerProvider()}, nil
	}
	if err := ValidateEndpoint(s.Endpoint); err != nil {
		return nil, err
	}
	exporter, err := otlptracegrpc.New(ctx, otlptracegrpc.WithEndpointURL(s.Endpoint))
	if err != nil {
		return nil, fmt.Errorf("tracing exporter: %w", err)
	}
	return newProvider(s, sdktrace.WithBatcher(exporter))
}

// newProvider returns the SDK provider of s, which sends the spans to
// processor.
func newProvider(s Settings, processor sdktrace.TracerProviderOption) (*Provider, error) {
	if s.ServiceName == "" {
		return nil, fmt.Errorf("tracing: the service name is required")
	}
	res, err := otelres.Service(s.ServiceName, s.ServiceVersion)
	if err != nil {
		return nil, fmt.Errorf("tracing resource: %w", err)
	}
	sampler := s.Sampler
	if sampler == nil {
		sampler = sdktrace.ParentBased(sdktrace.AlwaysSample())
	}
	sdk := sdktrace.NewTracerProvider(processor, sdktrace.WithResource(res), sdktrace.WithSampler(sampler))
	return &Provider{TracerProvider: sdk, sdk: sdk}, nil
}

// Enabled tells whether the spans are exported: false for the no-op provider.
func (p *Provider) Enabled() bool {
	return p != nil && p.sdk != nil
}

// Tracer returns the tracer called name; a no-op one when p is nil.
func (p *Provider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	if p == nil {
		return noop.NewTracerProvider().Tracer(name, opts...)
	}
	return p.TracerProvider.Tracer(name, opts...)
}

// Shutdown sends the spans still in memory, up to the deadline of ctx, and
// stops the provider. Call it once the servers stopped, so it has their last
// spans. It does nothing when tracing is off.
func (p *Provider) Shutdown(ctx context.Context) error {
	if !p.Enabled() {
		return nil
	}
	return p.sdk.Shutdown(ctx)
}

// Propagator reads and writes the trace context of the calls between the
// apps: the W3C traceparent and tracestate headers, and the baggage.
func Propagator() propagation.TextMapPropagator {
	return propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
}

// SetGlobals makes p and Propagator OpenTelemetry's defaults, which the code
// that creates spans with otel.Tracer uses, and logs the errors of
// OpenTelemetry, such as a collector that is down, to log at warn. Call it
// once, in main.
func SetGlobals(p *Provider, log *slog.Logger) {
	otel.SetTracerProvider(p)
	otel.SetTextMapPropagator(Propagator())
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.Warn("opentelemetry failed", slog.Any("error", err))
	}))
}

// ValidateEndpoint accepts the URL of an OTLP collector: http or https, with
// a host, such as http://localhost:4317.
func ValidateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid endpoint %q: %w", endpoint, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid endpoint %q: want http://host:port or https://host:port", endpoint)
	}
	return nil
}

// ParseSampler returns the sampler of name and arg, the values of
// OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG: always_on, always_off,
// traceidratio, parentbased_always_on, parentbased_always_off or
// parentbased_traceidratio. arg is the ratio of the traceidratio ones, from 0
// to 1 (empty: 1), and is ignored by the others. The parentbased ones keep
// the decision of the caller, so a trace is kept or dropped as a whole. An
// empty name is parentbased_always_on. The error is an ErrUnknownSampler or
// an ErrInvalidSamplerRatio.
func ParseSampler(name, arg string) (sdktrace.Sampler, error) {
	ratio := func() (float64, error) {
		if arg == "" {
			return 1, nil
		}
		r, err := strconv.ParseFloat(arg, 64)
		if err != nil || r < 0 || r > 1 {
			return 0, fmt.Errorf("%w %q: want a number from 0 to 1", ErrInvalidSamplerRatio, arg)
		}
		return r, nil
	}

	switch name {
	case SamplerAlwaysOn:
		return sdktrace.AlwaysSample(), nil
	case SamplerAlwaysOff:
		return sdktrace.NeverSample(), nil
	case SamplerTraceIDRatio:
		r, err := ratio()
		if err != nil {
			return nil, err
		}
		return sdktrace.TraceIDRatioBased(r), nil
	case "", SamplerParentBasedAlwaysOn:
		return sdktrace.ParentBased(sdktrace.AlwaysSample()), nil
	case SamplerParentBasedAlwaysOff:
		return sdktrace.ParentBased(sdktrace.NeverSample()), nil
	case SamplerParentBasedTraceIDRatio:
		r, err := ratio()
		if err != nil {
			return nil, err
		}
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(r)), nil
	}
	return nil, fmt.Errorf("%w %q: want %s, %s, %s, %s, %s or %s", ErrUnknownSampler, name,
		SamplerAlwaysOn, SamplerAlwaysOff, SamplerTraceIDRatio,
		SamplerParentBasedAlwaysOn, SamplerParentBasedAlwaysOff, SamplerParentBasedTraceIDRatio)
}
