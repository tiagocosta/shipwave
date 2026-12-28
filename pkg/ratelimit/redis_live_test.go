package ratelimit

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// These tests run the script on a real Redis, in a container
// (testcontainers): its Lua, not miniredis's, with times of today. They are
// skipped without Docker.
type redisLimiterLiveTestSuite struct {
	suite.Suite
	ctx context.Context
	rdb *redis.Client
}

func TestRedisLimiterLiveTestSuite(t *testing.T) {
	suite.Run(t, new(redisLimiterLiveTestSuite))
}

func (suite *redisLimiterLiveTestSuite) SetupSuite() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	suite.ctx = context.Background()

	container, err := tcredis.Run(suite.ctx, "redis:7-alpine")
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	url, err := container.ConnectionString(suite.ctx)
	suite.Require().NoError(err)
	options, err := redis.ParseURL(url)
	suite.Require().NoError(err)
	suite.rdb = redis.NewClient(options)
	suite.T().Cleanup(func() { _ = suite.rdb.Close() })
}

func (suite *redisLimiterLiveTestSuite) SetupTest() {
	suite.Require().NoError(suite.rdb.FlushAll(suite.ctx).Err())
}

func (suite *redisLimiterLiveTestSuite) Test_GivenTheRealClock_WhenAllow_ThenAllowTheBurstAndRefuseTheRest() {
	limiter := NewRedis(suite.rdb, "shop")
	limit := Limit{Requests: 3, Period: time.Hour}

	for remaining := 2; remaining >= 0; remaining-- {
		result, err := limiter.Allow(suite.ctx, "login:1", limit)
		suite.Require().NoError(err)
		suite.True(result.Allowed)
		suite.Equal(remaining, result.Remaining)
	}
	result, err := limiter.Allow(suite.ctx, "login:1", limit)
	suite.Require().NoError(err)
	suite.False(result.Allowed)
	suite.InDelta(20*time.Minute, result.RetryAfter, float64(time.Second))

	tat, err := suite.rdb.Get(suite.ctx, "shop:ratelimit:login:1").Int64()
	suite.Require().NoError(err, "the time is stored as an exact integer, not 1.7e+15")
	suite.InDelta(time.Now().Add(time.Hour).UnixMicro(), tat, float64(time.Second.Microseconds()))
	ttl, err := suite.rdb.PTTL(suite.ctx, "shop:ratelimit:login:1").Result()
	suite.Require().NoError(err)
	suite.InDelta(time.Hour, ttl, float64(time.Second))
}

func (suite *redisLimiterLiveTestSuite) Test_GivenConcurrentRequests_WhenAllow_ThenAllowNoMoreThanTheLimit() {
	limiter := NewRedis(suite.rdb, "shop")
	limit := Limit{Requests: 10, Period: time.Hour}

	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			result, err := limiter.Allow(suite.ctx, "login:1", limit)
			if err == nil && result.Allowed {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()

	suite.Equal(int32(10), allowed.Load(), "each request is one atomic script run")
}
