package ratelimit

import (
	"context"
	"errors"
	"sync"
	"time"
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
	next     Limiter
	failures int
	cooldown time.Duration
	now      func() time.Time
	onChange func(open bool)

	mu       sync.Mutex
	failed   int       // failures in a row
	openedAt time.Time // zero while closed
	probing  bool      // a call is trying the limiter after the cooldown
}

// BreakerOption configures a Breaker.
type BreakerOption func(*Breaker)

// WithBreakerClock makes the breaker read the time from now, such as a test
// clock.
func WithBreakerClock(now func() time.Time) BreakerOption {
	return func(b *Breaker) { b.now = now }
}

// OnStateChange calls fn when the circuit opens (true) and when it closes
// (false), such as to log it: while it is open, the calls fail at once,
// which the app would otherwise log at each request.
func OnStateChange(fn func(open bool)) BreakerOption {
	return func(b *Breaker) { b.onChange = fn }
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
	b := &Breaker{next: next, failures: failures, cooldown: cooldown, now: time.Now, onChange: func(bool) {}}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// Allow implements Limiter.
func (b *Breaker) Allow(ctx context.Context, key string, limit Limit) (Result, error) {
	if err := b.enter(); err != nil {
		return Result{}, err
	}
	result, err := b.next.Allow(ctx, key, limit)
	b.leave(ctx, err)
	return result, err
}

// Reset implements Limiter.
func (b *Breaker) Reset(ctx context.Context, key string) error {
	if err := b.enter(); err != nil {
		return err
	}
	err := b.next.Reset(ctx, key)
	b.leave(ctx, err)
	return err
}

// Ping implements Limiter: it pings the limiter, open or not.
func (b *Breaker) Ping(ctx context.Context) error {
	return b.next.Ping(ctx)
}

// Open tells whether the circuit is open, as for a test or a metric.
func (b *Breaker) Open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.openedAt.IsZero()
}

// enter tells whether a call may go to the limiter: always while the circuit
// is closed; once it is open, only one, after the cooldown.
func (b *Breaker) enter() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openedAt.IsZero() {
		return nil
	}
	if b.probing || b.now().Sub(b.openedAt) < b.cooldown {
		return ErrCircuitOpen
	}
	b.probing = true
	return nil
}

// leave counts the outcome of a call that went to the limiter.
func (b *Breaker) leave(ctx context.Context, err error) {
	failed := err != nil && ctx.Err() == nil && !errors.Is(err, ErrInvalidLimit)

	b.mu.Lock()
	probe := b.probing
	b.probing = false
	wasOpen := !b.openedAt.IsZero()
	switch {
	case failed:
		b.failed++
		if probe || b.failed >= b.failures {
			b.openedAt = b.now()
		}
	case err == nil:
		b.failed = 0
		b.openedAt = time.Time{}
	}
	// a call canceled by its own context, or with an invalid limit, did not
	// reach the limiter: it changes nothing, and a probe leaves the circuit
	// open for the next call to try again
	isOpen := !b.openedAt.IsZero()
	b.mu.Unlock()

	if isOpen != wasOpen {
		b.onChange(isOpen)
	}
}
