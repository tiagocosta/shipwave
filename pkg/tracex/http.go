package tracex

import (
	"net/http"

	"github.com/tiagocosta/shipwave/pkg/httpx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// The paths of the probes, which are not traced (see httpx.IsProbe).
const (
	LivenessPath  = httpx.LivenessPath
	ReadinessPath = httpx.ReadinessPath
)

// HTTP returns the middleware that runs each request in a server span of
// provider: it continues the trace of the traceparent header, when the
// caller sends one (see Propagator), or starts a new one. The span has the
// method, the status and the request_id of the request (put it after
// httpmw.RequestID); a 5xx marks it as an error, a 4xx does not. It is named
// after the method until the router names it after the route (SetRoute).
// The requests of LivenessPath and ReadinessPath are not traced.
func HTTP(provider trace.TracerProvider) func(http.Handler) http.Handler {
	middleware := otelhttp.NewMiddleware("http.server",
		otelhttp.WithTracerProvider(provider),
		otelhttp.WithPropagators(Propagator()),
		otelhttp.WithFilter(traced),
	)
	return func(next http.Handler) http.Handler {
		return middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if id, ok := requestid.From(r.Context()); ok {
				trace.SpanFromContext(r.Context()).SetAttributes(attribute.String("request_id", id))
			}
			next.ServeHTTP(w, r)
		}))
	}
}

// traced tells whether the request r is traced: all but the probes.
func traced(r *http.Request) bool {
	return !httpx.IsProbe(r)
}

// SetRoute names the span of r after the route that matched it, such as
// "GET /users/{id}", and sets its http.route: the router calls it, as only it
// knows the route. A span named after the path itself ("GET /users/7") would
// make a name for each user. Without a recording span, it does nothing.
func SetRoute(r *http.Request, route string) {
	span := trace.SpanFromContext(r.Context())
	span.SetName(r.Method + " " + route)
	span.SetAttributes(attribute.String("http.route", route))
}
