package metricx

import (
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// The instruments of a pool of connections, the database's (DBPool) or
// Redis's (Redis), by pool (db.client.connection.pool.name). The semantic
// conventions name the count, the max, the pending requests and the
// timeouts; the waits, their duration and the closings are what the pools
// count, which they do not name.
const (
	DBConnectionCount           = "db.client.connection.count"
	DBConnectionMax             = "db.client.connection.max"
	DBConnectionWaits           = "db.client.connection.waits"
	DBConnectionWaitDuration    = "db.client.connection.wait.duration"
	DBConnectionClosed          = "db.client.connection.closed"
	DBConnectionPendingRequests = "db.client.connection.pending_requests"
	DBConnectionTimeouts        = "db.client.connection.timeouts"
)

// poolInstruments are the instruments both pools have.
type poolInstruments struct {
	count, maxOpen metric.Int64ObservableUpDownCounter
	waits          metric.Int64ObservableCounter
	waited         metric.Float64ObservableCounter
}

func newPoolInstruments(meter metric.Meter) (poolInstruments, error) {
	var p poolInstruments
	var err error
	if p.count, err = meter.Int64ObservableUpDownCounter(DBConnectionCount,
		metric.WithUnit("{connection}"),
		metric.WithDescription("The number of connections that are currently in state described by the state attribute.")); err != nil {
		return p, err
	}
	if p.maxOpen, err = meter.Int64ObservableUpDownCounter(DBConnectionMax,
		metric.WithUnit("{connection}"),
		metric.WithDescription("The maximum number of open connections allowed; 0 is no limit.")); err != nil {
		return p, err
	}
	if p.waits, err = meter.Int64ObservableCounter(DBConnectionWaits,
		metric.WithUnit("{wait}"),
		metric.WithDescription("The number of times a connection was waited for, all of them in use.")); err != nil {
		return p, err
	}
	p.waited, err = meter.Float64ObservableCounter(DBConnectionWaitDuration,
		metric.WithUnit("s"),
		metric.WithDescription("The total time spent waiting for a connection."))
	return p, err
}

// poolAttrs are the attribute sets of the measures of the pool called name.
type poolAttrs struct {
	pool, used, idle metric.MeasurementOption
	name             attribute.KeyValue
}

func newPoolAttrs(name string) poolAttrs {
	a := poolAttrs{name: attribute.String("db.client.connection.pool.name", name)}
	a.pool = a.with()
	a.used = a.with(attribute.String("db.client.connection.state", "used"))
	a.idle = a.with(attribute.String("db.client.connection.state", "idle"))
	return a
}

// with returns the set of the pool's attribute and kv.
func (a poolAttrs) with(kv ...attribute.KeyValue) metric.MeasurementOption {
	return metric.WithAttributeSet(attribute.NewSet(append(kv, a.name)...))
}
