package metricx

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// DBOperationDuration is the instrument of the duration of the commands of
// Redis, as the semantic conventions name it.
const DBOperationDuration = "db.client.operation.duration"

// operationBuckets are the bucket boundaries, in seconds, the semantic
// conventions advise for db.client.operation.duration.
var operationBuckets = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}

// Redis measures rdb:
//
//   - the duration of each command (DBOperationDuration, a histogram in
//     seconds), by its name (db.operation.name: get, set, evalsha...; a
//     pipeline is "pipeline"), and error.type when it fails. A miss
//     (redis.Nil) is not an error. Its keys and values are never measured.
//     The commands that set up a new connection (hello, client setinfo...)
//     are not measured: they are not the app's work;
//   - its pool, called by its address (db.client.connection.pool.name), each
//     time the metrics are collected: the connections, by state (used or
//     idle), the most it may open (PoolSize), the waits for a connection and
//     their duration, the requests waiting for one
//     (DBConnectionPendingRequests) and the waits that timed out
//     (DBConnectionTimeouts).
func Redis(rdb *redis.Client, provider metric.MeterProvider) error {
	meter := provider.Meter(scope)
	duration, err := meter.Float64Histogram(DBOperationDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Duration of database client operations."),
		metric.WithExplicitBucketBoundaries(operationBuckets...))
	if err != nil {
		return err
	}
	if err := redisPool(meter, rdb); err != nil {
		return err
	}
	rdb.AddHook(redisHook{duration: duration})
	return nil
}

func redisPool(meter metric.Meter, rdb *redis.Client) error {
	instruments, err := newPoolInstruments(meter)
	if err != nil {
		return err
	}
	pending, err := meter.Int64ObservableUpDownCounter(DBConnectionPendingRequests,
		metric.WithUnit("{request}"),
		metric.WithDescription("The number of current pending requests for an open connection."))
	if err != nil {
		return err
	}
	timeouts, err := meter.Int64ObservableCounter(DBConnectionTimeouts,
		metric.WithUnit("{timeout}"),
		metric.WithDescription("The number of connection timeouts that have occurred trying to obtain a connection from the pool."))
	if err != nil {
		return err
	}

	attrs := newPoolAttrs(rdb.Options().Addr)
	maxOpen := int64(rdb.Options().PoolSize)
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		stats := rdb.PoolStats()
		o.ObserveInt64(instruments.count, int64(stats.TotalConns)-int64(stats.IdleConns), attrs.used)
		o.ObserveInt64(instruments.count, int64(stats.IdleConns), attrs.idle)
		o.ObserveInt64(instruments.maxOpen, maxOpen, attrs.pool)
		o.ObserveInt64(instruments.waits, int64(stats.WaitCount), attrs.pool)
		o.ObserveFloat64(instruments.waited, time.Duration(stats.WaitDurationNs).Seconds(), attrs.pool)
		o.ObserveInt64(pending, int64(stats.PendingRequests), attrs.pool)
		o.ObserveInt64(timeouts, int64(stats.Timeouts), attrs.pool)
		return nil
	}, instruments.count, instruments.maxOpen, instruments.waits, instruments.waited, pending, timeouts)
	return err
}

// redisHook measures the commands and the pipelines.
type redisHook struct {
	duration metric.Float64Histogram
}

var redisSystem = attribute.String("db.system.name", "redis")

func (h redisHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h redisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if setupCommand(cmd) {
			return next(ctx, cmd)
		}
		start := time.Now()
		err := next(ctx, cmd)
		h.record(ctx, start, cmd.Name(), err) // go-redis names it in lower case
		return err
	}
}

func (h redisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if slices.ContainsFunc(cmds, setupCommand) {
			return next(ctx, cmds)
		}
		start := time.Now()
		err := next(ctx, cmds)
		h.record(ctx, start, "pipeline", err)
		return err
	}
}

func (h redisHook) record(ctx context.Context, start time.Time, operation string, err error) {
	attrs := []attribute.KeyValue{redisSystem, attribute.String("db.operation.name", operation)}
	if err != nil && !errors.Is(err, redis.Nil) {
		attrs = append(attrs, attribute.String("error.type", errorType(err)))
	}
	h.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attrs...))
}

// errorType is the error.type of a failed command: a few kinds, never the
// message, which may quote a key.
func errorType(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.As(err, &netErr):
		return "network"
	case errors.Is(err, redis.ErrClosed):
		return "closed"
	}
	if _, ok := errors.AsType[redis.Error](err); ok {
		return "redis"
	}
	return "other"
}

// setupCommand tells the commands go-redis sends on a new connection.
func setupCommand(cmd redis.Cmder) bool {
	switch strings.ToLower(cmd.Name()) {
	case "hello", "auth", "client", "select", "readonly":
		return true
	}
	return false
}
