package httpmw

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

type loggerTestSuite struct {
	suite.Suite
	log  *slog.Logger
	logs *logtest.Recorder
}

func TestLoggerTestSuite(t *testing.T) {
	suite.Run(t, new(loggerTestSuite))
}

func (suite *loggerTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
}

func (suite *loggerTestSuite) handler(h http.HandlerFunc) http.Handler {
	return logger{log: suite.log}.handler(h)
}

// request is the one record of the request.
func (suite *loggerTestSuite) request() logtest.Record {
	records := suite.logs.Records()
	suite.Require().Len(records, 1)
	return records[0]
}

func (suite *loggerTestSuite) serve(h http.HandlerFunc) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users?token=secret", nil)
	req.RemoteAddr = "203.0.113.7:0"
	rec := httptest.NewRecorder()
	suite.handler(h).ServeHTTP(rec, req)
	return rec
}

func (suite *loggerTestSuite) TestLogsOneRecordPerRequest() {
	suite.serve(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	})

	record := suite.request()
	suite.Equal(slog.LevelInfo, record.Level)
	suite.Equal("http request", record.Message)
	duration := record.Attrs["duration_ms"]
	suite.Require().IsType(float64(0), duration)
	suite.GreaterOrEqual(duration.(float64), 2.0, "the duration is in milliseconds")
	suite.Less(duration.(float64), 2000.0)
	delete(record.Attrs, "duration_ms")
	suite.Equal(map[string]any{
		"method": "POST",
		"path":   "/api/v1/users",
		"status": int64(http.StatusCreated),
		"ip":     "203.0.113.7",
	}, record.Attrs, "the query string is not logged")
}

func (suite *loggerTestSuite) Test_GivenOnlyTheFailedRequests_WhenServed_ThenTheFineAndFastOnesAreLeftOut() {
	which := logx.Requests{Mode: logx.FailedRequests, Slow: 20 * time.Millisecond}
	cases := map[string]struct {
		h      http.HandlerFunc
		logged bool
	}{
		"200":      {func(http.ResponseWriter, *http.Request) {}, false},
		"404":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, false},
		"429":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }, false},
		"499":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(499) }, false},
		"500":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, true},
		"503":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, true},
		"slow 200": {func(http.ResponseWriter, *http.Request) { time.Sleep(25 * time.Millisecond) }, true},
	}
	for name, tc := range cases {
		suite.logs.Reset()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		logger{log: suite.log, which: which}.handler(tc.h).ServeHTTP(httptest.NewRecorder(), req)

		suite.Len(suite.logs.Records(), map[bool]int{true: 1, false: 0}[tc.logged], name)
	}
}

func (suite *loggerTestSuite) Test_GivenNoRequests_WhenAFailedOneIsServed_ThenNothingIsLogged() {
	h := Logger(suite.log, logx.Requests{Mode: logx.NoRequests})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	suite.Empty(suite.logs.Records())
}

func (suite *loggerTestSuite) TestMilliseconds() {
	suite.Equal(1.5, milliseconds(1500*time.Microsecond))
	suite.Equal(0.001, milliseconds(time.Microsecond+999), "to the microsecond")
	suite.Equal(2000.0, milliseconds(2*time.Second))
}

func (suite *loggerTestSuite) TestStatus() {
	cases := map[string]struct {
		h    http.HandlerFunc
		want int64
	}{
		"nothing written": {func(http.ResponseWriter, *http.Request) {}, 200},
		"body only":       {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }, 200},
		"status then body": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "no")
		}, 404},
		"second status is ignored": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			w.WriteHeader(http.StatusInternalServerError)
		}, 400},
		"body then status": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "ok")
			w.WriteHeader(http.StatusInternalServerError)
		}, 200},
		"flush first": {func(w http.ResponseWriter, _ *http.Request) {
			w.(http.Flusher).Flush()
			w.WriteHeader(http.StatusInternalServerError)
		}, 200},
	}

	for name, tc := range cases {
		suite.logs.Reset()
		rec := suite.serve(tc.h)

		status := suite.request().Attrs["status"]
		suite.Equal(tc.want, status, name)
		suite.Equal(int64(rec.Code), status, "%s: the log has the status sent", name)
	}
}

func (suite *loggerTestSuite) TestKeepsFlush() {
	rec := suite.serve(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		suite.Require().True(ok, "routers such as gin assert http.Flusher directly")
		flusher.Flush()
	})

	suite.True(rec.Flushed)
}

// Through a real server: Hijack (WebSocket) and the deadlines of
// http.ResponseController must reach the ResponseWriter of net/http.
func (suite *loggerTestSuite) TestKeepsHijackAndResponseController() {
	results := make(chan error, 2)
	h := logger{log: suite.log}.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		results <- http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Second))

		conn, rw, err := w.(http.Hijacker).Hijack()
		results <- err
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\n")
		_ = rw.Flush()
	}))
	server := httptest.NewServer(h)
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	suite.Require().NoError(err)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "test")
	res, err := http.DefaultClient.Do(req)
	suite.Require().NoError(err)
	_ = res.Body.Close()

	suite.NoError(<-results, "SetWriteDeadline goes through Unwrap")
	suite.NoError(<-results, "Hijack")
	suite.Equal(http.StatusSwitchingProtocols, res.StatusCode)
	// the server logs from its own goroutine, once the handler returns
	suite.Eventually(func() bool { return len(suite.logs.Records()) == 1 }, time.Second, 10*time.Millisecond,
		"the request was logged")
	suite.Equal(int64(http.StatusSwitchingProtocols), suite.request().Attrs["status"])
}
