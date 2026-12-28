package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
)

type sampleUser struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type redisCacheTestSuite struct {
	suite.Suite
	ctx   context.Context
	mr    *miniredis.Miniredis
	cache *RedisCache
}

func TestRedisCacheTestSuite(t *testing.T) {
	suite.Run(t, new(redisCacheTestSuite))
}

func (suite *redisCacheTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.mr = miniredis.RunT(suite.T())
	suite.cache = NewRedisCache(suite.client(), "app")
}

// client opens a client of the miniredis, closed when the test ends.
func (suite *redisCacheTestSuite) client() *redis.Client {
	rdb := redis.NewClient(&redis.Options{Addr: suite.mr.Addr()})
	suite.T().Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func (suite *redisCacheTestSuite) TestHasSetGetForget() {
	exists, err := suite.cache.Has(suite.ctx, "user:1")
	suite.Require().NoError(err)
	suite.False(exists)

	_, err = suite.cache.Get(suite.ctx, "user:1")
	suite.ErrorIs(err, ErrCacheMiss)

	err = suite.cache.Set(suite.ctx, "user:1", "tiago", 60)
	suite.Require().NoError(err)

	exists, err = suite.cache.Has(suite.ctx, "user:1")
	suite.Require().NoError(err)
	suite.True(exists)

	val, err := suite.cache.Get(suite.ctx, "user:1")
	suite.Require().NoError(err)
	suite.Equal("tiago", val)

	err = suite.cache.Forget(suite.ctx, "user:1")
	suite.Require().NoError(err)

	exists, err = suite.cache.Has(suite.ctx, "user:1")
	suite.Require().NoError(err)
	suite.False(exists)
}

func (suite *redisCacheTestSuite) TestTTL() {
	err := suite.cache.Set(suite.ctx, "temp:key", "valor", 10)
	suite.Require().NoError(err)

	suite.mr.FastForward(11 * time.Second)

	exists, err := suite.cache.Has(suite.ctx, "temp:key")
	suite.Require().NoError(err)
	suite.False(exists)

	_, err = suite.cache.Get(suite.ctx, "temp:key")
	suite.ErrorIs(err, ErrCacheMiss)
}

func (suite *redisCacheTestSuite) TestEmptyByMatchAndEmpty() {
	// Key from another prefix sharing the same Redis instance
	err := suite.mr.Set("other_service:config", `"keep-me"`)
	suite.Require().NoError(err)

	suite.Require().NoError(suite.cache.Set(suite.ctx, "users:1", "u1"))
	suite.Require().NoError(suite.cache.Set(suite.ctx, "users:2", "u2"))
	suite.Require().NoError(suite.cache.Set(suite.ctx, "posts:1", "p1"))

	// Removes only "app:users:*"
	suite.Require().NoError(suite.cache.EmptyByMatch(suite.ctx, "users:*"))

	hasU1, err := suite.cache.Has(suite.ctx, "users:1")
	suite.Require().NoError(err)
	suite.False(hasU1)

	hasU2, err := suite.cache.Has(suite.ctx, "users:2")
	suite.Require().NoError(err)
	suite.False(hasU2)

	hasP1, err := suite.cache.Has(suite.ctx, "posts:1")
	suite.Require().NoError(err)
	suite.True(hasP1)

	// Empty removes everything under the "app" prefix but keeps "other_service"
	suite.Require().NoError(suite.cache.Empty(suite.ctx))

	hasP1AfterEmpty, err := suite.cache.Has(suite.ctx, "posts:1")
	suite.Require().NoError(err)
	suite.False(hasP1AfterEmpty)
	suite.True(suite.mr.Exists("other_service:config"))
}

func (suite *redisCacheTestSuite) TestGetAsPreservesStructTypes() {
	now := time.Now().UTC().Truncate(time.Second)
	original := sampleUser{
		ID:        42,
		Name:      "Tiago",
		CreatedAt: now,
	}

	suite.Require().NoError(suite.cache.Set(suite.ctx, "user:42", original, 300))

	got, err := GetAs[sampleUser](suite.ctx, suite.cache, "user:42")
	suite.Require().NoError(err)
	suite.Equal(original, got)
	suite.IsType(int(0), got.ID)
	suite.True(now.Equal(got.CreatedAt))
}

func (suite *redisCacheTestSuite) TestRememberCacheHitAndMiss() {
	var loaderCalls atomic.Int32
	loader := func(ctx context.Context) (sampleUser, error) {
		loaderCalls.Add(1)
		return sampleUser{ID: 7, Name: "Loaded"}, nil
	}

	// 1st call: cache miss -> runs the loader and stores in Redis
	u1, err := Remember(suite.ctx, suite.cache, "user:7", 60, loader)
	suite.Require().NoError(err)
	suite.Equal(7, u1.ID)
	suite.Equal(int32(1), loaderCalls.Load())

	// 2nd call: cache hit -> returns from Redis without running the loader
	u2, err := Remember(suite.ctx, suite.cache, "user:7", 60, loader)
	suite.Require().NoError(err)
	suite.Equal(u1, u2)
	suite.Equal(int32(1), loaderCalls.Load())
}

func (suite *redisCacheTestSuite) TestRememberFailOpenWhenRedisIsDown() {
	// Simulates Redis going down before the operation
	suite.mr.Close()

	var loaderCalls atomic.Int32
	val, err := Remember(suite.ctx, suite.cache, "user:99", 60, func(ctx context.Context) (string, error) {
		loaderCalls.Add(1)
		return "dados-do-banco", nil
	})

	// Fail-open: no error is returned even with Redis down
	suite.Require().NoError(err)
	suite.Equal("dados-do-banco", val)
	suite.Equal(int32(1), loaderCalls.Load())
}

func (suite *redisCacheTestSuite) TestRememberPropagatesLoaderError() {
	dbErr := errors.New("database connection refused")

	_, err := Remember(suite.ctx, suite.cache, "user:500", 60, func(ctx context.Context) (string, error) {
		return "", dbErr
	})

	suite.ErrorIs(err, dbErr)
}

func (suite *redisCacheTestSuite) TestRememberSingleflightDeduplicatesConcurrentMisses() {
	var loaderCalls atomic.Int32
	const goroutines = 20

	var wg sync.WaitGroup
	wg.Add(goroutines)

	results := make([]string, goroutines)
	errs := make([]error, goroutines)

	for i := range goroutines {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = Remember(suite.ctx, suite.cache, "expensive:report", 60, func(ctx context.Context) (string, error) {
				loaderCalls.Add(1)
				time.Sleep(30 * time.Millisecond)
				return "relatorio-pronto", nil
			})
		}(i)
	}

	wg.Wait()

	for i := range goroutines {
		suite.Require().NoError(errs[i])
		suite.Equal("relatorio-pronto", results[i])
	}
	suite.Equal(int32(1), loaderCalls.Load())
}

// newCacheWithoutPrefix returns a RedisCache without prefix on the same miniredis.
func (suite *redisCacheTestSuite) newCacheWithoutPrefix() *RedisCache {
	return NewRedisCache(suite.client(), "")
}

func (suite *redisCacheTestSuite) TestKeysArePrefixed() {
	suite.Require().NoError(suite.cache.Set(suite.ctx, "user:1", "tiago"))

	suite.True(suite.mr.Exists("app:user:1"))
	suite.False(suite.mr.Exists("user:1"))
}

func (suite *redisCacheTestSuite) TestKeysWithoutPrefix() {
	c := suite.newCacheWithoutPrefix()

	suite.Require().NoError(c.Set(suite.ctx, "user:1", "tiago"))

	suite.True(suite.mr.Exists("user:1"))
}

func (suite *redisCacheTestSuite) TestSetStoresJSON() {
	suite.Require().NoError(suite.cache.Set(suite.ctx, "user:1", sampleUser{ID: 1, Name: "Tiago"}))

	raw, err := suite.mr.Get("app:user:1")
	suite.Require().NoError(err)
	suite.JSONEq(`{"id":1,"name":"Tiago","created_at":"0001-01-01T00:00:00Z"}`, raw)
}

func (suite *redisCacheTestSuite) TestSetWithoutTTLDoesNotExpire() {
	for name, args := range map[string][]int{"no ttl": nil, "zero": {0}, "negative": {-1}} {
		suite.Require().NoError(suite.cache.Set(suite.ctx, "key", "value", args...), name)

		suite.Zero(suite.mr.TTL("app:key"), name)
	}
}

func (suite *redisCacheTestSuite) TestSetMarshalError() {
	err := suite.cache.Set(suite.ctx, "ch", make(chan int))

	suite.Error(err)
	suite.False(suite.mr.Exists("app:ch"))
}

func (suite *redisCacheTestSuite) TestGetInvalidJSON() {
	suite.Require().NoError(suite.mr.Set("app:broken", "not-json"))

	_, err := suite.cache.Get(suite.ctx, "broken")
	suite.Error(err)

	_, err = GetAs[string](suite.ctx, suite.cache, "broken")
	suite.Error(err)
}

func (suite *redisCacheTestSuite) TestGetBytes() {
	suite.Require().NoError(suite.cache.Set(suite.ctx, "user:1", "tiago"))

	raw, err := suite.cache.GetBytes(suite.ctx, "user:1")
	suite.Require().NoError(err)
	suite.Equal(`"tiago"`, string(raw))

	_, err = suite.cache.GetBytes(suite.ctx, "missing")
	suite.ErrorIs(err, ErrCacheMiss)
}

func (suite *redisCacheTestSuite) TestEmptyByMatchInBatches() {
	const total = 250 // more than the batch size of 100
	for i := range total {
		suite.Require().NoError(suite.cache.Set(suite.ctx, fmt.Sprintf("users:%d", i), i))
	}
	suite.Require().NoError(suite.cache.Set(suite.ctx, "posts:1", "p1"))

	suite.Require().NoError(suite.cache.EmptyByMatch(suite.ctx, "users:*"))

	suite.Equal([]string{"app:posts:1"}, suite.mr.Keys())
}

func (suite *redisCacheTestSuite) TestEmptyByMatchWithoutMatches() {
	suite.Require().NoError(suite.cache.Set(suite.ctx, "posts:1", "p1"))

	suite.NoError(suite.cache.EmptyByMatch(suite.ctx, "users:*"))
	suite.True(suite.mr.Exists("app:posts:1"))
}

func (suite *redisCacheTestSuite) TestEmptyWithoutPrefixFlushesDB() {
	c := suite.newCacheWithoutPrefix()
	suite.Require().NoError(suite.mr.Set("other_service:config", "x"))
	suite.Require().NoError(c.Set(suite.ctx, "user:1", "tiago"))

	suite.Require().NoError(c.Empty(suite.ctx))

	suite.Empty(suite.mr.Keys(), "without prefix the whole database is flushed")
}

func (suite *redisCacheTestSuite) TestOperationsFailWhenRedisIsDown() {
	suite.mr.Close()

	_, err := suite.cache.Has(suite.ctx, "key")
	suite.Error(err)

	_, err = suite.cache.Get(suite.ctx, "key")
	suite.Error(err)
	suite.NotErrorIs(err, ErrCacheMiss, "a connection error is not a cache miss")

	suite.Error(suite.cache.Set(suite.ctx, "key", "value"))
	suite.Error(suite.cache.Forget(suite.ctx, "key"))
	suite.Error(suite.cache.EmptyByMatch(suite.ctx, "*"))
	suite.Error(suite.cache.Empty(suite.ctx))
	suite.Error(suite.cache.Ping(suite.ctx))
}

func (suite *redisCacheTestSuite) TestPing() {
	suite.NoError(suite.cache.Ping(suite.ctx))
}

func (suite *redisCacheTestSuite) TestZeroValueCache() {
	var c RedisCache

	suite.EqualError(c.Ping(suite.ctx), "cache: redis client is nil")
}

func (suite *redisCacheTestSuite) TestPingOnNilCache() {
	var c *RedisCache

	suite.NotPanics(func() {
		suite.EqualError(c.Ping(suite.ctx), "cache: redis client is nil")
	})
}

func (suite *redisCacheTestSuite) TestLoaderTimeoutNotConfigured() {
	d, configured := suite.cache.LoaderTimeout()

	suite.False(configured)
	suite.Zero(d)
}

func (suite *redisCacheTestSuite) TestWithDefaultLoaderTimeout() {
	c := NewRedisCache(suite.client(), "app", WithDefaultLoaderTimeout(5*time.Second))

	d, configured := c.LoaderTimeout()
	suite.True(configured)
	suite.Equal(5*time.Second, d)

	var remaining time.Duration
	_, err := Remember(suite.ctx, c, "key", 60, func(ctx context.Context) (string, error) {
		deadline, _ := ctx.Deadline()
		remaining = time.Until(deadline)
		return "value", nil
	})
	suite.Require().NoError(err)
	suite.InDelta(5*time.Second, remaining, float64(time.Second), "Remember uses the cache's default")
}
