package httpmw

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

type corsTestSuite struct {
	suite.Suite
	handler http.Handler
	handled bool
}

func TestCorsTestSuite(t *testing.T) {
	suite.Run(t, new(corsTestSuite))
}

func (suite *corsTestSuite) SetupTest() {
	suite.handled = false
	suite.handler = cors{origins: []string{"https://app.example.com", "http://localhost:5173"}}.handler(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			suite.handled = true
			w.WriteHeader(http.StatusOK)
		}))
}

func (suite *corsTestSuite) serve(method, origin string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/auth/refresh", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	suite.handler.ServeHTTP(rec, req)
	return rec
}

func (suite *corsTestSuite) preflight(origin string) *httptest.ResponseRecorder {
	return suite.serve(http.MethodOptions, origin, map[string]string{
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "content-type",
	})
}

func (suite *corsTestSuite) TestPreflightFromAnAllowedOrigin() {
	for _, origin := range []string{"https://app.example.com", "http://localhost:5173", "HTTPS://APP.EXAMPLE.COM/"} {
		suite.handled = false
		rec := suite.preflight(origin)

		suite.Equal(http.StatusNoContent, rec.Code, origin)
		suite.Equal(origin, rec.Header().Get("Access-Control-Allow-Origin"), origin)
		suite.Equal("true", rec.Header().Get("Access-Control-Allow-Credentials"), origin)
		suite.Equal(corsAllowMethods, rec.Header().Get("Access-Control-Allow-Methods"), origin)
		suite.Equal("Authorization, Content-Type, X-Request-ID", rec.Header().Get("Access-Control-Allow-Headers"),
			"%s: a page may send its own request id", origin)
		suite.Empty(rec.Header().Get("Access-Control-Expose-Headers"), "the preflight has no body to read")
		suite.Equal("600", rec.Header().Get("Access-Control-Max-Age"), origin)
		suite.Equal([]string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"}, rec.Header().Values("Vary"), origin)
		suite.False(suite.handled, "a preflight does not reach the app")
	}
}

func (suite *corsTestSuite) TestPreflightFromAnotherOriginIsRefused() {
	rec := suite.preflight("https://evil.example.com")

	suite.Equal(http.StatusForbidden, rec.Code)
	suite.Empty(rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Contains(rec.Header().Values("Vary"), "Access-Control-Request-Method")
	suite.False(suite.handled)
}

func (suite *corsTestSuite) TestRequestFromAnAllowedOrigin() {
	rec := suite.serve(http.MethodPost, "https://app.example.com", nil)

	suite.Equal(http.StatusOK, rec.Code)
	suite.True(suite.handled)
	suite.Equal("https://app.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Equal("true", rec.Header().Get("Access-Control-Allow-Credentials"))
	suite.Empty(rec.Header().Get("Access-Control-Allow-Methods"), "only the preflight lists the methods")
	suite.Equal("Retry-After, X-Request-ID", rec.Header().Get("Access-Control-Expose-Headers"),
		"the page reads the wait of a 429 and the id to report")
	suite.Equal([]string{"Origin"}, rec.Header().Values("Vary"), "caches must not mix the responses of each origin")
}

func (suite *corsTestSuite) TestRequestFromAnotherOriginGetsNoCorsHeaders() {
	rec := suite.serve(http.MethodPost, "https://evil.example.com", nil)

	// The request is not refused here: without CORS headers the browser does
	// not give the response to the page, and the cookie has its own origin check.
	suite.Equal(http.StatusOK, rec.Code)
	suite.True(suite.handled)
	suite.Empty(rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Empty(rec.Header().Get("Access-Control-Allow-Credentials"))
	suite.Empty(rec.Header().Get("Access-Control-Expose-Headers"))
}

func (suite *corsTestSuite) TestRequestWithoutOrigin() {
	rec := suite.serve(http.MethodPost, "", nil)

	suite.Equal(http.StatusOK, rec.Code)
	suite.True(suite.handled)
	suite.Empty(rec.Header().Get("Access-Control-Allow-Origin"))
	suite.Empty(rec.Header().Values("Vary"))
}

func (suite *corsTestSuite) TestOptionsWithoutPreflightHeadersIsNotAPreflight() {
	rec := suite.serve(http.MethodOptions, "https://app.example.com", nil)

	suite.Equal(http.StatusOK, rec.Code)
	suite.True(suite.handled, "a plain OPTIONS goes to the app")
	suite.Empty(rec.Header().Get("Access-Control-Allow-Methods"))
}
