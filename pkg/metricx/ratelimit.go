package metricx

import (
	"context"

	"github.com/tiagocosta/shipwave/pkg/ratelimit"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// RateLimitRequests is the instrument of the requests a rate limit counted.
const RateLimitRequests = "ratelimit.requests"

// The outcomes of a request a rate limit counted (ratelimit.outcome).
const (
	// LimitAllowed is a request within the limit.
	LimitAllowed = "allowed"
	// LimitRejected is a request past the limit, refused.
	LimitRejected = "rejected"
	// LimitFailed is a request the limiter could not count, such as with
	// Redis down: the apps of shipwave let it go on, unlimited (fail open).
	LimitFailed = "failed"
)

// RateLimiter returns limiter, its requests counted (RateLimitRequests) by
// the limit called name, such as "login" (ratelimit.limit), and by outcome:
// LimitAllowed, LimitRejected or LimitFailed (ratelimit.outcome). Rejections
// that grow tell a client hammering a route, or a limit too low; failures,
// that the limits are off while the limiter is down. A nil limiter (the
// rate limit turned off) stays nil.
func RateLimiter(limiter ratelimit.Limiter, name string, provider metric.MeterProvider) ratelimit.Limiter {
	if limiter == nil {
		return nil
	}
	requests, err := provider.Meter(scope).Int64Counter(RateLimitRequests,
		metric.WithUnit("{request}"),
		metric.WithDescription("Requests counted by a rate limit, by outcome: allowed, rejected or failed (the limiter failed, and the request went on unlimited)."))
	if err != nil {
		otel.Handle(err)
	}
	outcome := func(o string) metric.AddOption {
		return metric.WithAttributeSet(attribute.NewSet(
			attribute.String("ratelimit.limit", name), attribute.String("ratelimit.outcome", o)))
	}
	return &measuredLimiter{
		Limiter:  limiter,
		requests: requests,
		allowed:  outcome(LimitAllowed),
		rejected: outcome(LimitRejected),
		failed:   outcome(LimitFailed),
	}
}

type measuredLimiter struct {
	ratelimit.Limiter
	requests                  metric.Int64Counter
	allowed, rejected, failed metric.AddOption
}

func (l *measuredLimiter) Allow(ctx context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error) {
	result, err := l.Limiter.Allow(ctx, key, limit)
	switch {
	case err != nil:
		l.requests.Add(ctx, 1, l.failed)
	case !result.Allowed:
		l.requests.Add(ctx, 1, l.rejected)
	default:
		l.requests.Add(ctx, 1, l.allowed)
	}
	return result, err
}
