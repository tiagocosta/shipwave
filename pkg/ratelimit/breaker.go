package ratelimit

import (
	"context"
	"errors"
	"time"

	"github.com/tiagocosta/shipwave/pkg/breaker"
)

// ErrCircuitOpen is the error of Allow and Reset while the circuit of a
// Breaker is open: the limiter failed recently, so they fail at once instead
// of waiting for it.
var ErrCircuitOpen = errors.New("rate limit: circuit open: the limiter failed recently")

const (
	// DefaultBreakerFailures is how many failures in a row open the circuit.
	DefaultBreakerFailures = 3
	// DefaultBreakerCooldown is how long the circuit stays open before a
	// request tries the limiter again.
	DefaultBreakerCooldown = 10 * time.Second
)

// Breaker is a Limiter that stops calling another one, for a while, after it
// fails: with Redis unreachable, each call waits for its dial timeout and
// retries, seconds per request, and the app, which goes on without the
// limit (fail-open), would still wait that long on each one.
//
// After failures calls in a row fail, the circuit opens: Allow and Reset
// fail with ErrCircuitOpen at once, for cooldown. Then one call goes to the
// limiter, while the others still fail at once: if it works, the circuit
// closes; if not, it opens for another cooldown. A call canceled by its own
// context, or with an invalid limit, is not a failure of the limiter. Ping
// always goes to the limiter, so a health check tells how it is. It is safe
// for concurrent use.
type Breaker struct {
	next Limiter
	cb   *breaker.Breaker
	opts []breaker.Option
}

// BreakerOption configures a Breaker.
type BreakerOption func(*Breaker)

// WithBreakerClock makes the breaker read the time from now, such as a test
// clock.
func WithBreakerClock(now func() time.Time) BreakerOption {
	return func(b *Breaker) { b.opts = append(b.opts, breaker.WithClock(now)) }
}

// OnStateChange calls fn when the circuit opens (true) and when it closes
// (false), such as to log it: while it is open, the calls fail at once,
// which the app would otherwise log at each request.
func OnStateChange(fn func(open bool)) BreakerOption {
	return func(b *Breaker) { b.opts = append(b.opts, breaker.OnStateChange(fn)) }
}

// NewBreaker returns the Breaker of next, which opens after failures in a
// row and stays open for cooldown. A failures below 1 is
// DefaultBreakerFailures, and a cooldown of zero or less is
// DefaultBreakerCooldown.
func NewBreaker(next Limiter, failures int, cooldown time.Duration, opts ...BreakerOption) *Breaker {
	if failures < 1 {
		failures = DefaultBreakerFailures
	}
	if cooldown <= 0 {
		cooldown = DefaultBreakerCooldown
	}
	b := &Breaker{next: next}
	for _, opt := range opts {
		opt(b)
	}
	b.cb = breaker.New(failures, cooldown, b.opts...)
	return b
}

// Allow implements Limiter.
func (b *Breaker) Allow(ctx context.Context, key string, limit Limit) (Result, error) {
	if err := b.cb.Enter(); err != nil {
		return Result{}, ErrCircuitOpen
	}
	result, err := b.next.Allow(ctx, key, limit)
	b.cb.Leave(outcome(ctx, err))
	return result, err
}

// Reset implements Limiter.
func (b *Breaker) Reset(ctx context.Context, key string) error {
	if err := b.cb.Enter(); err != nil {
		return ErrCircuitOpen
	}
	err := b.next.Reset(ctx, key)
	b.cb.Leave(outcome(ctx, err))
	return err
}

// Ping implements Limiter: it pings the limiter, open or not.
func (b *Breaker) Ping(ctx context.Context) error {
	return b.next.Ping(ctx)
}

// Open tells whether the circuit is open, as for a test or a metric.
func (b *Breaker) Open() bool { return b.cb.Open() }

// outcome is how a call to the limiter ended: a call canceled by its own
// context, or with an invalid limit, did not reach the limiter.
func outcome(ctx context.Context, err error) breaker.Outcome {
	switch {
	case err == nil:
		return breaker.Success
	case ctx.Err() != nil || errors.Is(err, ErrInvalidLimit):
		return breaker.Ignored
	default:
		return breaker.Failure
	}
}
