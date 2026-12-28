package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// gcra keeps, in KEYS[1], the theoretical arrival time (TAT) of the key: when
// its requests would have arrived had they come evenly, one every interval.
// A request is allowed while the TAT it leads to is at most burst (the
// period) ahead of now. Times are microseconds: as integers they fit, exact,
// in the doubles of Lua, and Redis stores them as integers.
//
// ARGV: now, interval (period / requests) and burst (interval * requests).
// It returns {allowed (0 or 1), remaining, retry after}.
var gcra = redis.NewScript(`
local now = tonumber(ARGV[1])
local interval = tonumber(ARGV[2])
local burst = tonumber(ARGV[3])

local tat = tonumber(redis.call("GET", KEYS[1]))
if not tat or tat < now then
	tat = now
end

local new_tat = tat + interval
local diff = now - (new_tat - burst)
if diff < 0 then
	return {0, 0, -diff}
end

-- the key expires when it would be back to a full burst
redis.call("SET", KEYS[1], new_tat, "PX", math.ceil((new_tat - now) / 1000))
return {1, math.floor(diff / interval), 0}
`)

// RedisLimiter is a Limiter that keeps the counts in Redis, shared by every
// instance of the app. Each request is one atomic script run.
type RedisLimiter struct {
	rdb    redis.Cmdable
	prefix string
	now    func() time.Time
}

// RedisOption configures a RedisLimiter.
type RedisOption func(*RedisLimiter)

// WithClock makes the limiter read the time from now, such as a test clock.
// The instances of the app must agree on the time (NTP), as each one sends
// its own.
func WithClock(now func() time.Time) RedisOption {
	return func(l *RedisLimiter) { l.now = now }
}

// NewRedis returns a limiter on rdb. Its keys are "<prefix>:ratelimit:<key>",
// or "ratelimit:<key>" with no prefix, such as the REDIS_PREFIX of the app.
func NewRedis(rdb redis.Cmdable, prefix string, opts ...RedisOption) *RedisLimiter {
	l := &RedisLimiter{rdb: rdb, prefix: prefix, now: time.Now}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

func (l *RedisLimiter) redisKey(key string) string {
	if l.prefix == "" {
		return "ratelimit:" + key
	}
	return l.prefix + ":ratelimit:" + key
}

// Allow implements Limiter.
func (l *RedisLimiter) Allow(ctx context.Context, key string, limit Limit) (Result, error) {
	if limit.Requests <= 0 || limit.Period <= 0 {
		return Result{}, fmt.Errorf("%w (got %s)", ErrInvalidLimit, limit)
	}
	interval := limit.Period.Microseconds() / int64(limit.Requests)
	if interval <= 0 {
		return Result{}, fmt.Errorf("%w: %s is more than one request a microsecond", ErrInvalidLimit, limit)
	}

	values, err := gcra.Run(ctx, l.rdb, []string{l.redisKey(key)},
		l.now().UnixMicro(), interval, interval*int64(limit.Requests)).Int64Slice()
	if err != nil {
		return Result{}, fmt.Errorf("rate limit %s: %w", key, err)
	}
	if len(values) != 3 {
		return Result{}, fmt.Errorf("rate limit %s: unexpected answer %v", key, values)
	}

	return Result{
		Allowed:    values[0] == 1,
		Remaining:  int(values[1]),
		RetryAfter: time.Duration(values[2]) * time.Microsecond,
	}, nil
}

// Ping implements Limiter: it pings Redis.
func (l *RedisLimiter) Ping(ctx context.Context) error {
	if err := l.rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("rate limit: %w", err)
	}
	return nil
}

// Reset implements Limiter.
func (l *RedisLimiter) Reset(ctx context.Context, key string) error {
	if err := l.rdb.Del(ctx, l.redisKey(key)).Err(); err != nil {
		return fmt.Errorf("rate limit %s: %w", key, err)
	}
	return nil
}
