package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

// memoryCache is an in-memory Cache that does not implement rawGetter,
// so GetAs and Remember use their generic fallback path with it.
type memoryCache struct {
	mu     sync.Mutex
	items  map[string]any
	ttls   map[string]int
	getErr error
	setErr error
}

func newMemoryCache() *memoryCache {
	return &memoryCache{items: map[string]any{}, ttls: map[string]int{}}
}

func (m *memoryCache) Has(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.items[key]
	return ok, nil
}

func (m *memoryCache) Get(_ context.Context, key string) (any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return nil, m.getErr
	}
	v, ok := m.items[key]
	if !ok {
		return nil, ErrCacheMiss
	}
	return v, nil
}

func (m *memoryCache) Set(_ context.Context, key string, value any, args ...int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	m.items[key] = value
	if len(args) > 0 {
		m.ttls[key] = args[0]
	}
	return nil
}

func (m *memoryCache) Forget(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}

func (m *memoryCache) EmptyByMatch(context.Context, string) error { return nil }

func (m *memoryCache) Empty(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items = map[string]any{}
	return nil
}

type cacheTestSuite struct {
	suite.Suite
	ctx   context.Context
	cache *memoryCache
}

func TestCacheTestSuite(t *testing.T) {
	suite.Run(t, new(cacheTestSuite))
}

func (suite *cacheTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.cache = newMemoryCache()
}

func (suite *cacheTestSuite) TestMemoryCacheIsNotRawGetter() {
	_, ok := any(suite.cache).(rawGetter)
	suite.False(ok, "the fallback path must be exercised")
}

func (suite *cacheTestSuite) TestGetAsReturnsTypedValue() {
	user := sampleUser{ID: 1, Name: "Tiago"}
	suite.cache.items["user:1"] = user

	got, err := GetAs[sampleUser](suite.ctx, suite.cache, "user:1")

	suite.Require().NoError(err)
	suite.Equal(user, got)
}

func (suite *cacheTestSuite) TestGetAsConvertsGenericValue() {
	// A value decoded from JSON into any, as RedisCache.Get returns it
	suite.cache.items["user:2"] = map[string]any{"id": float64(2), "name": "Ana"}

	got, err := GetAs[sampleUser](suite.ctx, suite.cache, "user:2")

	suite.Require().NoError(err)
	suite.Equal(sampleUser{ID: 2, Name: "Ana"}, got)
}

func (suite *cacheTestSuite) TestGetAsCacheMiss() {
	got, err := GetAs[sampleUser](suite.ctx, suite.cache, "missing")

	suite.ErrorIs(err, ErrCacheMiss)
	suite.Zero(got)
}

func (suite *cacheTestSuite) TestGetAsGetError() {
	suite.cache.getErr = errors.New("connection reset")

	_, err := GetAs[string](suite.ctx, suite.cache, "key")

	suite.ErrorIs(err, suite.cache.getErr)
}

func (suite *cacheTestSuite) TestGetAsMarshalError() {
	suite.cache.items["fn"] = func() {} // functions cannot be encoded to JSON

	got, err := GetAs[string](suite.ctx, suite.cache, "fn")

	suite.Error(err)
	suite.Empty(got)
}

func (suite *cacheTestSuite) TestGetAsTypeMismatch() {
	suite.cache.items["name"] = "not a number"

	got, err := GetAs[int](suite.ctx, suite.cache, "name")

	suite.Error(err)
	suite.Zero(got)
}

func (suite *cacheTestSuite) TestRememberMissStoresWithTTL() {
	got, err := Remember(suite.ctx, suite.cache, "user:3", 120, func(context.Context) (sampleUser, error) {
		return sampleUser{ID: 3, Name: "Loaded"}, nil
	})

	suite.Require().NoError(err)
	suite.Equal(sampleUser{ID: 3, Name: "Loaded"}, got)
	suite.Equal(sampleUser{ID: 3, Name: "Loaded"}, suite.cache.items["user:3"])
	suite.Equal(120, suite.cache.ttls["user:3"])
}

func (suite *cacheTestSuite) TestRememberHitSkipsLoader() {
	suite.cache.items["user:4"] = sampleUser{ID: 4, Name: "Cached"}

	got, err := Remember(suite.ctx, suite.cache, "user:4", 60, func(context.Context) (sampleUser, error) {
		suite.Fail("loader must not be called on a cache hit")
		return sampleUser{}, nil
	})

	suite.Require().NoError(err)
	suite.Equal("Cached", got.Name)
}

func (suite *cacheTestSuite) TestRememberSetFailureIsBestEffort() {
	suite.cache.setErr = errors.New("read-only replica")

	got, err := Remember(suite.ctx, suite.cache, "user:5", 60, func(context.Context) (string, error) {
		return "from database", nil
	})

	suite.Require().NoError(err, "a failure to store must not fail the request")
	suite.Equal("from database", got)
	suite.Empty(suite.cache.items)
}

func (suite *cacheTestSuite) TestRememberGetFailureFallsBackToLoader() {
	suite.cache.getErr = errors.New("timeout")

	got, err := Remember(suite.ctx, suite.cache, "user:6", 60, func(context.Context) (string, error) {
		return "from database", nil
	})

	suite.Require().NoError(err)
	suite.Equal("from database", got)
}

func (suite *cacheTestSuite) TestRememberLoaderErrorIsNotCached() {
	dbErr := errors.New("database down")

	_, err := Remember(suite.ctx, suite.cache, "user:7", 60, func(context.Context) (string, error) {
		return "", dbErr
	})

	suite.ErrorIs(err, dbErr)
	suite.NotContains(suite.cache.items, "user:7")
}

// blockingLoader returns a loader that signals started when it begins and
// only returns value after release is closed.
func blockingLoader[T any](value T, started chan<- struct{}, release <-chan struct{}) func(context.Context) (T, error) {
	return func(context.Context) (T, error) {
		close(started)
		<-release
		return value, nil
	}
}

// result holds what a Remember call running in a goroutine returned.
type result[T any] struct {
	val T
	err error
}

func remember[T any](ctx context.Context, c Cache, key string, loader func(context.Context) (T, error)) <-chan result[T] {
	ch := make(chan result[T], 1)
	go func() {
		val, err := Remember(ctx, c, key, 60, loader)
		ch <- result[T]{val, err}
	}()
	return ch
}

// await waits for a Remember call running in a goroutine, failing the test after a timeout.
func await[T any](suite *cacheTestSuite, ch <-chan result[T], msg string) result[T] {
	select {
	case r := <-ch:
		return r
	case <-time.After(2 * time.Second):
		suite.FailNow("Remember did not return: " + msg)
		return result[T]{}
	}
}

func (suite *cacheTestSuite) TestRememberDoesNotShareLoadsBetweenCaches() {
	tenantA, tenantB := newMemoryCache(), newMemoryCache()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	a := remember(suite.ctx, tenantA, "settings", blockingLoader("A-data", started, release))
	<-started // tenant A is loading "settings"

	b := remember(suite.ctx, tenantB, "settings", func(context.Context) (string, error) {
		return "B-data", nil
	})

	rb := await(suite, b, "tenant B must not wait for tenant A's load")
	suite.Require().NoError(rb.err)
	suite.Equal("B-data", rb.val)
	suite.Equal("B-data", tenantB.items["settings"])

	release <- struct{}{}
	ra := await(suite, a, "tenant A")
	suite.Require().NoError(ra.err)
	suite.Equal("A-data", ra.val)
	suite.Equal("A-data", tenantA.items["settings"])
}

func (suite *cacheTestSuite) TestRememberDoesNotShareLoadsBetweenTypes() {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	s := remember(suite.ctx, suite.cache, "key", blockingLoader("text", started, release))
	<-started // a string is being loaded for "key"

	var r result[int]
	suite.NotPanics(func() {
		r = await(suite, remember(suite.ctx, suite.cache, "key", func(context.Context) (int, error) {
			return 42, nil
		}), "the int call must not wait for the string load")
	})
	suite.Require().NoError(r.err)
	suite.Equal(42, r.val)

	release <- struct{}{}
	rs := await(suite, s, "string call")
	suite.Require().NoError(rs.err)
	suite.Equal("text", rs.val)
}

func (suite *cacheTestSuite) TestRememberSharesLoadForSameCacheKeyAndType() {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	loader := func(ctx context.Context) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return "shared", nil
	}

	first := remember(suite.ctx, suite.cache, "report", loader)
	<-started
	second := remember(suite.ctx, suite.cache, "report", loader)
	time.Sleep(20 * time.Millisecond) // lets the second call join the load in progress
	close(release)

	suite.Equal("shared", await(suite, first, "first").val)
	suite.Equal("shared", await(suite, second, "second").val)
	suite.Equal(int32(1), calls.Load(), "loader runs once")
}

func (suite *cacheTestSuite) TestRememberCanceledCallerDoesNotAffectOthers() {
	started, release := make(chan struct{}), make(chan struct{})
	var loaderCtxErr error
	loader := func(ctx context.Context) (string, error) {
		close(started)
		<-release
		loaderCtxErr = ctx.Err()
		return "report", nil
	}

	leaderCtx, cancelLeader := context.WithCancel(suite.ctx)
	leader := remember(leaderCtx, suite.cache, "report", loader)
	<-started

	follower := remember(suite.ctx, suite.cache, "report", loader)
	time.Sleep(20 * time.Millisecond) // lets the follower join the load in progress

	cancelLeader()
	rl := await(suite, leader, "the canceled caller must return right away")
	suite.ErrorIs(rl.err, context.Canceled)

	close(release)
	rf := await(suite, follower, "follower")
	suite.Require().NoError(rf.err, "the follower's context is still valid")
	suite.Equal("report", rf.val)
	suite.NoError(loaderCtxErr, "the loader is not canceled with the caller that started it")
}

func (suite *cacheTestSuite) TestRememberTimeoutStillCachesValue() {
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(suite.ctx, 20*time.Millisecond)
	defer cancel()

	r := await(suite, remember(ctx, suite.cache, "slow", blockingLoader("value", started, release)), "timeout")
	suite.ErrorIs(r.err, context.DeadlineExceeded)

	close(release)
	suite.Eventually(func() bool {
		ok, _ := suite.cache.Has(suite.ctx, "slow")
		return ok
	}, time.Second, 5*time.Millisecond, "the load finishes in background and is cached")
}

func (suite *cacheTestSuite) TestRememberLoaderKeepsContextValues() {
	type ctxKey struct{}
	ctx := context.WithValue(suite.ctx, ctxKey{}, "trace-123")

	got, err := Remember(ctx, suite.cache, "traced", 60, func(ctx context.Context) (any, error) {
		return ctx.Value(ctxKey{}), nil
	})

	suite.Require().NoError(err)
	suite.Equal("trace-123", got)
}

func (suite *cacheTestSuite) TestRememberNilInterfaceValue() {
	var got any
	var err error

	suite.NotPanics(func() {
		got, err = Remember(suite.ctx, suite.cache, "nothing", 60, func(context.Context) (any, error) {
			return nil, nil
		})
	})
	suite.Require().NoError(err)
	suite.Nil(got)
}

// ctxAwareLoader waits for release or for its context to end, like a database
// query that receives the context.
func ctxAwareLoader(value string, release <-chan struct{}) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		select {
		case <-release:
			return value, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func (suite *cacheTestSuite) TestRememberLoaderHasDefaultTimeout() {
	var deadline time.Time
	var hasDeadline bool
	before := time.Now()

	_, err := Remember(suite.ctx, suite.cache, "key", 60, func(ctx context.Context) (string, error) {
		deadline, hasDeadline = ctx.Deadline()
		return "value", nil
	})

	suite.Require().NoError(err)
	suite.Require().True(hasDeadline, "the loader context must have a deadline by default")
	suite.WithinDuration(before.Add(DefaultLoaderTimeout), deadline, time.Second)
}

func (suite *cacheTestSuite) TestRememberWithLoaderTimeout() {
	release := make(chan struct{})
	defer close(release)

	start := time.Now()
	got, err := Remember(suite.ctx, suite.cache, "slow", 60, ctxAwareLoader("value", release),
		WithLoaderTimeout(20*time.Millisecond))

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Empty(got)
	suite.Less(time.Since(start), time.Second, "the loader is stopped by the timeout")
	suite.NotContains(suite.cache.items, "slow", "nothing is cached when the loader times out")
}

func (suite *cacheTestSuite) TestRememberLoaderTimeoutReachesWaiters() {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	var once sync.Once
	loader := func(ctx context.Context) (string, error) {
		once.Do(func() { close(started) })
		return ctxAwareLoader("value", release)(ctx)
	}

	results := make(chan result[string], 2)
	go func() {
		val, err := Remember(suite.ctx, suite.cache, "slow", 60, loader, WithLoaderTimeout(100*time.Millisecond))
		results <- result[string]{val, err}
	}()
	<-started

	// Joins the load in progress: the timeout of the call that started it applies.
	follower := remember(suite.ctx, suite.cache, "slow", loader)

	suite.ErrorIs(await(suite, results, "leader").err, context.DeadlineExceeded)
	suite.ErrorIs(await(suite, follower, "follower").err, context.DeadlineExceeded)
}

func (suite *cacheTestSuite) TestRememberWithoutLoaderTimeout() {
	var hasDeadline bool

	_, err := Remember(suite.ctx, suite.cache, "key", 60, func(ctx context.Context) (string, error) {
		_, hasDeadline = ctx.Deadline()
		return "value", nil
	}, WithLoaderTimeout(0))

	suite.Require().NoError(err)
	suite.False(hasDeadline, "WithLoaderTimeout(0) disables the limit")
}

func (suite *cacheTestSuite) TestRememberLoaderTimeoutIgnoresCallerDeadline() {
	// The caller has a short deadline, but the loader keeps its own, longer one,
	// so the load can finish and be cached for the next callers.
	ctx, cancel := context.WithTimeout(suite.ctx, 10*time.Millisecond)
	defer cancel()
	var deadline time.Time
	before := time.Now()

	_, err := Remember(ctx, suite.cache, "key", 60, func(ctx context.Context) (string, error) {
		deadline, _ = ctx.Deadline()
		return "value", nil
	}, WithLoaderTimeout(time.Minute))

	suite.Require().NoError(err)
	suite.WithinDuration(before.Add(time.Minute), deadline, time.Second)
}

// timeoutCache is a memoryCache that provides a default loader timeout.
type timeoutCache struct {
	*memoryCache
	timeout time.Duration
}

func (c *timeoutCache) LoaderTimeout() (time.Duration, bool) {
	return c.timeout, true
}

// loaderDeadline runs Remember and returns the remaining time of the loader's
// context, or zero when it has no deadline.
func (suite *cacheTestSuite) loaderDeadline(c Cache, opts ...RememberOption) time.Duration {
	var remaining time.Duration
	_, err := Remember(suite.ctx, c, "key", 60, func(ctx context.Context) (string, error) {
		if deadline, ok := ctx.Deadline(); ok {
			remaining = time.Until(deadline)
		}
		return "value", nil
	}, opts...)
	suite.Require().NoError(err)
	return remaining
}

func (suite *cacheTestSuite) TestRememberUsesCacheLoaderTimeout() {
	c := &timeoutCache{memoryCache: newMemoryCache(), timeout: 5 * time.Second}

	suite.InDelta(5*time.Second, suite.loaderDeadline(c), float64(time.Second))
}

func (suite *cacheTestSuite) TestRememberCallOptionOverridesCacheLoaderTimeout() {
	c := &timeoutCache{memoryCache: newMemoryCache(), timeout: 5 * time.Second}

	suite.InDelta(time.Minute, suite.loaderDeadline(c, WithLoaderTimeout(time.Minute)), float64(time.Second))
}

func (suite *cacheTestSuite) TestRememberCacheLoaderTimeoutZeroDisablesLimit() {
	c := &timeoutCache{memoryCache: newMemoryCache(), timeout: 0}

	suite.Zero(suite.loaderDeadline(c))
}

func (suite *cacheTestSuite) TestRememberWithoutProviderUsesDefault() {
	suite.InDelta(DefaultLoaderTimeout, suite.loaderDeadline(suite.cache), float64(time.Second))
}
