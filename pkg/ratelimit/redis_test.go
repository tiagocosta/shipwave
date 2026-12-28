package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
)

// These tests run the limiter on miniredis, with a clock the test moves.
type redisLimiterTestSuite struct {
	suite.Suite
	ctx     context.Context
	mr      *miniredis.Miniredis
	rdb     *redis.Client
	now     time.Time
	limiter *RedisLimiter
}

func TestRedisLimiterTestSuite(t *testing.T) {
	suite.Run(t, new(redisLimiterTestSuite))
}

func (suite *redisLimiterTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.mr = miniredis.RunT(suite.T())
	suite.rdb = redis.NewClient(&redis.Options{Addr: suite.mr.Addr()})
	suite.T().Cleanup(func() { _ = suite.rdb.Close() })
	suite.now = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	suite.limiter = NewRedis(suite.rdb, "shop", WithClock(func() time.Time { return suite.now }))
}

// fiveAMinute is 5 requests a minute: one every 12 seconds.
var fiveAMinute = Limit{Requests: 5, Period: time.Minute}

func (suite *redisLimiterTestSuite) allow(key string, limit Limit) Result {
	result, err := suite.limiter.Allow(suite.ctx, key, limit)
	suite.Require().NoError(err)
	return result
}

func (suite *redisLimiterTestSuite) Test_GivenANewKey_WhenAllow_ThenAllowABurstOfTheRequestsOfTheLimit() {
	for remaining := 4; remaining >= 0; remaining-- {
		result := suite.allow("login:1", fiveAMinute)

		suite.True(result.Allowed)
		suite.Equal(remaining, result.Remaining)
		suite.Zero(result.RetryAfter)
	}

	result := suite.allow("login:1", fiveAMinute)

	suite.False(result.Allowed, "the sixth request in the minute")
	suite.Zero(result.Remaining)
	suite.Equal(12*time.Second, result.RetryAfter, "one request comes back every period/requests")
}

func (suite *redisLimiterTestSuite) Test_GivenTheLimitUsed_WhenTimePasses_ThenOneRequestComesBackEveryInterval() {
	for range 5 {
		suite.allow("login:1", fiveAMinute)
	}

	suite.now = suite.now.Add(11 * time.Second)
	result := suite.allow("login:1", fiveAMinute)
	suite.False(result.Allowed)
	suite.Equal(time.Second, result.RetryAfter)

	suite.now = suite.now.Add(time.Second)
	suite.True(suite.allow("login:1", fiveAMinute).Allowed, "12 seconds later")
	suite.False(suite.allow("login:1", fiveAMinute).Allowed, "only one came back")
}

func (suite *redisLimiterTestSuite) Test_GivenARefusedRequest_WhenAllow_ThenItDoesNotCount() {
	for range 5 {
		suite.allow("login:1", fiveAMinute)
	}
	for range 10 {
		suite.False(suite.allow("login:1", fiveAMinute).Allowed)
	}

	suite.now = suite.now.Add(12 * time.Second)

	suite.True(suite.allow("login:1", fiveAMinute).Allowed, "the refused requests did not push the wait further")
}

func (suite *redisLimiterTestSuite) Test_GivenAKeyIdleForAPeriod_WhenAllow_ThenItHasTheWholeBurstAgain() {
	for range 5 {
		suite.allow("login:1", fiveAMinute)
	}

	suite.now = suite.now.Add(time.Hour)

	suite.Equal(4, suite.allow("login:1", fiveAMinute).Remaining, "no more than the burst, however long it waited")
}

func (suite *redisLimiterTestSuite) Test_GivenTwoKeys_WhenAllow_ThenEachHasItsOwnLimit() {
	for range 5 {
		suite.allow("login:1", fiveAMinute)
	}

	suite.True(suite.allow("login:2", fiveAMinute).Allowed)
	suite.False(suite.allow("login:1", fiveAMinute).Allowed)
}

func (suite *redisLimiterTestSuite) Test_GivenAPrefix_WhenAllow_ThenTheKeyIsUnderItAndExpiresWhenTheBurstIsBack() {
	suite.allow("login:1", fiveAMinute)
	suite.allow("login:1", fiveAMinute)

	suite.True(suite.mr.Exists("shop:ratelimit:login:1"))
	suite.Equal(24*time.Second, suite.mr.TTL("shop:ratelimit:login:1"), "two requests take 24 seconds to come back")

	unprefixed := NewRedis(suite.rdb, "", WithClock(func() time.Time { return suite.now }))
	_, err := unprefixed.Allow(suite.ctx, "login:1", fiveAMinute)
	suite.Require().NoError(err)
	suite.True(suite.mr.Exists("ratelimit:login:1"))
}

func (suite *redisLimiterTestSuite) Test_GivenALimitThatDoesNotDivideEvenly_WhenAllow_ThenAllowItsRequests() {
	sevenAMinute := Limit{Requests: 7, Period: time.Minute}

	for range 7 {
		suite.True(suite.allow("login:1", sevenAMinute).Allowed)
	}
	suite.False(suite.allow("login:1", sevenAMinute).Allowed)
}

func (suite *redisLimiterTestSuite) Test_GivenAnInvalidLimit_WhenAllow_ThenErrInvalidLimit() {
	for _, limit := range []Limit{{}, {Requests: 5}, {Period: time.Minute}, {Requests: 2, Period: time.Microsecond}} {
		_, err := suite.limiter.Allow(suite.ctx, "login:1", limit)

		suite.ErrorIs(err, ErrInvalidLimit, limit.String())
	}
}

func (suite *redisLimiterTestSuite) Test_GivenTheLimitUsed_WhenReset_ThenTheKeyHasTheWholeBurstAgain() {
	for range 5 {
		suite.allow("login:1", fiveAMinute)
	}
	suite.allow("login:2", fiveAMinute)

	suite.Require().NoError(suite.limiter.Reset(suite.ctx, "login:1"))

	suite.False(suite.mr.Exists("shop:ratelimit:login:1"))
	suite.Equal(4, suite.allow("login:1", fiveAMinute).Remaining)
	suite.Equal(3, suite.allow("login:2", fiveAMinute).Remaining, "the other keys keep their counts")
}

func (suite *redisLimiterTestSuite) Test_GivenAKeyWithoutRequests_WhenReset_ThenSucceed() {
	suite.NoError(suite.limiter.Reset(suite.ctx, "login:1"))
}

func (suite *redisLimiterTestSuite) Test_GivenRedisDown_WhenReset_ThenFail() {
	suite.mr.Close()

	suite.ErrorContains(suite.limiter.Reset(suite.ctx, "login:1"), "rate limit login:1")
}

func (suite *redisLimiterTestSuite) Test_GivenRedisDown_WhenAllow_ThenFail() {
	suite.mr.Close()

	_, err := suite.limiter.Allow(suite.ctx, "login:1", fiveAMinute)

	suite.ErrorContains(err, "rate limit login:1")
}

func (suite *redisLimiterTestSuite) Test_GivenRedisUp_WhenPing_ThenSucceed() {
	suite.NoError(suite.limiter.Ping(suite.ctx))
}

func (suite *redisLimiterTestSuite) Test_GivenRedisDown_WhenPing_ThenFail() {
	suite.mr.Close()

	suite.ErrorContains(suite.limiter.Ping(suite.ctx), "rate limit: ")
}
