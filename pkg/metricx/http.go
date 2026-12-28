package metricx

import (
	"context"
	"net/http"
	"time"

	"github.com/felixge/httpsnoop"
	"github.com/tiagocosta/shipwave/pkg/httpx"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// The instruments of HTTP, as the semantic conventions name them.
const (
	HTTPServerDuration       = "http.server.request.duration"
	HTTPServerActiveRequests = "http.server.active_requests"
)

// DurationBuckets are the bucket boundaries, in seconds, of the durations of
// the requests and the messages: those the semantic conventions advise for
// http.server.request.duration and the messaging durations. Use them for the
// app's own durations too (metric.WithExplicitBucketBoundaries).
var DurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// methods are the HTTP methods measured by their name: any other is
// "_OTHER", so a client cannot make a series for each method it invents.
var methods = map[string]bool{
	http.MethodGet: true, http.MethodHead: true, http.MethodPost: true, http.MethodPut: true,
	http.MethodPatch: true, http.MethodDelete: true, http.MethodConnect: true,
	http.MethodOptions: true, http.MethodTrace: true,
}

type routeKey struct{}

// route is where the router writes the route of a request (SetRoute), which
// HTTP reads once the request is served.
type route struct {
	pattern string
}

// HTTP returns the middleware that measures each request with the
// instruments of provider: its duration (HTTPServerDuration, a histogram in
// seconds) by method, status code and route, and the requests in progress
// (HTTPServerActiveRequests) by method. The route is the one the router
// names (SetRoute), such as "/users/{id}", never the path itself; a request
// no route matched has none. The probes are not measured. Put it before
// httpmw.Recovery, so a panic is measured as the 500 it is answered with.
func HTTP(provider metric.MeterProvider) func(http.Handler) http.Handler {
	meter := provider.Meter(scope)
	duration, err := meter.Float64Histogram(HTTPServerDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Duration of HTTP server requests."),
		metric.WithExplicitBucketBoundaries(DurationBuckets...))
	if err != nil {
		otel.Handle(err)
	}
	active, err := meter.Int64UpDownCounter(HTTPServerActiveRequests,
		metric.WithUnit("{request}"),
		metric.WithDescription("Number of active HTTP server requests."))
	if err != nil {
		otel.Handle(err)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if httpx.IsProbe(r) {
				next.ServeHTTP(w, r)
				return
			}

			method := attribute.String("http.request.method", methodOf(r))
			active.Add(r.Context(), 1, metric.WithAttributes(method))
			defer active.Add(r.Context(), -1, metric.WithAttributes(method))

			routed := &route{}
			r = r.WithContext(context.WithValue(r.Context(), routeKey{}, routed))
			start := time.Now()
			m := httpsnoop.CaptureMetrics(next, w, r)

			attrs := []attribute.KeyValue{method, attribute.Int("http.response.status_code", m.Code)}
			if routed.pattern != "" {
				attrs = append(attrs, attribute.String("http.route", routed.pattern))
			}
			duration.Record(r.Context(), time.Since(start).Seconds(), metric.WithAttributes(attrs...))
		})
	}
}

// SetRoute sets the route that matched r, such as "/users/{id}", for its
// measures: the router calls it, as only it knows the route. Outside HTTP,
// it does nothing.
func SetRoute(r *http.Request, pattern string) {
	if routed, ok := r.Context().Value(routeKey{}).(*route); ok {
		routed.pattern = pattern
	}
}

func methodOf(r *http.Request) string {
	if methods[r.Method] {
		return r.Method
	}
	return "_OTHER"
}
