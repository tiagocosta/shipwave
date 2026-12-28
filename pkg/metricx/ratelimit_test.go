package metricx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/metricx"
	"github.com/tiagocosta/shipwave/pkg/metricx/metrictest"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

var errLimiterDown = errors.New("redis down")

// fakeLimiter answers the results the test sets, and records the calls.
type fakeLimiter struct {
	result ratelimit.Result
	err    error
	resets []string
	pinged int
}

func (l *fakeLimiter) Allow(context.Context, string, ratelimit.Limit) (ratelimit.Result, error) {
	return l.result, l.err
}

func (l *fakeLimiter) Reset(_ context.Context, key string) error {
	l.resets = append(l.resets, key)
	return l.err
}

func (l *fakeLimiter) Ping(context.Context) error {
	l.pinged++
	return l.err
}

type rateLimiterTestSuite struct {
	suite.Suite
	provider *metricx.Provider
	measures *metrictest.Recorder
	fake     *fakeLimiter
	limiter  ratelimit.Limiter
}

func TestRateLimiterTestSuite(t *testing.T) {
	suite.Run(t, new(rateLimiterTestSuite))
}

func (suite *rateLimiterTestSuite) SetupTest() {
	suite.provider, suite.measures = metrictest.New(suite.T())
	suite.fake = &fakeLimiter{}
	suite.limiter = metricx.RateLimiter(suite.fake, "login", suite.provider)
}

func (suite *rateLimiterTestSuite) allow(result ratelimit.Result, err error) (ratelimit.Result, error) {
	suite.fake.result, suite.fake.err = result, err
	return suite.limiter.Allow(context.Background(), "login:ana", ratelimit.Limit{Requests: 5, Period: time.Minute})
}

// outcomes returns the requests counted, by outcome; each of the limit
// login.
func (suite *rateLimiterTestSuite) outcomes() map[any]int64 {
	out := map[any]int64{}
	for _, point := range suite.measures.Sum(metricx.RateLimitRequests) {
		suite.Equal("login", point.Attrs["ratelimit.limit"])
		out[point.Attrs["ratelimit.outcome"]] = point.Value
	}
	return out
}

func (suite *rateLimiterTestSuite) Test_GivenRequests_WhenAllowed_ThenTheyAreCountedByOutcomeAndAnsweredAsTheLimiterDoes() {
	allowed := ratelimit.Result{Allowed: true, Remaining: 4}
	rejected := ratelimit.Result{RetryAfter: time.Second}

	got, err := suite.allow(allowed, nil)
	suite.Require().NoError(err)
	suite.Equal(allowed, got)
	_, _ = suite.allow(allowed, nil)
	got, err = suite.allow(rejected, nil)
	suite.Require().NoError(err)
	suite.Equal(rejected, got)
	_, err = suite.allow(ratelimit.Result{}, errLimiterDown)
	suite.ErrorIs(err, errLimiterDown, "the caller decides to fail open")

	suite.Equal(map[any]int64{metricx.LimitAllowed: 2, metricx.LimitRejected: 1, metricx.LimitFailed: 1}, suite.outcomes())
	suite.Equal("{request}", suite.measures.Metrics()[metricx.RateLimitRequests].Unit)
}

func (suite *rateLimiterTestSuite) Test_GivenALimiter_WhenResetAndPinged_ThenItsLimiterIsAndNothingIsCounted() {
	suite.NoError(suite.limiter.Reset(context.Background(), "login:ana"))
	suite.NoError(suite.limiter.Ping(context.Background()))
	suite.fake.err = errLimiterDown
	suite.ErrorIs(suite.limiter.Ping(context.Background()), errLimiterDown)

	suite.Equal([]string{"login:ana"}, suite.fake.resets)
	suite.Equal(2, suite.fake.pinged)
	suite.Empty(suite.outcomes())
}

// Each limit has its own series, so a rejection of the login is not one of
// the e-mails.
func (suite *rateLimiterTestSuite) Test_GivenTwoLimits_WhenCounted_ThenEachHasItsSeries() {
	emails := metricx.RateLimiter(&fakeLimiter{}, "emails", suite.provider)

	_, _ = emails.Allow(context.Background(), "emails:ana", ratelimit.Limit{Requests: 1, Period: time.Minute})
	_, _ = suite.allow(ratelimit.Result{Allowed: true}, nil)

	byLimit := map[any]any{}
	for _, point := range suite.measures.Sum(metricx.RateLimitRequests) {
		byLimit[point.Attrs["ratelimit.limit"]] = point.Attrs["ratelimit.outcome"]
	}
	suite.Equal(map[any]any{"emails": metricx.LimitRejected, "login": metricx.LimitAllowed}, byLimit)
}

// The rate limit turned off is a nil limiter, which limits nothing: measured,
// it is still nil.
func (suite *rateLimiterTestSuite) Test_GivenANilLimiter_WhenMeasured_ThenItStaysNil() {
	suite.Nil(metricx.RateLimiter(nil, "login", suite.provider))
}
