package metricx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	collectorpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

type metricxTestSuite struct {
	suite.Suite
}

func TestMetricxTestSuite(t *testing.T) {
	suite.Run(t, new(metricxTestSuite))
}

// receiver is an OTLP/HTTP endpoint that keeps the exports it gets.
type receiver struct {
	mu      sync.Mutex
	paths   []string
	exports []*collectorpb.ExportMetricsServiceRequest
}

func (suite *metricxTestSuite) receiver() (*receiver, string) {
	rec := &receiver{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		suite.NoError(err)
		export := new(collectorpb.ExportMetricsServiceRequest)
		suite.NoError(proto.Unmarshal(body, export))
		rec.mu.Lock()
		rec.paths = append(rec.paths, r.URL.Path)
		rec.exports = append(rec.exports, export)
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		out, _ := proto.Marshal(&collectorpb.ExportMetricsServiceResponse{})
		_, _ = w.Write(out)
	}))
	suite.T().Cleanup(server.Close)
	return rec, server.URL
}

func (r *receiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.exports)
}

// names returns the service names and the metric names of the exports.
func (r *receiver) names() (services, metrics map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	services, metrics = map[string]bool{}, map[string]bool{}
	for _, export := range r.exports {
		for _, rm := range export.GetResourceMetrics() {
			for _, attr := range rm.GetResource().GetAttributes() {
				if attr.GetKey() == "service.name" {
					services[attr.GetValue().GetStringValue()] = true
				}
			}
			for _, sm := range rm.GetScopeMetrics() {
				for _, m := range sm.GetMetrics() {
					metrics[m.GetName()] = true
				}
			}
		}
	}
	return services, metrics
}

func (suite *metricxTestSuite) Test_GivenNoEndpoint_WhenNew_ThenTheMetricsAreOff() {
	provider, err := New(context.Background(), Settings{})

	suite.Require().NoError(err)
	suite.False(provider.Enabled())
	suite.NotNil(provider.Meter("x"))
	suite.NoError(provider.Shutdown(context.Background()))
}

func (suite *metricxTestSuite) Test_GivenANilProvider_WhenUsed_ThenItIsOff() {
	var provider *Provider

	suite.False(provider.Enabled())
	suite.NotNil(provider.Meter("x"))
	suite.NoError(provider.Shutdown(context.Background()))
}

func (suite *metricxTestSuite) Test_GivenInvalidSettings_WhenNew_ThenFails() {
	for name, tc := range map[string]struct {
		settings Settings
		want     string
	}{
		"no scheme":       {Settings{Endpoint: "localhost:4318", ServiceName: "shop"}, "invalid endpoint"},
		"grpc scheme":     {Settings{Endpoint: "grpc://localhost:4317", ServiceName: "shop"}, "invalid endpoint"},
		"no host":         {Settings{Endpoint: "http:///v1/metrics", ServiceName: "shop"}, "invalid endpoint"},
		"no service name": {Settings{Endpoint: "http://localhost:4318/v1/metrics"}, "the service name is required"},
	} {
		provider, err := New(context.Background(), tc.settings)

		suite.ErrorContains(err, tc.want, name)
		suite.Nil(provider, name)
	}
}

func (suite *metricxTestSuite) Test_GivenNoServiceName_WhenNewWithReader_ThenFails() {
	_, err := NewWithReader(Settings{}, nil)

	suite.ErrorIs(err, ErrNoServiceName)
}

// The version of the build, when given, names the app's version in the
// metrics, beside its name.
func (suite *metricxTestSuite) Test_GivenAVersionOrNot_WhenCollected_ThenTheResourceHasItOrLeavesItOut() {
	for version, want := range map[string]string{"v1.2.3": "v1.2.3", "": ""} {
		reader := sdkmetric.NewManualReader()
		provider, err := NewWithReader(Settings{ServiceName: "shop", ServiceVersion: version}, reader)
		suite.Require().NoError(err)

		var rm metricdata.ResourceMetrics
		suite.Require().NoError(reader.Collect(context.Background(), &rm))
		suite.Require().NoError(provider.Shutdown(context.Background()))

		name, _ := rm.Resource.Set().Value("service.name")
		suite.Equal("shop", name.AsString())
		got, ok := rm.Resource.Set().Value("service.version")
		suite.Equal(want != "", ok, "version %q", version)
		suite.Equal(want, got.AsString())
	}
}

// Shutdown exports the metrics a last time, to the path of the endpoint, so
// the last minute of an app that stops is not lost.
func (suite *metricxTestSuite) Test_GivenAnEndpoint_WhenShutdown_ThenTheMetricsAreExportedToItsPath() {
	rec, url := suite.receiver()
	provider, err := New(context.Background(), Settings{Endpoint: url + "/api/v1/otlp/v1/metrics", ServiceName: "shop", Interval: time.Hour})
	suite.Require().NoError(err)
	suite.True(provider.Enabled())
	counter, err := provider.Meter("test").Int64Counter("orders.created")
	suite.Require().NoError(err)
	counter.Add(context.Background(), 2)
	suite.Zero(rec.count(), "not before the interval")

	suite.Require().NoError(provider.Shutdown(context.Background()))

	suite.Require().Equal(1, rec.count())
	suite.Equal([]string{"/api/v1/otlp/v1/metrics"}, rec.paths)
	services, metrics := rec.names()
	suite.Equal(map[string]bool{"shop": true}, services)
	suite.True(metrics["orders.created"], "%v", metrics)
}

func (suite *metricxTestSuite) Test_GivenAnInterval_WhenItPasses_ThenTheMetricsAreExported() {
	rec, url := suite.receiver()
	provider, err := New(context.Background(), Settings{Endpoint: url + "/v1/metrics", ServiceName: "shop", Interval: 50 * time.Millisecond})
	suite.Require().NoError(err)
	defer provider.Shutdown(context.Background())

	suite.Eventually(func() bool { return rec.count() >= 2 }, 2*time.Second, 10*time.Millisecond)
}

func (suite *metricxTestSuite) Test_GivenNoInterval_WhenNew_ThenItIsTheDefault() {
	suite.Equal(time.Minute, DefaultInterval, "the default of OTEL_METRIC_EXPORT_INTERVAL")
	// the settings are the only source: the SDK does not read the variable
	suite.T().Setenv("OTEL_METRIC_EXPORT_INTERVAL", "20")
	rec, url := suite.receiver()
	provider, err := New(context.Background(), Settings{Endpoint: url + "/v1/metrics", ServiceName: "shop"})
	suite.Require().NoError(err)
	defer provider.Shutdown(context.Background())

	time.Sleep(200 * time.Millisecond)
	suite.Zero(rec.count(), "every minute")
}

// The provider measures the Go runtime, with no code of the app.
func (suite *metricxTestSuite) Test_GivenAProvider_WhenCollected_ThenItHasTheMetricsOfTheRuntime() {
	_, reader := testProvider(suite.T())

	metrics := collect(suite.T(), reader)

	var runtime []string
	for name := range metrics {
		if strings.HasPrefix(name, "go.") {
			runtime = append(runtime, name)
		}
	}
	suite.Contains(runtime, "go.goroutine.count", "%v", runtime)
	suite.Contains(runtime, "go.memory.used", "%v", runtime)
}

func (suite *metricxTestSuite) Test_GivenAProvider_WhenSetGlobals_ThenOtelMeterUsesItAndTheErrorsAreLogged() {
	previous, previousHandler := otel.GetMeterProvider(), otel.GetErrorHandler()
	defer func() {
		otel.SetMeterProvider(previous)
		otel.SetErrorHandler(previousHandler)
	}()
	provider, reader := testProvider(suite.T())
	log, logs := logtest.New()

	SetGlobals(provider, log)
	counter, err := otel.Meter("app").Int64Counter("orders.created", metric.WithUnit("{order}"))
	suite.Require().NoError(err)
	counter.Add(context.Background(), 1)
	otel.Handle(errors.New("export failed"))

	suite.Contains(collect(suite.T(), reader), "orders.created")
	record, ok := logs.Find("opentelemetry failed")
	suite.Require().True(ok)
	suite.Equal("WARN", record.Level.String())
	suite.Contains(record.Attrs["error"].(error).Error(), "export failed")
}

func (suite *metricxTestSuite) Test_GivenEndpoints_WhenValidateEndpoint_ThenOnlyHTTPURLsWithAHostPass() {
	for _, ok := range []string{"http://localhost:4318/v1/metrics", "https://otlp.example.com/v1/metrics", "http://prometheus:9090/api/v1/otlp/v1/metrics"} {
		suite.NoError(ValidateEndpoint(ok), ok)
	}
	for _, bad := range []string{"localhost:4318", "ftp://x/v1/metrics", "http://", "://x"} {
		suite.Error(ValidateEndpoint(bad), bad)
	}
}
