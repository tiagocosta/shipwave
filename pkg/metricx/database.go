package metricx

import (
	"context"
	"database/sql"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// PoolStats is what DBPool reads: a *sql.DB.
type PoolStats interface {
	Stats() sql.DBStats
}

// DBPool measures the pool of db, called name (such as the database's name),
// each time the metrics are collected:
//
//   - DBConnectionCount, the connections open, by state: used or idle;
//   - DBConnectionMax, the most connections it may open (0: no limit);
//   - DBConnectionWaits and DBConnectionWaitDuration, how many times a query
//     waited for a connection, all of them used, and for how long in all
//     (seconds);
//   - DBConnectionClosed, the connections closed by the pool settings, by
//     reason: max_idle, max_idle_time or max_lifetime.
//
// Waits that keep growing tell the pool is too small for the load
// (DATABASE_MAX_OPEN_CONNS); the closings for max_idle, that its idle
// connections are too few (DATABASE_MAX_IDLE_CONNS), so it keeps opening
// new ones.
func DBPool(provider metric.MeterProvider, name string, db PoolStats) error {
	meter := provider.Meter(scope)
	instruments, err := newPoolInstruments(meter)
	if err != nil {
		return err
	}
	closed, err := meter.Int64ObservableCounter(DBConnectionClosed,
		metric.WithUnit("{connection}"),
		metric.WithDescription("The number of connections closed by the pool settings, by reason."))
	if err != nil {
		return err
	}

	attrs := newPoolAttrs(name)
	reason := func(r string) metric.MeasurementOption { return attrs.with(attribute.String("reason", r)) }
	maxIdle, maxIdleTime, maxLifetime := reason("max_idle"), reason("max_idle_time"), reason("max_lifetime")
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		stats := db.Stats()
		o.ObserveInt64(instruments.count, int64(stats.InUse), attrs.used)
		o.ObserveInt64(instruments.count, int64(stats.Idle), attrs.idle)
		o.ObserveInt64(instruments.maxOpen, int64(stats.MaxOpenConnections), attrs.pool)
		o.ObserveInt64(instruments.waits, stats.WaitCount, attrs.pool)
		o.ObserveFloat64(instruments.waited, stats.WaitDuration.Seconds(), attrs.pool)
		o.ObserveInt64(closed, stats.MaxIdleClosed, maxIdle)
		o.ObserveInt64(closed, stats.MaxIdleTimeClosed, maxIdleTime)
		o.ObserveInt64(closed, stats.MaxLifetimeClosed, maxLifetime)
		return nil
	}, instruments.count, instruments.maxOpen, instruments.waits, instruments.waited, closed)
	return err
}
