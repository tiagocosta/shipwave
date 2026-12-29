package ratelimit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
)

// fakeLimiter answers with err, or allows, and counts its calls.
type fakeLimiter struct {
	mu    sync.Mutex
	err   error
	calls int
	pings int
	// hold, when set, holds each call until it is closed.
	hold chan struct{}
}

func (f *fakeLimiter) call(ctx context.Context) error {
	f.mu.Lock()
	f.calls++
	err, hold := f.err, f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (f *fakeLimiter) Allow(ctx context.Context, _ string, limit Limit) (Result, error) {
	if limit.Requests <= 0 {
		return Result{}, ErrInvalidLimit
	}
	if err := f.call(ctx); err != nil {
		return Result{}, err
	}
	return Result{Allowed: true, Remaining: 4}, nil
}

func (f *fakeLimiter) Reset(ctx context.Context, _ string) error { return f.call(ctx) }

func (f *fakeLimiter) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pings++
	return f.err
}

func (f *fakeLimiter) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeLimiter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type breakerTestSuite struct {
	suite.Suite
	ctx     context.Context
	next    *fakeLimiter
	now     time.Time
	changes []bool
	breaker *Breaker
}

func TestBreakerTestSuite(t *testing.T) {
	suite.Run(t, new(breakerTestSuite))
}

var errDown = errors.New("dial tcp: connection refused")

func (suite *breakerTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.next = &fakeLimiter{}
	suite.now = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	suite.changes = nil
	suite.breaker = NewBreaker(suite.next, 3, 10*time.Second,
		WithBreakerClock(func() time.Time { return suite.now }),
		OnStateChange(func(open bool) { suite.changes = append(suite.changes, open) }))
}

func (suite *breakerTestSuite) allow() error {
	_, err := suite.breaker.Allow(suite.ctx, "login:203.0.113.7", fiveAMinute)
	return err
}

// open makes the circuit open: the limiter fails 3 times in a row.
func (suite *breakerTestSuite) open() {
	suite.next.set(errDown)
	for range 3 {
		suite.Require().ErrorIs(suite.allow(), errDown)
	}
	suite.Require().True(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenTheLimiterWorks_WhenAllow_ThenItAnswers() {
	result, err := suite.breaker.Allow(suite.ctx, "login:203.0.113.7", fiveAMinute)

	suite.Require().NoError(err)
	suite.Equal(Result{Allowed: true, Remaining: 4}, result)
	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenFewerFailuresInARowThanTheLimit_WhenAllow_ThenTheCircuitStaysClosed() {
	suite.next.set(errDown)
	suite.ErrorIs(suite.allow(), errDown)
	suite.ErrorIs(suite.allow(), errDown)
	suite.next.set(nil)
	suite.NoError(suite.allow())
	suite.next.set(errDown)
	suite.ErrorIs(suite.allow(), errDown)
	suite.ErrorIs(suite.allow(), errDown)

	suite.False(suite.breaker.Open(), "a success starts the count again")
	suite.Equal(5, suite.next.count())
}

func (suite *breakerTestSuite) Test_GivenFailuresInARow_WhenAllow_ThenTheCircuitOpensAndTheCallsFailAtOnce() {
	suite.open()

	for range 5 {
		suite.ErrorIs(suite.allow(), ErrCircuitOpen)
		suite.ErrorIs(suite.breaker.Reset(suite.ctx, "login:203.0.113.7"), ErrCircuitOpen)
	}

	suite.Equal(3, suite.next.count(), "no call reaches the limiter")
	suite.Equal([]bool{true}, suite.changes)
}

func (suite *breakerTestSuite) Test_GivenAnOpenCircuit_WhenTheCooldownEndsAndTheLimiterWorks_ThenItCloses() {
	suite.open()
	suite.now = suite.now.Add(10*time.Second - time.Millisecond)
	suite.ErrorIs(suite.allow(), ErrCircuitOpen, "still in the cooldown")
	suite.next.set(nil)
	suite.now = suite.now.Add(time.Millisecond)

	suite.NoError(suite.allow())

	suite.False(suite.breaker.Open())
	suite.Equal([]bool{true, false}, suite.changes)
	suite.NoError(suite.allow())
	suite.Equal(5, suite.next.count())
}

func (suite *breakerTestSuite) Test_GivenAnOpenCircuit_WhenTheProbeFails_ThenItOpensForAnotherCooldown() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)

	suite.ErrorIs(suite.allow(), errDown, "one failure of the probe opens it again")

	suite.True(suite.breaker.Open())
	suite.now = suite.now.Add(9 * time.Second)
	suite.ErrorIs(suite.allow(), ErrCircuitOpen, "a new cooldown from the probe")
	suite.Equal(4, suite.next.count())
	suite.Equal([]bool{true}, suite.changes, "it stayed open")
}

func (suite *breakerTestSuite) Test_GivenAProbeInProgress_WhenOthersCall_ThenTheyFailAtOnce() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)
	suite.next.set(nil)
	hold := make(chan struct{})
	suite.next.mu.Lock()
	suite.next.hold = hold
	suite.next.mu.Unlock()
	probed := make(chan error, 1)
	go func() { probed <- suite.allow() }()
	suite.Eventually(func() bool { return suite.next.count() == 4 }, time.Second, time.Millisecond)

	suite.ErrorIs(suite.allow(), ErrCircuitOpen)

	close(hold)
	suite.NoError(<-probed)
	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenACanceledProbe_WhenItEnds_ThenTheNextCallProbesAgain() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := suite.breaker.Allow(ctx, "login:203.0.113.7", fiveAMinute)

	suite.ErrorIs(err, context.Canceled)
	suite.True(suite.breaker.Open())
	suite.next.set(nil)
	suite.NoError(suite.allow(), "the cooldown is over: the next call is the probe")
	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenCallsCanceledByTheirContext_WhenAllow_ThenTheyAreNoFailures() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for range 5 {
		_, err := suite.breaker.Allow(ctx, "login:203.0.113.7", fiveAMinute)
		suite.ErrorIs(err, context.Canceled)
	}

	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenAnInvalidLimit_WhenAllow_ThenItIsNoFailure() {
	for range 5 {
		_, err := suite.breaker.Allow(suite.ctx, "login:203.0.113.7", Limit{})
		suite.ErrorIs(err, ErrInvalidLimit)
	}

	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenFailuresAroundAnInvalidLimit_WhenAllow_ThenTheyStillCountInARow() {
	suite.next.set(errDown)
	suite.ErrorIs(suite.allow(), errDown)
	suite.ErrorIs(suite.allow(), errDown)
	_, err := suite.breaker.Allow(suite.ctx, "login:203.0.113.7", Limit{})
	suite.ErrorIs(err, ErrInvalidLimit)

	suite.ErrorIs(suite.allow(), errDown)

	suite.True(suite.breaker.Open(), "an invalid limit tells nothing about the limiter")
}

func (suite *breakerTestSuite) Test_GivenAnOpenCircuit_WhenPing_ThenItGoesToTheLimiter() {
	suite.open()

	suite.ErrorIs(suite.breaker.Ping(suite.ctx), errDown)
	suite.next.set(nil)
	suite.NoError(suite.breaker.Ping(suite.ctx))

	suite.Equal(2, suite.next.pings)
	suite.True(suite.breaker.Open(), "a ping does not close it: the next call after the cooldown does")
}

func (suite *breakerTestSuite) Test_GivenResetFails_WhenCalledInARow_ThenTheyOpenTheCircuitToo() {
	suite.next.set(errDown)

	for range 3 {
		suite.ErrorIs(suite.breaker.Reset(suite.ctx, "login:203.0.113.7"), errDown)
	}

	suite.True(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenNoSettings_WhenNewBreaker_ThenTheDefaults() {
	for _, tc := range []struct {
		failures int
		cooldown time.Duration
	}{{0, 0}, {-1, -time.Second}} {
		now := time.Now()
		next := &fakeLimiter{err: errors.New("redis down")}
		b := NewBreaker(next, tc.failures, tc.cooldown, WithBreakerClock(func() time.Time { return now }))

		for range DefaultBreakerFailures - 1 {
			_, _ = b.Allow(suite.ctx, "k", Limit{Requests: 1, Period: time.Minute})
		}
		suite.False(b.Open(), "below the default failures")
		_, _ = b.Allow(suite.ctx, "k", Limit{Requests: 1, Period: time.Minute})
		suite.True(b.Open(), "at the default failures")

		now = now.Add(DefaultBreakerCooldown - time.Millisecond)
		_, err := b.Allow(suite.ctx, "k", Limit{Requests: 1, Period: time.Minute})
		suite.ErrorIs(err, ErrCircuitOpen, "within the default cooldown")
		now = now.Add(time.Millisecond)
		next.set(nil)
		_, err = b.Allow(suite.ctx, "k", Limit{Requests: 1, Period: time.Minute})
		suite.NoError(err, "after it")
	}
	suite.Equal(3, DefaultBreakerFailures)
	suite.Equal(10*time.Second, DefaultBreakerCooldown)
}

// On Redis, stopped: the calls of an open circuit do not wait for the dial.
func (suite *breakerTestSuite) Test_GivenRedisDown_WhenTheCircuitOpens_ThenTheCallsNoLongerWait() {
	mr := miniredis.RunT(suite.T())
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), DialTimeout: 200 * time.Millisecond, MaxRetries: 1})
	suite.T().Cleanup(func() { _ = rdb.Close() })
	breaker := NewBreaker(NewRedis(rdb, "shop"), 2, time.Minute)
	mr.Close()

	for range 2 {
		_, err := breaker.Allow(suite.ctx, "login:203.0.113.7", fiveAMinute)
		suite.Require().Error(err)
	}
	start := time.Now()
	_, err := breaker.Allow(suite.ctx, "login:203.0.113.7", fiveAMinute)

	suite.ErrorIs(err, ErrCircuitOpen)
	suite.Less(time.Since(start), 10*time.Millisecond)
}
