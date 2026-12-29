package httpclient

import (
	"context"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/tiagocosta/shipwave/pkg/breaker"
)

const (
	// MaxRetries is the most retries Settings.RetryMax accepts.
	MaxRetries = 10
	// MaxRetryAfter is the longest Retry-After the Client waits for: a
	// longer one is returned to the caller, as the answer it is.
	MaxRetryAfter = 10 * time.Second
	// DefaultBreakerCooldown is how long the circuit stays open when
	// Settings.BreakerCooldown is 0.
	DefaultBreakerCooldown = 30 * time.Second
	// IdempotencyKeyHeader makes a POST or a PATCH safe to retry: the
	// service runs a request with a key it has seen only once.
	IdempotencyKeyHeader = "Idempotency-Key"

	retryBaseDelay = 100 * time.Millisecond
	retryMaxDelay  = 2 * time.Second
)

// ErrCircuitOpen is the error of a request not sent because the service
// failed recently (Settings.BreakerFailures): it fails at once, instead of
// waiting for the timeout. It is also an ErrUnavailable.
var ErrCircuitOpen error = circuitOpenError{}

type circuitOpenError struct{}

func (circuitOpenError) Error() string { return "circuit open: the service failed recently" }

func (circuitOpenError) Is(target error) bool { return target == ErrUnavailable }

// retrier sends a request again when the service did not answer or answered
// that it cannot serve now, if the request is safe to repeat.
type retrier struct {
	next  http.RoundTripper
	max   int
	delay func(attempt int) time.Duration
	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
}

func newRetrier(next http.RoundTripper, max int) *retrier {
	return &retrier{next: next, max: max, delay: backoff, sleep: sleep, now: time.Now}
}

// backoff is the wait before the retry after attempt (0 for the first
// one): it doubles from retryBaseDelay up to retryMaxDelay, and half of it
// is random, so the clients that failed together do not retry together.
func backoff(attempt int) time.Duration {
	d := min(retryBaseDelay<<min(attempt, 10), retryMaxDelay)
	return d/2 + rand.N(d/2+1)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *retrier) RoundTrip(req *http.Request) (*http.Response, error) {
	if !replayable(req) {
		return r.next.RoundTrip(req)
	}
	ctx := req.Context()
	attempt := req
	for i := 0; ; i++ {
		resp, err := r.next.RoundTrip(attempt)
		if i == r.max || !retryable(ctx, resp, err) {
			return resp, err
		}
		wait, ok := r.wait(ctx, i, resp)
		if !ok {
			return resp, err
		}
		if resp != nil {
			// read, up to a limit, so the connection is reused
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxErrorBodySize))
			_ = resp.Body.Close()
		}
		if err := r.sleep(ctx, wait); err != nil {
			return nil, err
		}

		attempt = req.Clone(ctx)
		if req.GetBody != nil {
			if attempt.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
	}
}

// wait returns how long to wait before the retry after attempt i: the
// Retry-After of the answer, or the backoff. It returns false when the wait
// is longer than MaxRetryAfter, or ends past the deadline of ctx.
func (r *retrier) wait(ctx context.Context, i int, resp *http.Response) (time.Duration, bool) {
	wait := r.delay(i)
	if resp != nil {
		if after, ok := retryAfter(resp.Header.Get("Retry-After"), r.now()); ok {
			if after > MaxRetryAfter {
				return 0, false
			}
			wait = after
		}
	}
	if deadline, ok := ctx.Deadline(); ok && r.now().Add(wait).After(deadline) {
		return 0, false
	}
	return wait, true
}

// replayable tells whether req may be sent again: its method is idempotent,
// or it has an Idempotency-Key, and its body can be read again.
func replayable(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete:
		return true
	}
	return req.Header.Get(IdempotencyKeyHeader) != ""
}

// retryable tells whether an attempt failed in a way that may not happen
// again: the service did not answer (but the request was not canceled, nor
// stopped by the circuit), or answered 429, 502, 503 or 504.
func retryable(ctx context.Context, resp *http.Response, err error) bool {
	if err != nil {
		return ctx.Err() == nil && err != ErrCircuitOpen
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date.
func retryAfter(value string, now time.Time) (time.Duration, bool) {
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		// capped before the multiplication, which a huge value would overflow
		// into no wait at all; it is over MaxRetryAfter anyway
		return time.Duration(min(max(0, seconds), 24*60*60)) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, at.Sub(now)), true
	}
	return 0, false
}

// breakerTransport stops sending requests to the service for a while after
// it fails a number of times in a row: a network failure, a timeout or a
// 5xx. A request canceled by its caller changes nothing.
type breakerTransport struct {
	next http.RoundTripper
	cb   *breaker.Breaker
}

func (b *breakerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := b.cb.Enter(); err != nil {
		return nil, ErrCircuitOpen
	}
	resp, err := b.next.RoundTrip(req)
	switch {
	case err != nil && req.Context().Err() == context.Canceled:
		b.cb.Leave(breaker.Ignored)
	case err != nil:
		b.cb.Leave(breaker.Failure)
	default:
		b.cb.Leave(breaker.Failed(resp.StatusCode >= 500))
	}
	return resp, err
}
