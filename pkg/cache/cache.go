package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	Redis = "redis"
)

var ErrCacheMiss = errors.New("cache: key not found")

type Cache interface {
	Has(ctx context.Context, key string) (bool, error)
	Get(ctx context.Context, key string) (any, error)
	Set(ctx context.Context, key string, value any, args ...int) error
	Forget(ctx context.Context, key string) error
	EmptyByMatch(ctx context.Context, key string) error
	Empty(ctx context.Context) error
}

// rawGetter is an optional internal interface that avoids serializing twice.
type rawGetter interface {
	GetBytes(ctx context.Context, key string) ([]byte, error)
}

// DefaultLoaderTimeout limits how long a Remember loader can run when neither
// the call (WithLoaderTimeout) nor the cache (LoaderTimeoutProvider) defines
// another value.
const DefaultLoaderTimeout = 30 * time.Second

// LoaderTimeoutProvider can be implemented by a Cache to define the default
// timeout of the Remember loaders that use it (e.g. from the configuration).
// The bool reports whether a value was configured; a value <= 0 disables the limit.
type LoaderTimeoutProvider interface {
	LoaderTimeout() (time.Duration, bool)
}

type rememberOptions struct {
	loaderTimeout time.Duration
}

// RememberOption configures a call to Remember.
type RememberOption func(*rememberOptions)

// WithLoaderTimeout sets the maximum time the loader can run.
// With d <= 0 the loader runs without a time limit.
func WithLoaderTimeout(d time.Duration) RememberOption {
	return func(o *rememberOptions) {
		o.loaderTimeout = d
	}
}

var sfGroup singleflight.Group

// flightKey identifies a load in sfGroup. Besides the key, it includes the
// cache instance and the type T, so that concurrent calls only share a load
// when they would read and write the same entry with the same type: caches
// with different prefixes (e.g. one per tenant) never share results, and
// calls with different types never receive a value they cannot convert.
func flightKey[T any](c Cache, key string) string {
	return fmt.Sprintf("%p|%v|%s", c, reflect.TypeFor[T](), key)
}

// Remember looks the key up in the cache.
// On a cache miss or a Redis failure (fail-open), it runs loader, tries to
// store the result in the cache on a best-effort basis and returns T.
//
// Concurrent calls for the same key, on the same cache and with the same T,
// share a single run of the loader (protection against cache stampede).
// The loader receives a context that keeps the values of ctx (trace ids etc.)
// but is not canceled with it: if the caller that started the load gives up,
// the other calls waiting for the same key still receive the result, and the
// value is still stored in the cache. Each call, in turn, stops waiting when
// its own ctx is canceled and returns ctx.Err().
//
// The loader context expires after a timeout, which bounds stuck loads, since
// it is not canceled with ctx. The first value defined among these applies:
// WithLoaderTimeout in the call, the cache's LoaderTimeout (CACHE_LOADER_TIMEOUT
// in the RedisCache of a generated app) and DefaultLoaderTimeout. The limit
// is cooperative: the loader must pass the context it receives on to the
// operations it performs (database queries, HTTP calls etc.).
// When several calls share a load, the timeout of the call that started it applies.
func Remember[T any](
	ctx context.Context,
	c Cache,
	key string,
	ttlSeconds int,
	loader func(ctx context.Context) (T, error),
	opts ...RememberOption,
) (T, error) {
	var zero T

	options := rememberOptions{loaderTimeout: DefaultLoaderTimeout}
	if p, ok := c.(LoaderTimeoutProvider); ok {
		if d, configured := p.LoaderTimeout(); configured {
			options.loaderTimeout = d
		}
	}
	for _, opt := range opts {
		opt(&options)
	}

	// 1. Tries to read from the cache. On a Redis error (e.g. timeout),
	// it only logs it and moves on to the loader (fail-open).
	cached, err := GetAs[T](ctx, c, key)
	if err == nil {
		return cached, nil
	}
	if !errors.Is(err, ErrCacheMiss) {
		slog.WarnContext(ctx, "cache get failed, falling back to loader", "key", key, "error", err)
	}

	// 2. Avoids multiple concurrent queries for the same key (cache stampede)
	loadCtx := context.WithoutCancel(ctx)
	ch := sfGroup.DoChan(flightKey[T](c, key), func() (any, error) {
		loaderCtx, cancel := loadCtx, context.CancelFunc(func() {})
		if options.loaderTimeout > 0 {
			loaderCtx, cancel = context.WithTimeout(loadCtx, options.loaderTimeout)
		}
		defer cancel()

		val, err := loader(loaderCtx)
		if err != nil {
			return nil, err
		}

		// 3. Best-effort Set: a failure to write to Redis does not break the request.
		// Uses loadCtx, not loaderCtx, so that a loader that finishes close to the
		// limit can still store the value (Redis has its own timeouts).
		if setErr := c.Set(loadCtx, key, val, ttlSeconds); setErr != nil {
			slog.WarnContext(loadCtx, "cache set failed", "key", key, "error", setErr)
		}

		return val, nil
	})

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		// The flight key includes T, so the value is always a T; the comma-ok
		// form only covers a nil value when T is an interface type.
		val, _ := res.Val.(T)
		return val, nil
	}
}

// GetAs looks the key up in the cache and decodes it directly into type T.
func GetAs[T any](ctx context.Context, c Cache, key string) (T, error) {
	var zero T

	// Fast path: if the driver supports GetBytes (like RedisCache),
	// decodes straight from the Redis bytes into T without losing types.
	if rg, ok := c.(rawGetter); ok {
		raw, err := rg.GetBytes(ctx, key)
		if err != nil {
			return zero, err
		}
		var dest T
		if err := json.Unmarshal(raw, &dest); err != nil {
			return zero, err
		}
		return dest, nil
	}

	// Fallback: for other Cache implementations (e.g. an in-memory mock)
	val, err := c.Get(ctx, key)
	if err != nil {
		return zero, err
	}

	// If the value is already in memory as a T, returns it directly
	if typed, ok := val.(T); ok {
		return typed, nil
	}

	// Otherwise, re-encodes the any value (e.g. map[string]any) into T
	raw, err := json.Marshal(val)
	if err != nil {
		return zero, err
	}
	var dest T
	if err := json.Unmarshal(raw, &dest); err != nil {
		return zero, err
	}
	return dest, nil
}
