package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisCache struct {
	rdb    *redis.Client
	prefix string

	loaderTimeout           time.Duration
	loaderTimeoutConfigured bool
}

// RedisCacheOption configures a RedisCache created by NewRedisCache.
type RedisCacheOption func(*RedisCache)

// WithDefaultLoaderTimeout sets the default timeout of the Remember loaders
// that use this cache. With d <= 0 the loaders run without a time limit.
func WithDefaultLoaderTimeout(d time.Duration) RedisCacheOption {
	return func(c *RedisCache) {
		c.loaderTimeout = d
		c.loaderTimeoutConfigured = true
	}
}

// NewRedisCache returns a cache on rdb, its keys under prefix. The cache does
// not own rdb, which the app may share with others (such as a rate limiter):
// whoever created it closes it.
func NewRedisCache(rdb *redis.Client, prefix string, opts ...RedisCacheOption) *RedisCache {
	c := &RedisCache{
		rdb:    rdb,
		prefix: prefix,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// LoaderTimeout implements LoaderTimeoutProvider.
func (c *RedisCache) LoaderTimeout() (time.Duration, bool) {
	return c.loaderTimeout, c.loaderTimeoutConfigured
}

func (c *RedisCache) prefixedKey(key string) string {
	if c.prefix == "" {
		return key
	}
	return fmt.Sprintf("%s:%s", c.prefix, key)
}

func (c *RedisCache) Has(ctx context.Context, key string) (bool, error) {
	count, err := c.rdb.Exists(ctx, c.prefixedKey(key)).Result()
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (c *RedisCache) Get(ctx context.Context, key string) (any, error) {
	raw, err := c.GetBytes(ctx, key)
	if err != nil {
		return nil, err
	}

	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return value, nil
}

// Set stores the value encoded as JSON.
// args[0], when given and > 0, sets the TTL in seconds.
func (c *RedisCache) Set(ctx context.Context, key string, value any, args ...int) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}

	var ttl time.Duration
	if len(args) > 0 && args[0] > 0 {
		ttl = time.Duration(args[0]) * time.Second
	}

	return c.rdb.Set(ctx, c.prefixedKey(key), payload, ttl).Err()
}

func (c *RedisCache) Forget(ctx context.Context, key string) error {
	return c.rdb.Del(ctx, c.prefixedKey(key)).Err()
}

// EmptyByMatch removes the keys that match the pattern (e.g. "users:*") within the prefix.
func (c *RedisCache) EmptyByMatch(ctx context.Context, pattern string) error {
	match := c.prefixedKey(pattern)
	iter := c.rdb.Scan(ctx, 0, match, 100).Iterator()

	var batch []string
	for key := range iter.Vals(ctx) {
		batch = append(batch, key)
		if len(batch) >= 100 {
			if err := c.rdb.Unlink(ctx, batch...).Err(); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if err := iter.Err(); err != nil {
		return err
	}
	if len(batch) > 0 {
		return c.rdb.Unlink(ctx, batch...).Err()
	}
	return nil
}

// Empty removes all the keys of the current prefix (or the whole DB if prefix is empty).
func (c *RedisCache) Empty(ctx context.Context) error {
	if c.prefix == "" {
		return c.rdb.FlushDBAsync(ctx).Err()
	}
	return c.EmptyByMatch(ctx, "*")
}

func (c *RedisCache) GetBytes(ctx context.Context, key string) ([]byte, error) {
	raw, err := c.rdb.Get(ctx, c.prefixedKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrCacheMiss
	}
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// Ping checks the connection to Redis (useful for /health or /ready
// endpoints). It returns an error, instead of panicking, on a nil *RedisCache (no cache configured) or a nil client.
func (c *RedisCache) Ping(ctx context.Context) error {
	if c == nil || c.rdb == nil {
		return errors.New("cache: redis client is nil")
	}
	return c.rdb.Ping(ctx).Err()
}
