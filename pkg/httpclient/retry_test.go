package httpclient

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"
)

// withRetryDelay replaces the backoff, so the tests do not wait for it.
func withRetryDelay(delay func(attempt int) time.Duration) Option {
	return func(o *options) { o.retryDelay = delay }
}

func withBreakerClock(now func() time.Time) Option {
	return func(o *options) { o.breakerClock = now }
}

func noDelay(int) time.Duration { return 0 }

// attempts is a server that answers each attempt with the next of codes,
// then 200, recording the bodies it got.
type attempts struct {
	mu     sync.Mutex
	codes  []int
	header http.Header
	bodies []string
}

func (a *attempts) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.bodies = append(a.bodies, string(body))
	code := http.StatusOK
	if len(a.codes) > 0 {
		code, a.codes = a.codes[0], a.codes[1:]
	}
	a.mu.Unlock()
	maps.Copy(w.Header(), a.header)
	w.WriteHeader(code)
	_, _ = io.WriteString(w, `"ok"`)
}

func (a *attempts) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.bodies)
}

func (suite *httpclientTestSuite) attemptsServer(codes ...int) (*attempts, string) {
	a := &attempts{codes: codes}
	return a, suite.serve(a.handler).URL
}

func (suite *httpclientTestSuite) Test_GivenRetries_WhenTheServiceIsUnavailableForAWhile_ThenTheRequestWorks() {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		a, url := suite.attemptsServer(code, code)
		client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))

		var out string
		suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, &out), "%d", code)

		suite.Equal("ok", out)
		suite.Equal(3, a.count(), "%d", code)
	}
}

func (suite *httpclientTestSuite) Test_GivenRetries_WhenTheyRunOut_ThenTheLastAnswerIsTheError() {
	a, url := suite.attemptsServer(503, 503, 503, 503)
	client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))

	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	suite.Equal(http.StatusServiceUnavailable, StatusCode(err))
	suite.Equal(3, a.count(), "the request and its 2 retries")
}

func (suite *httpclientTestSuite) Test_GivenAnAnswerThatWouldFailAgain_WhenRetries_ThenItIsNotSentAgain() {
	for _, code := range []int{http.StatusInternalServerError, http.StatusNotFound, http.StatusBadRequest, http.StatusConflict} {
		a, url := suite.attemptsServer(code)
		client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))

		err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

		suite.Equal(code, StatusCode(err))
		suite.Equal(1, a.count(), "%d", code)
	}
}

func (suite *httpclientTestSuite) Test_GivenARequestThatIsNotIdempotent_WhenTheServiceIsUnavailable_ThenItIsSentOnce() {
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		a, url := suite.attemptsServer(503)
		client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))

		err := client.Do(suite.ctx, method, "/payments", map[string]int{"amount": 10}, nil)

		suite.Equal(http.StatusServiceUnavailable, StatusCode(err), method)
		suite.Equal(1, a.count(), "%s: a payment must not run twice", method)
	}
}

func (suite *httpclientTestSuite) Test_GivenAnIdempotencyKey_WhenThePostIsRetried_ThenTheSameBodyGoesEachTime() {
	a, url := suite.attemptsServer(503, 502)
	client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))
	req, err := client.NewRequest(suite.ctx, http.MethodPost, "/payments", strings.NewReader(`{"amount":10}`))
	suite.Require().NoError(err)
	req.Header.Set(IdempotencyKeyHeader, "pay-1")

	resp, err := client.Send(req)

	suite.Require().NoError(err)
	suite.Require().NoError(resp.Body.Close())
	suite.Equal([]string{`{"amount":10}`, `{"amount":10}`, `{"amount":10}`}, a.bodies)
}

func (suite *httpclientTestSuite) Test_GivenABodyThatCannotBeReadAgain_WhenTheServiceIsUnavailable_ThenItIsSentOnce() {
	a, url := suite.attemptsServer(503)
	client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))
	req, err := client.NewRequest(suite.ctx, http.MethodPut, "/files/1", io.NopCloser(strings.NewReader("data")))
	suite.Require().NoError(err)

	_, err = client.Send(req)

	suite.Equal(http.StatusServiceUnavailable, StatusCode(err))
	suite.Equal(1, a.count())
}

func (suite *httpclientTestSuite) Test_GivenRetries_WhenTheServiceClosesTheConnection_ThenItIsSentAgain() {
	var mu sync.Mutex
	calls := 0
	server := suite.serve(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			conn, _, err := w.(http.Hijacker).Hijack()
			suite.Require().NoError(err)
			_ = conn.Close() // no answer at all
			return
		}
		_, _ = io.WriteString(w, `"ok"`)
	})
	client := suite.client(Settings{BaseURL: server.URL, RetryMax: 1}, withRetryDelay(noDelay))

	var out string
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, &out))
	suite.Equal(2, calls)
}

func (suite *httpclientTestSuite) Test_GivenARetryAfter_WhenRetried_ThenItWaitsForIt() {
	a, url := suite.attemptsServer(503)
	a.header = http.Header{"Retry-After": {"1"}}
	client := suite.client(Settings{BaseURL: url, RetryMax: 1, Timeout: 5 * time.Second}, withRetryDelay(noDelay))

	start := time.Now()
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, nil))

	suite.GreaterOrEqual(time.Since(start), time.Second)
	suite.Equal(2, a.count())
}

func (suite *httpclientTestSuite) Test_GivenARetryAfterLongerThanTheMax_WhenTheServiceAnswersIt_ThenItIsTheError() {
	a, url := suite.attemptsServer(429)
	a.header = http.Header{"Retry-After": {"11"}}
	client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(noDelay))

	start := time.Now()
	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	suite.Less(time.Since(start), time.Second)
	suite.Equal(http.StatusTooManyRequests, StatusCode(err))
	var se *StatusError
	suite.Require().ErrorAs(err, &se)
	suite.Equal("11", se.Header.Get("Retry-After"), "the caller can read the wait")
	suite.Equal(1, a.count())
}

func (suite *httpclientTestSuite) Test_GivenAWaitPastTheTimeout_WhenRetried_ThenItIsNotSentAgain() {
	a, url := suite.attemptsServer(503)
	client := suite.client(Settings{BaseURL: url, RetryMax: 2, Timeout: 300 * time.Millisecond},
		withRetryDelay(func(int) time.Duration { return time.Second }))

	start := time.Now()
	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	suite.Less(time.Since(start), 300*time.Millisecond, "it does not wait for a retry that cannot happen")
	suite.Equal(http.StatusServiceUnavailable, StatusCode(err))
	suite.Equal(1, a.count())
}

func (suite *httpclientTestSuite) Test_GivenTheCallerCancels_WhenWaitingToRetry_ThenItStops() {
	a, url := suite.attemptsServer(503, 503)
	client := suite.client(Settings{BaseURL: url, RetryMax: 2}, withRetryDelay(func(int) time.Duration { return time.Minute }))
	ctx, cancel := context.WithCancel(suite.ctx)
	time.AfterFunc(100*time.Millisecond, cancel)

	start := time.Now()
	err := client.Do(ctx, http.MethodGet, "/", nil, nil)

	suite.Less(time.Since(start), 5*time.Second)
	suite.ErrorIs(err, context.Canceled)
	suite.Equal(1, a.count())
}

func (suite *httpclientTestSuite) Test_GivenAnAttempt_WhenBackoff_ThenItDoublesUpToTheMaxWithJitter() {
	for attempt := range 15 {
		want := min(retryBaseDelay<<attempt, retryMaxDelay)
		for range 50 {
			d := backoff(attempt)
			suite.GreaterOrEqual(d, want/2, "attempt %d", attempt)
			suite.LessOrEqual(d, want, "attempt %d", attempt)
		}
	}
	suite.Equal(retryMaxDelay, min(retryBaseDelay<<5, retryMaxDelay))
}

func (suite *httpclientTestSuite) Test_GivenARetryAfterHeader_WhenRead_ThenItIsTheWait() {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"0":                             0,
		"7":                             7 * time.Second,
		"-3":                            0,
		"9223372036854775807":           24 * time.Hour, // capped, not overflowed into no wait
		"Mon, 28 Dec 2026 12:00:05 GMT": 5 * time.Second,
		"Mon, 28 Dec 2026 11:00:00 GMT": 0,
	} {
		got, ok := retryAfter(value, now)
		suite.True(ok, value)
		suite.Equal(want, got, value)
	}
	for _, value := range []string{"", "soon", "1.5"} {
		_, ok := retryAfter(value, now)
		suite.False(ok, value)
	}
}

func (suite *httpclientTestSuite) Test_GivenFailuresInARow_WhenTheBreakerOpens_ThenTheRequestsFailAtOnceUntilTheCooldown() {
	a, url := suite.attemptsServer(500, 502)
	now := time.Now()
	var changes []bool
	client := suite.client(Settings{BaseURL: url, BreakerFailures: 2, BreakerCooldown: time.Minute},
		withBreakerClock(func() time.Time { return now }),
		OnBreakerChange(func(open bool) { changes = append(changes, open) }))

	suite.Equal(500, StatusCode(client.Do(suite.ctx, http.MethodGet, "/", nil, nil)))
	suite.Equal(502, StatusCode(client.Do(suite.ctx, http.MethodGet, "/", nil, nil)))
	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	suite.ErrorIs(err, ErrCircuitOpen)
	suite.ErrorIs(err, ErrUnavailable)
	suite.Zero(StatusCode(err))
	suite.Equal(2, a.count(), "the service is not called")
	suite.Equal([]bool{true}, changes)

	now = now.Add(time.Minute)
	suite.Require().NoError(client.Do(suite.ctx, http.MethodGet, "/", nil, nil), "the probe")
	suite.Equal([]bool{true, false}, changes)
	suite.Equal(3, a.count())
}

func (suite *httpclientTestSuite) Test_GivenAnswersOfAServiceThatWorks_WhenTheBreakerCounts_ThenTheyAreNoFailures() {
	a, url := suite.attemptsServer(429, 404, 400, 429, 404)
	client := suite.client(Settings{BaseURL: url, BreakerFailures: 1})

	for range 5 {
		suite.NotErrorIs(client.Do(suite.ctx, http.MethodGet, "/", nil, nil), ErrCircuitOpen)
	}
	suite.Equal(5, a.count())
}

func (suite *httpclientTestSuite) Test_GivenTimeoutsAndCancels_WhenTheBreakerCounts_ThenOnlyTheTimeoutsAreFailures() {
	server := suite.serve(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	client := suite.client(Settings{BaseURL: server.URL, BreakerFailures: 2})

	for range 3 {
		ctx, cancel := context.WithCancel(suite.ctx)
		time.AfterFunc(20*time.Millisecond, cancel)
		suite.ErrorIs(client.Do(ctx, http.MethodGet, "/", nil, nil), context.Canceled)
	}
	for range 2 {
		ctx, cancel := context.WithTimeout(suite.ctx, 20*time.Millisecond)
		suite.ErrorIs(client.Do(ctx, http.MethodGet, "/", nil, nil), ErrTimeout)
		cancel()
	}

	suite.ErrorIs(client.Do(suite.ctx, http.MethodGet, "/", nil, nil), ErrCircuitOpen, "the 2 timeouts opened it")
}

func (suite *httpclientTestSuite) Test_GivenRetriesAndABreaker_WhenTheCircuitOpens_ThenTheRetriesStop() {
	a, url := suite.attemptsServer(503, 503, 503, 503, 503)
	waits := 0
	client := suite.client(Settings{BaseURL: url, RetryMax: 4, BreakerFailures: 2},
		withRetryDelay(func(int) time.Duration { waits++; return 0 }))

	err := client.Do(suite.ctx, http.MethodGet, "/", nil, nil)

	suite.ErrorIs(err, ErrCircuitOpen)
	suite.Equal(2, a.count(), "each attempt counts")
	suite.Equal(2, waits, "the open circuit is not retried")
}

func (suite *httpclientTestSuite) Test_GivenInvalidRetryOrBreakerSettings_WhenNew_ThenItFails() {
	for msg, s := range map[string]Settings{
		"retry max -1: must be 0 to 10":     {RetryMax: -1},
		"retry max 11: must be 0 to 10":     {RetryMax: 11},
		"breaker failures -1: must not be":  {BreakerFailures: -1},
		"breaker cooldown -1s: must not be": {BreakerCooldown: -time.Second},
	} {
		s.BaseURL = "https://example.com"
		_, err := New(s)
		suite.ErrorContains(err, msg)
	}
}

func (suite *httpclientTestSuite) Test_GivenTheErrorOfAnOpenCircuit_WhenPrinted_ThenItSaysSo() {
	suite.EqualError(ErrCircuitOpen, "circuit open: the service failed recently")
	suite.True(errors.Is(ErrCircuitOpen, ErrUnavailable))
	suite.False(errors.Is(ErrCircuitOpen, ErrTimeout))
}

// The defaults of the zero Settings add no retry and no breaker.
func (suite *httpclientTestSuite) Test_GivenNoRetryNorBreaker_WhenTheServiceFails_ThenEachRequestGoesOnce() {
	a, url := suite.attemptsServer(503, 503, 503, 503)
	client := suite.client(Settings{BaseURL: url})

	for range 4 {
		suite.Equal(503, StatusCode(client.Do(suite.ctx, http.MethodGet, "/", nil, nil)))
	}
	suite.Equal(4, a.count())
}

// Each attempt gets the whole body again, from GetBody: the transport below
// the retrier reads it to the end.
func (suite *httpclientTestSuite) Test_GivenABodyReadByAnAttempt_WhenRetried_ThenTheNextAttemptGetsItWhole() {
	var bodies []string
	r := newRetrier(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		suite.Require().NoError(err)
		bodies = append(bodies, string(body))
		code := http.StatusServiceUnavailable
		if len(bodies) == 3 {
			code = http.StatusOK
		}
		return &http.Response{StatusCode: code, Body: http.NoBody, Header: http.Header{}}, nil
	}), 2)
	r.delay = noDelay
	req, err := http.NewRequestWithContext(suite.ctx, http.MethodPut, "http://example.com/x", strings.NewReader("data"))
	suite.Require().NoError(err)

	resp, err := r.RoundTrip(req)

	suite.Require().NoError(err)
	suite.Equal(http.StatusOK, resp.StatusCode)
	suite.Equal([]string{"data", "data", "data"}, bodies)
}
