package tracex

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpmw"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

type httpTestSuite struct {
	suite.Suite
	recorder *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
}

func TestHTTPTestSuite(t *testing.T) {
	suite.Run(t, new(httpTestSuite))
}

func (suite *httpTestSuite) SetupTest() {
	suite.recorder = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.recorder))
}

// serve runs req through the request id and tracing middlewares, to h.
func (suite *httpTestSuite) serve(req *http.Request, h http.HandlerFunc) sdktrace.ReadOnlySpan {
	httpmw.Chain(httpmw.RequestID(), HTTP(suite.provider))(h).ServeHTTP(httptest.NewRecorder(), req)
	spans := suite.recorder.Ended()
	suite.Require().Len(spans, 1)
	return spans[0]
}

// attr is the value of the attribute key of span, or "" without it.
func attr(span sdktrace.ReadOnlySpan, key attribute.Key) string {
	for _, a := range span.Attributes() {
		if a.Key == key {
			return a.Value.Emit()
		}
	}
	return ""
}

func (suite *httpTestSuite) Test_GivenARouteThatMatched_WhenServed_ThenTheSpanIsNamedAfterIt() {
	req := httptest.NewRequest(http.MethodGet, "/users/7?token=secret", nil)
	req.Header.Set("X-Request-ID", "r-1")

	span := suite.serve(req, func(w http.ResponseWriter, r *http.Request) {
		SetRoute(r, "/users/{id}")
	})

	suite.Equal("GET /users/{id}", span.Name(), "the route, not the path of each user")
	suite.Equal(trace.SpanKindServer, span.SpanKind())
	suite.Equal("/users/{id}", attr(span, "http.route"))
	suite.Equal("r-1", attr(span, "request_id"), "found by the id the client has")
	suite.Equal("200", attr(span, "http.response.status_code"))
	suite.Equal(codes.Unset, span.Status().Code)
}

func (suite *httpTestSuite) Test_GivenNoRouteMatched_WhenServed_ThenTheSpanIsNamedAfterTheMethod() {
	span := suite.serve(httptest.NewRequest(http.MethodPost, "/nowhere", nil), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	suite.Equal("POST", span.Name())
	suite.Empty(attr(span, "http.route"))
	suite.Equal(codes.Unset, span.Status().Code, "a 4xx is the client's error, not the server's")
}

func (suite *httpTestSuite) Test_GivenAServerError_WhenServed_ThenTheSpanIsAnError() {
	span := suite.serve(httptest.NewRequest(http.MethodGet, "/", nil), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	suite.Equal(codes.Error, span.Status().Code)
}

func (suite *httpTestSuite) Test_GivenATraceparent_WhenServed_ThenTheSpanContinuesTheCallersTrace() {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	var inHandler trace.SpanContext

	span := suite.serve(req, func(w http.ResponseWriter, r *http.Request) {
		inHandler = trace.SpanContextFromContext(r.Context())
	})

	suite.Equal("0af7651916cd43dd8448eb211c80319c", span.SpanContext().TraceID().String())
	suite.Equal("b7ad6b7169203331", span.Parent().SpanID().String())
	suite.True(span.Parent().IsRemote())
	suite.Equal(span.SpanContext(), inHandler, "the handler runs in the span")
}

// The probes call the liveness and the readiness every few seconds: their
// requests would bury the others.
func (suite *httpTestSuite) Test_GivenTheProbes_WhenServed_ThenTheyAreNotTraced() {
	for _, path := range []string{LivenessPath, ReadinessPath} {
		suite.SetupTest()
		served := false
		handler := httpmw.Chain(httpmw.RequestID(), HTTP(suite.provider))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			served = true
			SetRoute(r, path)
		}))

		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))

		suite.True(served, path)
		suite.Empty(suite.recorder.Ended(), path)
	}
}

func (suite *httpTestSuite) Test_GivenAPathThatStartsLikeAProbe_WhenServed_ThenItIsTraced() {
	for _, path := range []string{"/livezz", "/readyz/db", "/api/v1/readyz", "/health"} {
		suite.SetupTest()

		span := suite.serve(httptest.NewRequest(http.MethodGet, path, nil), func(http.ResponseWriter, *http.Request) {})

		suite.Equal("GET", span.Name(), path)
	}
}

func (suite *httpTestSuite) Test_GivenNoRecordingSpan_WhenSetRoute_ThenNothingHappens() {
	_, span := noop.NewTracerProvider().Tracer("test").Start(httptest.NewRequest(http.MethodGet, "/", nil).Context(), "x")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(trace.ContextWithSpan(req.Context(), span))

	suite.NotPanics(func() { SetRoute(req, "/users/{id}") })
	suite.NotPanics(func() { SetRoute(httptest.NewRequest(http.MethodGet, "/", nil), "/users/{id}") })
}
