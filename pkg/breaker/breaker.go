// Package breaker is a circuit breaker: after a dependency fails a number of
// times in a row, the calls to it stop for a while and fail at once, instead
// of each one waiting for its timeout. The dependency is not called at all
// while the circuit is open, which also gives it room to recover.
//
//	b := breaker.New(5, 30*time.Second)
//	if err := b.Enter(); err != nil {
//		return err // breaker.ErrOpen: fail at once
//	}
//	err := call()
//	b.Leave(breaker.Failed(err != nil))
package breaker

import (
	"errors"
	"sync"
	"time"
)

// ErrOpen is the error of Enter while the circuit is open.
var ErrOpen = errors.New("circuit open")

// Outcome is how a call that went through ended, for Leave.
type Outcome int

const (
	// Success closes the circuit and clears the count of failures.
	Success Outcome = iota
	// Failure counts one more failure in a row; it opens the circuit at the
	// limit, and reopens it after a probe.
	Failure
	// Ignored changes nothing: a call that did not reach the dependency,
	// such as one canceled by its caller. A probe ignored leaves the circuit
	// open, for the next call to try again.
	Ignored
)

// Failed returns Failure when failed, and Success otherwise.
func Failed(failed bool) Outcome {
	if failed {
		return Failure
	}
	return Success
}

// Breaker counts the failures in a row of a dependency. After failures of
// them the circuit opens: Enter fails with ErrOpen, for cooldown. Then one
// call goes through, while the others still fail at once: if it works, the
// circuit closes; if not, it opens for another cooldown. It is safe for
// concurrent use.
type Breaker struct {
	failures int
	cooldown time.Duration
	now      func() time.Time
	onChange func(open bool)

	mu       sync.Mutex
	failed   int       // failures in a row
	openedAt time.Time // zero while closed
	probing  bool      // a call is trying the dependency after the cooldown
}

// Option configures a Breaker.
type Option func(*Breaker)

// WithClock makes the breaker read the time from now, such as a test clock.
func WithClock(now func() time.Time) Option {
	return func(b *Breaker) { b.now = now }
}

// OnStateChange calls fn when the circuit opens (true) and when it closes
// (false), such as to log it: while it is open, the calls fail at once,
// which the app would otherwise log at each one. fn runs outside the lock of
// the breaker.
func OnStateChange(fn func(open bool)) Option {
	return func(b *Breaker) { b.onChange = fn }
}

// New returns a Breaker that opens after failures in a row and stays open
// for cooldown. Both must be positive.
func New(failures int, cooldown time.Duration, opts ...Option) *Breaker {
	if failures < 1 || cooldown <= 0 {
		panic("breaker: failures and cooldown must be positive")
	}
	b := &Breaker{failures: failures, cooldown: cooldown, now: time.Now, onChange: func(bool) {}}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// Open tells whether the circuit is open, as for a test or a metric.
func (b *Breaker) Open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.openedAt.IsZero()
}

// Enter tells whether a call may go through: always while the circuit is
// closed; once it is open, only one, after the cooldown. A call that goes
// through must end with Leave.
func (b *Breaker) Enter() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openedAt.IsZero() {
		return nil
	}
	if b.probing || b.now().Sub(b.openedAt) < b.cooldown {
		return ErrOpen
	}
	b.probing = true
	return nil
}

// Leave counts the outcome of a call that went through.
func (b *Breaker) Leave(outcome Outcome) {
	b.mu.Lock()
	probe := b.probing
	b.probing = false
	wasOpen := !b.openedAt.IsZero()
	switch outcome {
	case Failure:
		b.failed++
		if probe || b.failed >= b.failures {
			b.openedAt = b.now()
		}
	case Success:
		b.failed = 0
		b.openedAt = time.Time{}
	}
	isOpen := !b.openedAt.IsZero()
	b.mu.Unlock()

	if isOpen != wasOpen {
		b.onChange(isOpen)
	}
}
