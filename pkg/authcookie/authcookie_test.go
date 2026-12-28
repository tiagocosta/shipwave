package authcookie

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type authCookieTestSuite struct {
	suite.Suite
	cookie RefreshToken
}

func TestAuthCookieTestSuite(t *testing.T) {
	suite.Run(t, new(authCookieTestSuite))
}

func (suite *authCookieTestSuite) SetupTest() {
	suite.cookie = RefreshToken{
		Transport:      TransportCookie,
		Name:           "shop_refresh_token",
		Domain:         "example.com",
		Path:           "/api/v1/auth",
		Secure:         true,
		Persist:        true,
		MaxAge:         7 * 24 * time.Hour,
		SameSite:       http.SameSiteStrictMode,
		AllowedOrigins: []string{"https://app.example.com"},
	}
}

// written returns the single cookie written by fn.
func (suite *authCookieTestSuite) written(fn func(w http.ResponseWriter)) *http.Cookie {
	rec := httptest.NewRecorder()
	fn(rec)
	cookies := rec.Result().Cookies()
	suite.Require().Len(cookies, 1)
	return cookies[0]
}

// request builds a refresh request to api.example.com, with the cookie and origin given.
func (suite *authCookieTestSuite) request(cookieValue, origin string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "https://api.example.com/api/v1/auth/refresh", nil)
	if cookieValue != "" {
		req.AddCookie(&http.Cookie{Name: "shop_refresh_token", Value: cookieValue})
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

func (suite *authCookieTestSuite) TestParseTransport() {
	for value, want := range map[string]Transport{
		"":        TransportBody,
		"cookie":  TransportCookie,
		" Body ":  TransportBody,
		"BOTH":    TransportBoth,
		"session": "",
	} {
		got, err := ParseTransport(value)
		if want == "" {
			suite.Error(err, "value %q", value)
			continue
		}
		suite.NoError(err, "value %q", value)
		suite.Equal(want, got, "value %q", value)
	}
}

func (suite *authCookieTestSuite) TestParseSameSite() {
	for value, want := range map[string]http.SameSite{
		"":       http.SameSiteStrictMode,
		"Strict": http.SameSiteStrictMode,
		"lax":    http.SameSiteLaxMode,
		"none":   http.SameSiteNoneMode,
	} {
		got, err := ParseSameSite(value)
		suite.NoError(err, "value %q", value)
		suite.Equal(want, got, "value %q", value)
	}

	_, err := ParseSameSite("loose")
	suite.Error(err)
}

func (suite *authCookieTestSuite) TestParseOrigins() {
	origins, err := ParseOrigins([]string{"https://App.Example.com/", "http://localhost:5173", "https://app.example.com"})

	suite.NoError(err)
	suite.Equal([]string{"https://app.example.com", "http://localhost:5173"}, origins, "normalized, without duplicates")

	empty, err := ParseOrigins(nil)
	suite.NoError(err)
	suite.Empty(empty)
}

func (suite *authCookieTestSuite) TestParseOriginsRefusesInvalidOrigins() {
	for _, value := range []string{
		"*",
		"app.example.com",
		"ftp://app.example.com",
		"https://app.example.com/path",
		"https://user@app.example.com",
		"https://app.example.com?x=1",
		"https://",
	} {
		_, err := ParseOrigins([]string{value})
		suite.Error(err, "value %q", value)
	}
}

func (suite *authCookieTestSuite) TestParseOriginsExplainsTheWildcard() {
	_, err := ParseOrigins([]string{"*"})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "list each allowed origin")
}

func (suite *authCookieTestSuite) TestValidate() {
	suite.NoError(suite.cookie.Validate())

	suite.cookie.SameSite = http.SameSiteNoneMode
	suite.cookie.Secure = false
	suite.Error(suite.cookie.Validate(), "browsers refuse SameSite=None without Secure")

	suite.cookie.Transport = TransportBody
	suite.NoError(suite.cookie.Validate(), "the cookie is not used with the body transport")

	suite.cookie.Transport = "session"
	suite.Error(suite.cookie.Validate())
}

func (suite *authCookieTestSuite) TestTransports() {
	for transport, want := range map[Transport][2]bool{
		TransportCookie: {false, true},
		TransportBody:   {true, false},
		TransportBoth:   {true, true},
		"":              {true, false},
	} {
		rt := RefreshToken{Transport: transport}
		suite.Equal(want[0], rt.InBody(), "transport %q in body", transport)
		suite.Equal(want[1], rt.InCookie(), "transport %q in cookie", transport)
	}
}

func (suite *authCookieTestSuite) TestSet() {
	cookie := suite.written(func(w http.ResponseWriter) { suite.cookie.Set(w, "raw-token") })

	suite.Equal("shop_refresh_token", cookie.Name)
	suite.Equal("raw-token", cookie.Value)
	suite.Equal("/api/v1/auth", cookie.Path)
	suite.Equal("example.com", cookie.Domain)
	suite.Equal(int((7 * 24 * time.Hour).Seconds()), cookie.MaxAge)
	suite.True(cookie.HttpOnly, "the JavaScript of the page must not read the token")
	suite.True(cookie.Secure)
	suite.Equal(http.SameSiteStrictMode, cookie.SameSite)
}

func (suite *authCookieTestSuite) TestSetWithoutPersistWritesASessionCookie() {
	suite.cookie.Persist = false

	cookie := suite.written(func(w http.ResponseWriter) { suite.cookie.Set(w, "raw-token") })

	suite.Zero(cookie.MaxAge)
	suite.True(cookie.Expires.IsZero())
}

func (suite *authCookieTestSuite) TestSetUsesDefaults() {
	rt := RefreshToken{Transport: TransportCookie}

	cookie := suite.written(func(w http.ResponseWriter) { rt.Set(w, "raw-token") })

	suite.Equal(DefaultName, cookie.Name)
	suite.Equal("/", cookie.Path)
	suite.True(cookie.HttpOnly)
}

func (suite *authCookieTestSuite) TestClear() {
	cookie := suite.written(func(w http.ResponseWriter) { suite.cookie.Clear(w) })

	suite.Equal("shop_refresh_token", cookie.Name)
	suite.Empty(cookie.Value)
	suite.Equal("/api/v1/auth", cookie.Path, "the browser only deletes a cookie with the same path")
	suite.Equal("example.com", cookie.Domain)
	suite.Negative(cookie.MaxAge)
}

func (suite *authCookieTestSuite) TestBodyTransportWritesNoCookie() {
	suite.cookie.Transport = TransportBody

	for _, fn := range []func(w http.ResponseWriter){
		func(w http.ResponseWriter) { suite.cookie.Set(w, "raw-token") },
		func(w http.ResponseWriter) { suite.cookie.Clear(w) },
	} {
		rec := httptest.NewRecorder()
		fn(rec)
		suite.Empty(rec.Result().Cookies())
	}
}

func (suite *authCookieTestSuite) TestFromRequestReadsTheCookie() {
	for _, origin := range []string{"", "https://api.example.com", "https://app.example.com", "https://APP.example.com"} {
		token, err := suite.cookie.FromRequest(suite.request("raw-token", origin), "")

		suite.NoError(err, "origin %q", origin)
		suite.Equal("raw-token", token, "origin %q", origin)
	}
}

func (suite *authCookieTestSuite) TestFromRequestRefusesOtherOrigins() {
	for _, origin := range []string{"https://evil.example.com", "http://app.example.com", "null"} {
		_, err := suite.cookie.FromRequest(suite.request("raw-token", origin), "")

		suite.ErrorIs(err, ErrOriginNotAllowed, "origin %q", origin)
	}
}

func (suite *authCookieTestSuite) TestFromRequestWithoutCookie() {
	_, err := suite.cookie.FromRequest(suite.request("", ""), "")
	suite.ErrorIs(err, ErrMissingToken)

	_, err = suite.cookie.FromRequest(suite.request("", "https://evil.example.com"), "")
	suite.ErrorIs(err, ErrMissingToken, "no cookie: nothing to protect")
}

func (suite *authCookieTestSuite) TestFromRequestCookieTransportIgnoresTheBody() {
	_, err := suite.cookie.FromRequest(suite.request("", ""), "body-token")

	suite.ErrorIs(err, ErrMissingToken, "with the cookie transport a token in the body is not accepted")
}

func (suite *authCookieTestSuite) TestFromRequestBodyTransport() {
	suite.cookie.Transport = TransportBody

	token, err := suite.cookie.FromRequest(suite.request("raw-token", ""), "body-token")
	suite.NoError(err)
	suite.Equal("body-token", token)

	_, err = suite.cookie.FromRequest(suite.request("raw-token", ""), "")
	suite.ErrorIs(err, ErrMissingToken, "with the body transport the cookie is not read")
}

func (suite *authCookieTestSuite) TestFromRequestBothTransport() {
	suite.cookie.Transport = TransportBoth

	token, err := suite.cookie.FromRequest(suite.request("raw-token", ""), "body-token")
	suite.NoError(err)
	suite.Equal("body-token", token, "the body comes first")

	token, err = suite.cookie.FromRequest(suite.request("raw-token", ""), "")
	suite.NoError(err)
	suite.Equal("raw-token", token)
}
