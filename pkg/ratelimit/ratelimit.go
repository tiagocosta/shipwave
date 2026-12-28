// Package ratelimit limits how often something happens, such as the requests
// of a client IP to the login, across every instance of the app: the counts
// live in Redis.
//
//	limiter := ratelimit.NewRedis(rdb, "shop")
//	limit, err := ratelimit.ParseLimit("20/1m") // 20 requests a minute
//	result, err := limiter.Allow(ctx, "login:203.0.113.7", limit)
//	if err == nil && !result.Allowed {
//		// answer 429, with Retry-After: result.RetryAfter
//	}
//
// The limit is GCRA (generic cell rate algorithm): Requests spread over
// Period, with bursts of up to Requests. A client that used up its limit gets
// one more request every Period/Requests, rather than all of them at once
// when a fixed window turns, so it cannot send twice the limit around the
// turn of a window.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Limit is how many requests a key may make in a period, such as 20 a
// minute.
type Limit struct {
	Requests int
	Period   time.Duration
}

// ErrInvalidLimit is the error of a limit that is not "<requests>/<period>".
var ErrInvalidLimit = errors.New(`invalid rate limit: want "<requests>/<period>", such as 20/1m, with requests and period above zero`)

// ParseLimit parses a limit written as "<requests>/<period>", the period in
// Go's duration format: "20/1m" is 20 requests a minute, "5/15m" 5 every 15
// minutes.
func ParseLimit(s string) (Limit, error) {
	requests, period, ok := strings.Cut(s, "/")
	if !ok {
		return Limit{}, fmt.Errorf("%w (got %q)", ErrInvalidLimit, s)
	}
	n, err := strconv.Atoi(strings.TrimSpace(requests))
	if err != nil || n <= 0 {
		return Limit{}, fmt.Errorf("%w (got %q)", ErrInvalidLimit, s)
	}
	d, err := time.ParseDuration(strings.TrimSpace(period))
	if err != nil || d <= 0 {
		return Limit{}, fmt.Errorf("%w (got %q)", ErrInvalidLimit, s)
	}
	return Limit{Requests: n, Period: d}, nil
}

// String writes the limit as ParseLimit reads it.
func (l Limit) String() string {
	return fmt.Sprintf("%d/%s", l.Requests, l.Period)
}

// Result is the answer of a Limiter to one request.
type Result struct {
	// Allowed tells whether the request is within the limit. A request that
	// is not does not count.
	Allowed bool
	// Remaining is how many more requests the key may make right away.
	Remaining int
	// RetryAfter is, for a request not allowed, how long until the next one
	// is.
	RetryAfter time.Duration
}

// Limiter counts the requests of each key, such as "login:<client IP>".
type Limiter interface {
	// Allow counts a request of key, if it is within limit, and tells
	// whether it is. Use the same limit for every request of a key.
	Allow(ctx context.Context, key string, limit Limit) (Result, error)
	// Reset forgets the requests of key: its next one has the whole limit.
	Reset(ctx context.Context, key string) error
	// Ping checks that the limiter reaches where it keeps the counts, as a
	// health check does: while it does not, Allow fails.
	Ping(ctx context.Context) error
}
