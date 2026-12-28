package httpmw

import (
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpx"
)

type middlewareTestSuite struct {
	suite.Suite
	calls []string
}

func TestMiddlewareTestSuite(t *testing.T) {
	suite.Run(t, new(middlewareTestSuite))
}

func (suite *middlewareTestSuite) SetupTest() {
	suite.calls = nil
}

func (suite *middlewareTestSuite) track(name string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			suite.calls = append(suite.calls, name+" in")
			next.ServeHTTP(w, r)
			suite.calls = append(suite.calls, name+" out")
		})
	}
}

func (suite *middlewareTestSuite) serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (suite *middlewareTestSuite) TestChainRunsTheFirstMiddlewareOutermost() {
	h := Chain(suite.track("a"), suite.track("b"), suite.track("c"))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		suite.calls = append(suite.calls, "handler")
	}))

	suite.serve(h, httptest.NewRequest(http.MethodGet, "/", nil))

	suite.Equal([]string{"a in", "b in", "c in", "handler", "c out", "b out", "a out"}, suite.calls)
}

func (suite *middlewareTestSuite) TestChainWithoutMiddlewares() {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

	suite.Equal(http.StatusTeapot, suite.serve(Chain()(h), httptest.NewRequest(http.MethodGet, "/", nil)).Code)
}

// The log is outside the recovery and inside the client IP and the request
// id: a panic is logged as a 500 from the forwarded client, both records with
// the id of the request.
func (suite *middlewareTestSuite) TestTheMiddlewaresTogether() {
	log, logs := logtest.New()
	realIP, err := RealIP([]string{"10.0.0.0/8"})
	suite.Require().NoError(err)
	cors, err := CORS([]string{"https://app.example.com/"})
	suite.Require().NoError(err)
	h := Chain(realIP, RequestID(), Logger(log, logx.Requests{}), Recovery(log), cors)(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	req.Header.Set("Origin", "https://app.example.com")
	rec := suite.serve(h, req)

	suite.Equal(http.StatusInternalServerError, rec.Code)
	suite.Equal("https://app.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Equal([]string{"http panic", "http request"}, logs.Messages(), "the panic is logged first, then the request")
	request, _ := logs.Find("http request")
	suite.Equal(int64(http.StatusInternalServerError), request.Attrs["status"])
	suite.Equal("203.0.113.7", request.Attrs["ip"], "the forwarded client")
	panicked, _ := logs.Find("http panic")
	suite.Equal(rec.Header().Get("X-Request-ID"), request.Attrs["request_id"])
	suite.Equal(rec.Header().Get("X-Request-ID"), panicked.Attrs["request_id"])
	suite.NotEmpty(panicked.Attrs["request_id"])
}

func (suite *middlewareTestSuite) TestRealIPWithoutTrustedProxies() {
	realIP, err := RealIP(nil)
	suite.Require().NoError(err)
	var ip, forwarded string
	h := realIP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ip, forwarded = httpx.ClientIP(r), r.Header.Get("X-Forwarded-For")
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	suite.serve(h, req)

	suite.Equal("10.0.0.1", ip, "no trusted proxy: the header is ignored")
	suite.Empty(forwarded, "and removed")
}

func (suite *middlewareTestSuite) TestInvalidTrustedProxies() {
	realIP, err := RealIP([]string{"127.0.0.1", "not-an-ip"})

	suite.Nil(realIP)
	suite.EqualError(err, `invalid trusted proxies: "not-an-ip" is not an IP or CIDR`)
}

func (suite *middlewareTestSuite) TestCORSWithoutOriginsPassesEveryRequestOn() {
	cors, err := CORS(nil)
	suite.Require().NoError(err)
	called := false
	h := cors(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))

	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := suite.serve(h, req)

	suite.True(called, "the preflight goes to the app")
	suite.Empty(rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Empty(rec.Header().Values("Vary"))
}

func (suite *middlewareTestSuite) TestCORSAnswersThePreflight() {
	cors, err := CORS([]string{"https://app.example.com"})
	suite.Require().NoError(err)
	called := false
	h := cors(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))

	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := suite.serve(h, req)

	suite.Equal(http.StatusNoContent, rec.Code)
	suite.False(called)
}

func (suite *middlewareTestSuite) TestInvalidCorsOrigins() {
	for _, origins := range [][]string{{"*"}, {"app.example.com"}, {"https://app.example.com/path"}} {
		cors, err := CORS(origins)

		suite.Nil(cors, "%v", origins)
		suite.Require().Error(err, "%v", origins)
		suite.Contains(err.Error(), "invalid CORS origins", "%v", origins)
	}
}

func (suite *middlewareTestSuite) TestLoggerAndRecovery() {
	log, logs := logtest.New()
	h := Chain(Logger(log, logx.Requests{}), Recovery(log))(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))

	req := httptest.NewRequest(http.MethodPost, "/users?token=secret", nil)
	rec := httptest.NewRecorder()
	suite.NotPanics(func() { h.ServeHTTP(rec, req) })

	suite.Equal(http.StatusInternalServerError, rec.Code)
	request, ok := logs.Find("http request")
	suite.Require().True(ok)
	suite.Equal("POST", request.Attrs["method"])
	suite.Equal("/users", request.Attrs["path"], "the query string is not logged")
	suite.Equal(int64(http.StatusInternalServerError), request.Attrs["status"])
	panicked, ok := logs.Find("http panic")
	suite.Require().True(ok)
	suite.Equal("boom", panicked.Attrs["panic"])
}
