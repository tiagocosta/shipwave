package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/internal/testcerts"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

type httpclientTestSuite struct {
	suite.Suite
	ctx context.Context
}

func TestHttpclientTestSuite(t *testing.T) {
	suite.Run(t, new(httpclientTestSuite))
}

func (suite *httpclientTestSuite) SetupTest() {
	suite.ctx = context.Background()
}

// serve starts a server with handler until the test ends.
func (suite *httpclientTestSuite) serve(handler http.HandlerFunc) *httptest.Server {
	server := httptest.NewServer(handler)
	suite.T().Cleanup(server.Close)
	return server
}

func (suite *httpclientTestSuite) client(s Settings, opts ...Option) *Client {
	client, err := New(s, opts...)
	suite.Require().NoError(err)
	suite.T().Cleanup(client.CloseIdleConnections)
	return client
}

// status answers code with body.
func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

type invoice struct {
	ID    string `json:"id"`
	Total int    `json:"total"`
}

func (suite *httpclientTestSuite) Test_GivenABaseURLWithAPath_WhenDo_ThenItSendsAndReadsJSONAtThePathUnderIt() {
	var got *http.Request
	var body invoice
	server := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		got = r
		suite.NoError(json.NewDecoder(r.Body).Decode(&body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"inv-1","total":42}`)
	})
	client := suite.client(Settings{BaseURL: server.URL + "/v1/"})

	var out invoice
	err := client.Do(suite.ctx, http.MethodPost, "/invoices/a%2Fb?status=open&x=1", invoice{Total: 42}, &out)

	suite.Require().NoError(err)
	suite.Equal(invoice{ID: "inv-1", Total: 42}, out)
	suite.Equal(http.MethodPost, got.Method)
	suite.Equal("/v1/invoices/a%2Fb", got.URL.EscapedPath(), "the escaping of the path is kept")
	suite.Equal("status=open&x=1", got.URL.RawQuery)
	suite.Equal("application/json", got.Header.Get("Content-Type"))
	suite.Equal("application/json", got.Header.Get("Accept"))
	suite.Equal(invoice{Total: 42}, body)
}

func (suite *httpclientTestSuite) Test_GivenNoBodyAndNoOut_WhenDo_ThenItSendsNoBodyAndIgnoresTheAnswer() {
	var got *http.Request
	var length int64 = -2
	server := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		got, length = r, r.ContentLength
		_, _ = io.WriteString(w, "not json")
	})
	client := suite.client(Settings{BaseURL: server.URL})

	suite.Require().NoError(client.Do(suite.ctx, http.MethodDelete, "invoices/1", nil, nil))

	suite.Equal("/invoices/1", got.URL.Path, "a path without / is under the base URL too")
	suite.Zero(length)
	suite.Empty(got.Header.Get("Content-Type"))
	suite.Empty(got.Header.Get("Accept"))
}

func (suite *httpclientTestSuite) Test_GivenA204_WhenDoWithAnOut_ThenItIsLeftAsItIs() {
	server := suite.serve(status(http.StatusNoContent, ""))
	client := suite.client(Settings{BaseURL: server.URL})

	out := invoice{ID: "kept"}
	suite.Require().NoError(client.Do(suite.ctx, http.MethodPut, "/invoices/1", invoice{}, &out))
	suite.Equal("kept", out.ID)
}

func (suite *httpclientTestSuite) Test_GivenAnAnswerThatIsNotJSON_WhenDo_ThenItFailsToDecode() {
	server := suite.serve(status(http.StatusOK, "<html>"))
	client := suite.client(Settings{BaseURL: server.URL})

	var out invoice
	err := client.Do(suite.ctx, http.MethodGet, "/invoices/1", nil, &out)

	suite.Require().ErrorContains(err, "GET "+server.URL+"/invoices/1: decode the response")
	suite.NotErrorIs(err, ErrUnavailable)
}

func (suite *httpclientTestSuite) Test_GivenAMaxResponseSize_WhenTheAnswerIsLarger_ThenDoFails() {
	server := suite.serve(status(http.StatusOK, `"`+strings.Repeat("a", 20)+`"`))
	client := suite.client(Settings{BaseURL: server.URL, MaxResponseSize: 10})

	var out string
	err := client.Do(suite.ctx, http.MethodGet, "/big", nil, &out)
	suite.ErrorIs(err, ErrResponseTooLarge)
	suite.ErrorContains(err, "over 10 bytes")

	client = suite.client(Settings{BaseURL: server.URL, MaxResponseSize: 22})
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/big", nil, &out), "exactly at the limit")
	suite.Equal(strings.Repeat("a", 20), out)
}

func (suite *httpclientTestSuite) Test_GivenAToken_WhenARequestIsSent_ThenItCarriesItAsBearerOrInTheAuthHeader() {
	var auth, key string
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) {
		auth, key = r.Header.Get("Authorization"), r.Header.Get("X-API-Key")
	})

	suite.Require().NoError(suite.client(Settings{BaseURL: server.URL, Token: "s3cret"}).Do(suite.ctx, http.MethodGet, "/", nil, nil))
	suite.Equal("Bearer s3cret", auth)
	suite.Empty(key)

	suite.Require().NoError(suite.client(Settings{BaseURL: server.URL, Token: "s3cret", AuthHeader: "X-API-Key"}).Do(suite.ctx, http.MethodGet, "/", nil, nil))
	suite.Empty(auth)
	suite.Equal("s3cret", key)

	suite.Require().NoError(suite.client(Settings{BaseURL: server.URL}).Do(suite.ctx, http.MethodGet, "/", nil, nil))
	suite.Empty(auth, "no token, no header")

	client := suite.client(Settings{BaseURL: server.URL, Token: "s3cret"})
	req, err := client.NewRequest(suite.ctx, http.MethodGet, "/", nil)
	suite.Require().NoError(err)
	req.Header.Set("Authorization", "Basic other")
	resp, err := client.HTTPClient().Do(req)
	suite.Require().NoError(err)
	suite.Require().NoError(resp.Body.Close())
	suite.Equal("Basic other", auth, "the header of the request wins")
	suite.Equal("Basic other", req.Header.Get("Authorization"), "and the request is not changed")
}

func (suite *httpclientTestSuite) Test_GivenARedirectToAnotherHost_WhenFollowed_ThenTheTokenIsNotSentThere() {
	var elsewhere http.Header
	other := suite.serve(func(_ http.ResponseWriter, r *http.Request) { elsewhere = r.Header })
	var here []string
	server := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		here = append(here, r.URL.Path+" "+r.Header.Get("X-API-Key"))
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		http.Redirect(w, r, other.URL+"/away", http.StatusFound)
	})
	client := suite.client(Settings{BaseURL: server.URL, Token: "s3cret", AuthHeader: "X-API-Key"})

	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/start", nil, nil))

	suite.Equal([]string{"/start s3cret", "/next s3cret"}, here, "a redirect in the service keeps it")
	suite.Require().NotNil(elsewhere)
	suite.Empty(elsewhere.Get("X-API-Key"))
}

func (suite *httpclientTestSuite) Test_GivenARequestIDInTheContext_WhenARequestIsSent_ThenItCarriesIt() {
	var id string
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) { id = r.Header.Get(requestid.Header) })
	client := suite.client(Settings{BaseURL: server.URL})

	suite.Require().NoError(client.Do(requestid.With(suite.ctx, "req-1"), http.MethodGet, "/", nil, nil))
	suite.Equal("req-1", id)

	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, nil))
	suite.Empty(id, "none in the context, none sent")

	req, err := client.NewRequest(requestid.With(suite.ctx, "req-1"), http.MethodGet, "/", nil)
	suite.Require().NoError(err)
	req.Header.Set(requestid.Header, "own")
	resp, err := client.HTTPClient().Do(req)
	suite.Require().NoError(err)
	suite.Require().NoError(resp.Body.Close())
	suite.Equal("own", id, "the header of the request wins")
}

func (suite *httpclientTestSuite) Test_GivenARequest_WhenSent_ThenTheTokenAndTheIDAreSetOnACopy() {
	var auth, id string
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) {
		auth, id = r.Header.Get("Authorization"), r.Header.Get(requestid.Header)
	})
	client := suite.client(Settings{BaseURL: server.URL, Token: "s3cret"})

	req, err := client.NewRequest(requestid.With(suite.ctx, "req-1"), http.MethodGet, "/", nil)
	suite.Require().NoError(err)
	resp, err := client.Send(req)
	suite.Require().NoError(err)
	suite.Require().NoError(resp.Body.Close())

	suite.Equal("Bearer s3cret", auth)
	suite.Equal("req-1", id)
	suite.Empty(req.Header, "a RoundTripper must not change the request it gets")
}

func (suite *httpclientTestSuite) Test_GivenAClient_WhenNew_ThenItKeepsMoreIdleConnectionsThanNetHTTP() {
	client := suite.client(Settings{BaseURL: "https://example.com"})

	transport, ok := client.HTTPClient().Transport.(*sender).next.(*http.Transport)
	suite.Require().True(ok)
	suite.Equal(MaxIdleConnsPerHost, transport.MaxIdleConnsPerHost)
	suite.Greater(transport.MaxIdleConnsPerHost, http.DefaultMaxIdleConnsPerHost)
}

func (suite *httpclientTestSuite) Test_GivenA4xx_WhenDo_ThenItIsAStatusErrorThatIsNotUnavailable() {
	server := suite.serve(status(http.StatusUnprocessableEntity, "{\"error\":\"total\n must be positive\"}\n"))
	client := suite.client(Settings{BaseURL: server.URL})

	err := client.Do(suite.ctx, http.MethodPost, "/invoices?api_key=s3cret", invoice{}, nil)

	var se *StatusError
	suite.Require().ErrorAs(err, &se)
	suite.Equal(http.StatusUnprocessableEntity, StatusCode(err))
	suite.Equal(http.MethodPost, se.Method)
	suite.Equal(server.URL+"/invoices", se.URL, "without the query")
	suite.Equal("{\"error\":\"total\n must be positive\"}\n", string(se.Body))
	suite.Equal(`POST `+server.URL+`/invoices: 422 Unprocessable Entity: "{\"error\":\"total\n must be positive\"}"`, err.Error())
	suite.NotErrorIs(err, ErrUnavailable)
	suite.NotContains(err.Error(), "s3cret")
}

func (suite *httpclientTestSuite) Test_GivenAStatusErrorWithALongBody_WhenPrinted_ThenItIsCutButKeptWhole() {
	long := strings.Repeat("é", 300) // 2 bytes each: the cut falls in one
	server := suite.serve(status(http.StatusBadRequest, long+strings.Repeat("x", MaxErrorBodySize)))
	client := suite.client(Settings{BaseURL: server.URL})

	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	var se *StatusError
	suite.Require().ErrorAs(err, &se)
	suite.Len(se.Body, MaxErrorBodySize)
	suite.Equal(`GET `+server.URL+`: 400 Bad Request: "`+strings.Repeat("é", 100)+`..."`, err.Error())
}

func (suite *httpclientTestSuite) Test_GivenA5xxOrA429_WhenDo_ThenItIsUnavailable() {
	for _, code := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		server := suite.serve(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(code)
		})
		client := suite.client(Settings{BaseURL: server.URL})

		err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

		suite.ErrorIs(err, ErrUnavailable, "%d", code)
		suite.NotErrorIs(err, ErrTimeout, "%d", code)
		suite.Equal(code, StatusCode(err))
		var se *StatusError
		suite.Require().ErrorAs(err, &se)
		suite.Equal("7", se.Header.Get("Retry-After"))
	}
}

func (suite *httpclientTestSuite) Test_GivenAServiceThatIsDown_WhenDo_ThenItIsUnavailableWithoutAStatus() {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := suite.client(Settings{BaseURL: server.URL})

	err := client.Do(suite.ctx, http.MethodGet, "/x?token=s3cret", nil, nil)

	suite.ErrorIs(err, ErrUnavailable)
	suite.NotErrorIs(err, ErrTimeout)
	suite.Zero(StatusCode(err))
	suite.ErrorContains(err, "GET "+server.URL+"/x: service unavailable: ")
	suite.NotContains(err.Error(), "s3cret", "nor the query in the error of net/http")
}

func (suite *httpclientTestSuite) Test_GivenATimeout_WhenTheServiceIsSlower_ThenItIsATimeoutAndUnavailable() {
	release := make(chan struct{})
	server := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	client := suite.client(Settings{BaseURL: server.URL, Timeout: 50 * time.Millisecond})

	start := time.Now()
	err := client.Do(suite.ctx, http.MethodGet, "/slow", nil, nil)

	suite.Less(time.Since(start), 5*time.Second)
	suite.ErrorIs(err, ErrTimeout)
	suite.ErrorIs(err, ErrUnavailable)
	suite.ErrorContains(err, "GET "+server.URL+"/slow: timeout: ")
}

func (suite *httpclientTestSuite) Test_GivenABodySlowerThanTheTimeout_WhenDo_ThenReadingItIsATimeout() {
	server := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	client := suite.client(Settings{BaseURL: server.URL, Timeout: 100 * time.Millisecond})

	var out invoice
	err := client.Do(suite.ctx, http.MethodGet, "/", nil, &out)

	suite.ErrorIs(err, ErrTimeout)
	suite.ErrorContains(err, "read the response")
}

func (suite *httpclientTestSuite) Test_GivenTheDeadlineOfTheContext_WhenTheServiceIsSlower_ThenItIsATimeout() {
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	client := suite.client(Settings{BaseURL: server.URL})

	ctx, cancel := context.WithTimeout(suite.ctx, 50*time.Millisecond)
	defer cancel()
	err := client.Do(ctx, http.MethodGet, "/", nil, nil)

	suite.ErrorIs(err, ErrTimeout)
	suite.ErrorIs(err, context.DeadlineExceeded)
}

func (suite *httpclientTestSuite) Test_GivenTheCallerCancels_WhenDo_ThenItIsTheCancelNotUnavailable() {
	started := make(chan struct{})
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	client := suite.client(Settings{BaseURL: server.URL})

	ctx, cancel := context.WithCancel(suite.ctx)
	go func() {
		<-started
		cancel()
	}()
	err := client.Do(ctx, http.MethodGet, "/", nil, nil)

	suite.ErrorIs(err, context.Canceled)
	suite.NotErrorIs(err, ErrUnavailable)
}

func (suite *httpclientTestSuite) Test_GivenAPath_WhenURL_ThenItIsUnderTheBaseURLAndNeverElsewhere() {
	client := suite.client(Settings{BaseURL: "https://api.example.com/v1/"})

	for path, want := range map[string]string{
		"":              "https://api.example.com/v1",
		"/":             "https://api.example.com/v1",
		"?q=1":          "https://api.example.com/v1?q=1",
		"/?q=1":         "https://api.example.com/v1?q=1",
		"invoices":      "https://api.example.com/v1/invoices",
		"/invoices/1/":  "https://api.example.com/v1/invoices/1/",
		"/a%20b?x=%2F1": "https://api.example.com/v1/a%20b?x=%2F1",
	} {
		got, err := client.URL(path)
		suite.Require().NoError(err, path)
		suite.Equal(want, got, path)
	}

	for _, path := range []string{"https://evil.example.com/x", "//evil.example.com/x", "mailto:a@b", "%zz"} {
		_, err := client.URL(path)
		suite.Error(err, path)
		suite.ErrorContains(client.Do(suite.ctx, http.MethodGet, path, nil, nil), path)
	}
}

func (suite *httpclientTestSuite) Test_GivenInvalidSettings_WhenNew_ThenItFails() {
	certs := testcerts.New(suite.T())
	for msg, s := range map[string]Settings{
		"base URL: required":                 {},
		"use http:// or https://":            {BaseURL: "ftp://example.com"},
		"no host":                            {BaseURL: "https://"},
		"send the credentials as the token":  {BaseURL: "https://user:pass@example.com"},
		"must have no query or fragment":     {BaseURL: "https://example.com?key=1"},
		"timeout -1s: must not be negative":  {BaseURL: "https://example.com", Timeout: -time.Second},
		"max response size -1":               {BaseURL: "https://example.com", MaxResponseSize: -1},
		"auth header X-API-Key: set without": {BaseURL: "https://example.com", AuthHeader: "X-API-Key"},
		`auth header "X API": not a valid`:   {BaseURL: "https://example.com", Token: "t", AuthHeader: "X API"},
		"set both, or neither":               {BaseURL: "https://example.com", TLSCertFile: certs.ClientCert},
		"for an http:// base URL":            {BaseURL: "http://example.com", TLSCAFile: certs.CAFile},
		"read CA: open /nope":                {BaseURL: "https://example.com", TLSCAFile: "/nope"},
		"read CA: no certificate found":      {BaseURL: "https://example.com", TLSCAFile: certs.ClientKey},
		"load certificate":                   {BaseURL: "https://example.com", TLSCertFile: certs.ClientCert, TLSKeyFile: certs.ServerCert},
	} {
		_, err := New(s)
		suite.ErrorContains(err, msg)
	}
}

// serveTLS starts a TLS server with the certificate of certs, requiring a
// client certificate with clientCA.
func (suite *httpclientTestSuite) serveTLS(certs testcerts.Certs, clientCA bool) *httptest.Server {
	server := httptest.NewUnstartedServer(status(http.StatusOK, `"ok"`))
	server.TLS = certs.ServerTLS(suite.T(), clientCA)
	server.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshakes
	server.StartTLS()
	suite.T().Cleanup(server.Close)
	return server
}

func (suite *httpclientTestSuite) Test_GivenTheCAOfTheService_WhenDo_ThenTheTLSWorks() {
	certs := testcerts.New(suite.T())
	server := suite.serveTLS(certs, false)

	var out string
	suite.Require().NoError(suite.client(Settings{BaseURL: server.URL, TLSCAFile: certs.CAFile}).Do(suite.ctx, http.MethodGet, "/", nil, &out))
	suite.Equal("ok", out)

	err := suite.client(Settings{BaseURL: server.URL}).Do(suite.ctx, http.MethodGet, "/", nil, &out)
	suite.ErrorIs(err, ErrUnavailable, "the system's CAs do not trust it")
	suite.ErrorContains(err, "certificate")
}

func (suite *httpclientTestSuite) Test_GivenMutualTLS_WhenTheClientHasACertificate_ThenTheServiceAnswers() {
	certs := testcerts.New(suite.T())
	server := suite.serveTLS(certs, true)

	var out string
	client := suite.client(Settings{BaseURL: server.URL, TLSCAFile: certs.CAFile, TLSCertFile: certs.ClientCert, TLSKeyFile: certs.ClientKey})
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, &out))
	suite.Equal("ok", out)

	err := suite.client(Settings{BaseURL: server.URL, TLSCAFile: certs.CAFile}).Do(suite.ctx, http.MethodGet, "/", nil, &out)
	suite.ErrorIs(err, ErrUnavailable, "without the certificate")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (suite *httpclientTestSuite) Test_GivenTransports_WhenARequestIsSent_ThenTheyRunInOrderAfterTheTokenIsSet() {
	var order []string
	wrap := func(name string) Option {
		return WithTransport(func(next http.RoundTripper) http.RoundTripper {
			return roundTripFunc(func(r *http.Request) (*http.Response, error) {
				order = append(order, name+" "+r.Header.Get("Authorization")+" "+r.Header.Get(requestid.Header))
				r = r.Clone(r.Context())
				r.Header.Set("X-Signed", name)
				return next.RoundTrip(r)
			})
		})
	}
	var signed string
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) { signed = r.Header.Get("X-Signed") })
	client := suite.client(Settings{BaseURL: server.URL, Token: "t"}, wrap("outer"), wrap("inner"))

	suite.Require().NoError(client.Do(requestid.With(suite.ctx, "id-1"), http.MethodGet, "/", nil, nil))

	suite.Equal([]string{"outer Bearer t id-1", "inner Bearer t id-1"}, order)
	suite.Equal("inner", signed)
}

func (suite *httpclientTestSuite) Test_GivenAnIdleConnection_WhenCloseIdleConnections_ThenTheServiceSeesItClose() {
	server := httptest.NewUnstartedServer(status(http.StatusOK, `"ok"`))
	closed := make(chan struct{}, 1)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	server.Start()
	suite.T().Cleanup(server.Close)
	client := suite.client(Settings{BaseURL: server.URL}, WithTransport(func(next http.RoundTripper) http.RoundTripper {
		return roundTripFunc(next.RoundTrip) // a wrapper that does not pass CloseIdleConnections on
	}))

	var out string
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, &out))
	select {
	case <-closed:
		suite.Fail("closed before CloseIdleConnections")
	case <-time.After(50 * time.Millisecond):
	}

	client.CloseIdleConnections()

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		suite.Fail("the connection is still open")
	}
}

func (suite *httpclientTestSuite) Test_GivenAnError_WhenStatusCode_ThenItIsTheStatusOfItsStatusError() {
	suite.Zero(StatusCode(nil))
	suite.Zero(StatusCode(errors.New("x")))
	suite.Equal(http.StatusConflict, StatusCode(errors.Join(errors.New("x"), &StatusError{StatusCode: http.StatusConflict})))
}
