// Package metricx has the pieces of OpenTelemetry metrics that are easy to get
// wrong: the provider that exports the metrics to an OTLP endpoint (or a
// no-op one when the metrics are off), with the metrics of the Go runtime,
// and the measures of the HTTP requests and gRPC calls, named and labeled as
// the OpenTelemetry semantic conventions say, without attributes of unbounded
// values, such as a path with an id, that would make a series for each one.
//
//	provider, err := metricx.New(ctx, metricx.Settings{
//		Endpoint:    "http://localhost:9090/api/v1/otlp/v1/metrics",
//		ServiceName: "shop",
//	})
//	defer provider.Shutdown(ctx)
//	metricx.SetGlobals(provider, log)
//	handler = metricx.HTTP(provider)(router)
package metricx

import (
	"context"
	"errors"
	"fmt"
	"github.com/tiagocosta/shipwave/pkg/internal/otelres"
	"log/slog"
	"net/url"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

// DefaultInterval is how often the metrics are exported when
// Settings.Interval is 0: the default of OTEL_METRIC_EXPORT_INTERVAL.
const DefaultInterval = time.Minute

// scope is the instrumentation scope of the metrics of the package.
const scope = "github.com/tiagocosta/shipwave/pkg/metricx"

// ErrNoServiceName is the error of a provider without a service name.
var ErrNoServiceName = errors.New("metrics: the service name is required")

// Settings are where the metrics go and how often.
type Settings struct {
	// Endpoint is the URL the metrics are sent to with OTLP over HTTP, with
	// its path, such as http://localhost:9090/api/v1/otlp/v1/metrics for
	// Prometheus or http://localhost:4318/v1/metrics for an OpenTelemetry
	// Collector (http: without TLS; https: with it). Empty turns the
	// metrics off.
	Endpoint string
	// ServiceName names the app in the metrics (service.name); required with
	// an Endpoint.
	ServiceName string
	// ServiceVersion is the version of the app in the metrics
	// (service.version), such as the tag of its build; empty leaves it out.
	ServiceVersion string
	// Interval is how often the metrics are exported; 0 is DefaultInterval.
	Interval time.Duration
}

// Provider creates the instruments: an OpenTelemetry SDK provider that
// exports the metrics every interval, or a no-op one when the metrics are
// off. Shutdown exports them a last time. A nil *Provider is off too, so the
// code that runs before it is created, or without it (such as a command of
// the app), can pass it on.
type Provider struct {
	metric.MeterProvider
	sdk *sdkmetric.MeterProvider
}

// New returns the provider of s; a no-op one when s.Endpoint is empty. It does
// not connect yet: the exporter sends the first export after the interval,
// and an endpoint that is down only drops the metrics of that export (see
// SetGlobals for the errors).
func New(ctx context.Context, s Settings) (*Provider, error) {
	if s.Endpoint == "" {
		return &Provider{MeterProvider: noop.NewMeterProvider()}, nil
	}
	if err := ValidateEndpoint(s.Endpoint); err != nil {
		return nil, err
	}
	if s.ServiceName == "" {
		return nil, ErrNoServiceName
	}
	interval := s.Interval
	if interval == 0 {
		interval = DefaultInterval
	}
	exporter, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(s.Endpoint))
	if err != nil {
		return nil, fmt.Errorf("metrics exporter: %w", err)
	}
	return NewWithReader(s, sdkmetric.NewPeriodicReader(exporter, sdkmetric.WithInterval(interval)))
}

// NewWithReader returns the provider of s's service whose metrics reader
// collects, such as the sdkmetric.ManualReader of a test, or the reader of
// another exporter; it ignores s.Endpoint and s.Interval. It measures the Go
// runtime too: goroutines, memory and garbage collection.
func NewWithReader(s Settings, reader sdkmetric.Reader) (*Provider, error) {
	if s.ServiceName == "" {
		return nil, ErrNoServiceName
	}
	res, err := otelres.Service(s.ServiceName, s.ServiceVersion)
	if err != nil {
		return nil, fmt.Errorf("metrics resource: %w", err)
	}
	sdk := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader), sdkmetric.WithResource(res))
	if err := runtime.Start(runtime.WithMeterProvider(sdk)); err != nil {
		_ = sdk.Shutdown(context.Background())
		return nil, fmt.Errorf("runtime metrics: %w", err)
	}
	return &Provider{MeterProvider: sdk, sdk: sdk}, nil
}

// Enabled tells whether the metrics are exported: false for the no-op
// provider.
func (p *Provider) Enabled() bool {
	return p != nil && p.sdk != nil
}

// Meter returns the meter called name; a no-op one when p is nil.
func (p *Provider) Meter(name string, opts ...metric.MeterOption) metric.Meter {
	if p == nil {
		return noop.NewMeterProvider().Meter(name, opts...)
	}
	return p.MeterProvider.Meter(name, opts...)
}

// Shutdown exports the metrics a last time, up to the deadline of ctx, and
// stops the provider. Call it once the servers stopped, so it has their last
// requests. It does nothing when the metrics are off.
func (p *Provider) Shutdown(ctx context.Context) error {
	if !p.Enabled() {
		return nil
	}
	return p.sdk.Shutdown(ctx)
}

// SetGlobals makes p OpenTelemetry's default, which the code that creates
// instruments with otel.Meter uses, and logs the errors of OpenTelemetry,
// such as an endpoint that is down, to log at warn. Call it once, in main.
func SetGlobals(p *Provider, log *slog.Logger) {
	otel.SetMeterProvider(p)
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.Warn("opentelemetry failed", slog.Any("error", err))
	}))
}

// ValidateEndpoint accepts the URL of an OTLP endpoint over HTTP: http or
// https, with a host, such as http://localhost:4318/v1/metrics.
func ValidateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid endpoint %q: %w", endpoint, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid endpoint %q: want http://host:port/path or https://host:port/path", endpoint)
	}
	return nil
}
