package metricx

import (
	"net/http"
	"strconv"
	"time"

	"github.com/tiagocosta/shipwave/pkg/internal/httperr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// HTTPClientDuration is the instrument of the requests the app sends, as the
// semantic conventions name it.
const HTTPClientDuration = "http.client.request.duration"

// HTTPClient returns the wrapper of a transport that measures each request
// to the service called name with the instruments of provider, for
// httpclient.WithTransport:
//
//	httpclient.New(settings, httpclient.WithTransport(metricx.HTTPClient(provider, "billing")))
//
// It measures the duration until the headers of the answer
// (HTTPClientDuration, a histogram in seconds), by service
// (service.peer.name), method and status code, with error.type when it
// fails: the status from 400 up, or the kind of failure (timeout, network,
// canceled...). Neither the path, which may have an id, nor the host, which
// a redirect chooses, is measured. There each attempt of a retried request
// is measured, and a request the open circuit stops, which is not sent, is
// not. With the tracing too, put it before tracex.HTTPClient.
func HTTPClient(provider metric.MeterProvider, name string) func(http.RoundTripper) http.RoundTripper {
	duration, err := provider.Meter(scope).Float64Histogram(HTTPClientDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Duration of HTTP client requests."),
		metric.WithExplicitBucketBoundaries(DurationBuckets...))
	if err != nil {
		otel.Handle(err)
	}
	return func(next http.RoundTripper) http.RoundTripper {
		return &clientTransport{next: next, duration: duration, service: attribute.String("service.peer.name", name)}
	}
}

type clientTransport struct {
	next     http.RoundTripper
	duration metric.Float64Histogram
	service  attribute.KeyValue
}

func (t *clientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.next.RoundTrip(req)
	elapsed := time.Since(start).Seconds()

	attrs := []attribute.KeyValue{t.service, attribute.String("http.request.method", methodOf(req))}
	if err != nil {
		attrs = append(attrs, attribute.String("error.type", httperr.Kind(req.Context(), err)))
	} else {
		attrs = append(attrs, attribute.Int("http.response.status_code", resp.StatusCode))
		if resp.StatusCode >= 400 {
			attrs = append(attrs, attribute.String("error.type", strconv.Itoa(resp.StatusCode)))
		}
	}
	t.duration.Record(req.Context(), elapsed, metric.WithAttributes(attrs...))
	return resp, err
}
