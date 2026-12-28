package metricx

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpmw"
	"github.com/tiagocosta/shipwave/pkg/httpx"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type httpTestSuite struct {
	suite.Suite
	provider *Provider
	reader   *sdkmetric.ManualReader
}

func TestHTTPTestSuite(t *testing.T) {
	suite.Run(t, new(httpTestSuite))
}

func (suite *httpTestSuite) SetupTest() {
	suite.provider, suite.reader = testProvider(suite.T())
}

// serve serves req with handler inside HTTP, and returns the response.
func (suite *httpTestSuite) serve(req *http.Request, handler http.HandlerFunc) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	HTTP(suite.provider)(handler).ServeHTTP(rec, req)
	return rec
}

// durations returns the points of the duration histogram.
func (suite *httpTestSuite) durations() []metricdata.HistogramDataPoint[float64] {
	m, ok := collect(suite.T(), suite.reader)[HTTPServerDuration]
	if !ok {
		return nil
	}
	suite.Equal("s", m.Unit)
	return m.Data.(metricdata.Histogram[float64]).DataPoints
}

func routed(route string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		SetRoute(r, route)
		w.WriteHeader(status)
	}
}

// The route is the router's pattern: the path of each user would make a
// series for each one.
func (suite *httpTestSuite) Test_GivenARoutedRequest_WhenServed_ThenItsDurationIsMeasuredByMethodStatusAndRoute() {
	suite.serve(httptest.NewRequest(http.MethodGet, "/api/v1/users/7", nil), routed("/api/v1/users/{id}", http.StatusOK))
	suite.serve(httptest.NewRequest(http.MethodGet, "/api/v1/users/8", nil), routed("/api/v1/users/{id}", http.StatusOK))
	suite.serve(httptest.NewRequest(http.MethodGet, "/api/v1/users/9", nil), routed("/api/v1/users/{id}", http.StatusNotFound))

	points := suite.durations()

	suite.Require().Len(points, 2, "one series per method, status and route")
	byStatus := map[any]metricdata.HistogramDataPoint[float64]{}
	for _, point := range points {
		byStatus[attrs(point.Attributes)["http.response.status_code"]] = point
	}
	suite.Equal(map[string]any{"http.request.method": "GET", "http.response.status_code": int64(200), "http.route": "/api/v1/users/{id}"},
		attrs(byStatus[int64(200)].Attributes))
	suite.Equal(uint64(2), byStatus[int64(200)].Count)
	suite.Equal(uint64(1), byStatus[int64(404)].Count)
	suite.Equal([]float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}, byStatus[int64(200)].Bounds, "the buckets of the semantic conventions")
}

func (suite *httpTestSuite) Test_GivenARequestNoRouteMatched_WhenServed_ThenItHasNoRoute() {
	suite.serve(httptest.NewRequest(http.MethodGet, "/nope/42", nil), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	points := suite.durations()

	suite.Require().Len(points, 1)
	suite.Equal(map[string]any{"http.request.method": "GET", "http.response.status_code": int64(404)}, attrs(points[0].Attributes))
}

func (suite *httpTestSuite) Test_GivenAHandlerThatWritesNoStatus_WhenServed_ThenIt200() {
	suite.serve(httptest.NewRequest(http.MethodPost, "/x", nil), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	suite.Equal(int64(200), attrs(suite.durations()[0].Attributes)["http.response.status_code"])
}

func (suite *httpTestSuite) Test_GivenAMethodOfItsOwn_WhenServed_ThenItIsOther() {
	suite.serve(httptest.NewRequest("BREW", "/coffee", nil), routed("/coffee", http.StatusTeapot))

	suite.Equal("_OTHER", attrs(suite.durations()[0].Attributes)["http.request.method"])
}

func (suite *httpTestSuite) Test_GivenTheProbes_WhenServed_ThenTheyAreNotMeasured() {
	for _, path := range []string{httpx.LivenessPath, httpx.ReadinessPath} {
		served := false
		suite.serve(httptest.NewRequest(http.MethodGet, path, nil), func(w http.ResponseWriter, r *http.Request) {
			served = true
		})
		suite.True(served, path)
	}

	suite.Empty(suite.durations())
	suite.NotContains(collect(suite.T(), suite.reader), HTTPServerActiveRequests)
}

func (suite *httpTestSuite) Test_GivenASlowRequest_WhenServed_ThenItsDurationIsInSeconds() {
	suite.serve(httptest.NewRequest(http.MethodGet, "/slow", nil), func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	})

	point := suite.durations()[0]
	suite.GreaterOrEqual(point.Sum, 0.05)
	suite.Less(point.Sum, 1.0)
}

// Put before the recovery, a panic is measured as the 500 the client gets.
func (suite *httpTestSuite) Test_GivenAPanicRecoveredInside_WhenServed_ThenItIsMeasuredAs500() {
	handler := httpmw.Chain(HTTP(suite.provider), httpmw.Recovery(slog.New(slog.DiscardHandler)))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetRoute(r, "/boom")
		panic("boom")
	}))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/boom", nil))

	suite.Equal(map[string]any{"http.request.method": "GET", "http.response.status_code": int64(500), "http.route": "/boom"},
		attrs(suite.durations()[0].Attributes))
}

func (suite *httpTestSuite) Test_GivenARequestInProgress_WhenCollected_ThenItIsActive() {
	active := func() int64 {
		m, ok := collect(suite.T(), suite.reader)[HTTPServerActiveRequests]
		if !ok {
			return -1
		}
		var total int64
		for _, point := range m.Data.(metricdata.Sum[int64]).DataPoints {
			suite.Equal(map[string]any{"http.request.method": "GET"}, attrs(point.Attributes))
			total += point.Value
		}
		return total
	}
	var during int64

	suite.serve(httptest.NewRequest(http.MethodGet, "/x", nil), func(w http.ResponseWriter, r *http.Request) {
		during = active()
	})

	suite.Equal(int64(1), during)
	suite.Equal(int64(0), active())
}

// The writer keeps what the server's writer can do, such as streaming.
func (suite *httpTestSuite) Test_GivenAHandlerThatFlushes_WhenServed_ThenTheWriterIsAFlusher() {
	rec := suite.serve(httptest.NewRequest(http.MethodGet, "/stream", nil), func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		suite.Require().True(ok)
		_, _ = w.Write([]byte("part"))
		flusher.Flush()
	})

	suite.True(rec.Flushed)
}

func (suite *httpTestSuite) Test_GivenARequestOutsideHTTP_WhenSetRoute_ThenNothingHappens() {
	suite.NotPanics(func() { SetRoute(httptest.NewRequest(http.MethodGet, "/", nil), "/x") })
}
