// Package metrictest records what is measured with a metricx.Provider, for
// tests: each point of each instrument with its attributes, so a test checks
// what was measured, and with which labels, without an exporter.
//
//	metrics, recorder := metrictest.New(t)
//	handler := metricx.HTTP(metrics)(router)
//	handler.ServeHTTP(rec, req)
//	points := recorder.Histogram("http.server.request.duration")
//	// points[0].Attrs["http.route"] == "/users/{id}", points[0].Count == 1
package metrictest

import (
	"context"
	"testing"

	"github.com/tiagocosta/shipwave/pkg/metricx"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Recorder collects the metrics of the provider New made, at each call.
type Recorder struct {
	t      testing.TB
	reader *sdkmetric.ManualReader
}

// HistogramPoint is the point of a histogram for one set of attributes: how
// many values it got, their sum and the boundaries of its buckets.
type HistogramPoint struct {
	Attrs  map[string]any
	Count  uint64
	Sum    float64
	Bounds []float64
}

// SumPoint is the value of a counter or an up-down counter for one set of
// attributes.
type SumPoint struct {
	Attrs map[string]any
	Value int64
}

// New returns a provider of the service "test", stopped at the end of the
// test, and the Recorder of what it measures.
func New(t testing.TB) (*metricx.Provider, *Recorder) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider, err := metricx.NewWithReader(metricx.Settings{ServiceName: "test"}, reader)
	if err != nil {
		t.Fatalf("metrictest: %v", err)
	}
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	return provider, &Recorder{t: t, reader: reader}
}

// Metrics returns the instruments measured so far, by name.
func (r *Recorder) Metrics() map[string]metricdata.Metrics {
	r.t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.reader.Collect(context.Background(), &rm); err != nil {
		r.t.Fatalf("metrictest: collect: %v", err)
	}
	metrics := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metrics[m.Name] = m
		}
	}
	return metrics
}

// Histogram returns the points of the float64 histogram called name; none
// when it measured nothing.
func (r *Recorder) Histogram(name string) []HistogramPoint {
	r.t.Helper()
	m, ok := r.Metrics()[name]
	if !ok {
		return nil
	}
	data, ok := m.Data.(metricdata.Histogram[float64])
	if !ok {
		r.t.Fatalf("metrictest: %s is a %T, not a float64 histogram", name, m.Data)
	}
	points := make([]HistogramPoint, 0, len(data.DataPoints))
	for _, p := range data.DataPoints {
		points = append(points, HistogramPoint{Attrs: Attrs(p.Attributes), Count: p.Count, Sum: p.Sum, Bounds: p.Bounds})
	}
	return points
}

// Sum returns the points of the int64 counter or up-down counter called
// name; none when it measured nothing.
func (r *Recorder) Sum(name string) []SumPoint {
	r.t.Helper()
	m, ok := r.Metrics()[name]
	if !ok {
		return nil
	}
	data, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		r.t.Fatalf("metrictest: %s is a %T, not an int64 sum", name, m.Data)
	}
	points := make([]SumPoint, 0, len(data.DataPoints))
	for _, p := range data.DataPoints {
		points = append(points, SumPoint{Attrs: Attrs(p.Attributes), Value: p.Value})
	}
	return points
}

// FloatSumPoint is a point of a float64 counter or up-down counter.
type FloatSumPoint struct {
	Attrs map[string]any
	Value float64
}

// FloatSum returns the points of the float64 counter or up-down counter
// called name; none when it measured nothing.
func (r *Recorder) FloatSum(name string) []FloatSumPoint {
	r.t.Helper()
	m, ok := r.Metrics()[name]
	if !ok {
		return nil
	}
	data, ok := m.Data.(metricdata.Sum[float64])
	if !ok {
		r.t.Fatalf("metrictest: %s is a %T, not a float64 sum", name, m.Data)
	}
	points := make([]FloatSumPoint, 0, len(data.DataPoints))
	for _, p := range data.DataPoints {
		points = append(points, FloatSumPoint{Attrs: Attrs(p.Attributes), Value: p.Value})
	}
	return points
}

// GaugePoint is a point of an int64 gauge.
type GaugePoint struct {
	Attrs map[string]any
	Value int64
}

// Gauge returns the points of the int64 gauge called name; none when it
// measured nothing.
func (r *Recorder) Gauge(name string) []GaugePoint {
	r.t.Helper()
	m, ok := r.Metrics()[name]
	if !ok {
		return nil
	}
	data, ok := m.Data.(metricdata.Gauge[int64])
	if !ok {
		r.t.Fatalf("metrictest: %s is a %T, not an int64 gauge", name, m.Data)
	}
	points := make([]GaugePoint, 0, len(data.DataPoints))
	for _, p := range data.DataPoints {
		points = append(points, GaugePoint{Attrs: Attrs(p.Attributes), Value: p.Value})
	}
	return points
}

// FloatGaugePoint is a point of a float64 gauge.
type FloatGaugePoint struct {
	Attrs map[string]any
	Value float64
}

// FloatGauge returns the points of the float64 gauge called name; none when
// it measured nothing.
func (r *Recorder) FloatGauge(name string) []FloatGaugePoint {
	r.t.Helper()
	m, ok := r.Metrics()[name]
	if !ok {
		return nil
	}
	data, ok := m.Data.(metricdata.Gauge[float64])
	if !ok {
		r.t.Fatalf("metrictest: %s is a %T, not a float64 gauge", name, m.Data)
	}
	points := make([]FloatGaugePoint, 0, len(data.DataPoints))
	for _, p := range data.DataPoints {
		points = append(points, FloatGaugePoint{Attrs: Attrs(p.Attributes), Value: p.Value})
	}
	return points
}

// Attrs returns set as a map: a string attribute is a string, an int one an
// int64.
func Attrs(set attribute.Set) map[string]any {
	out := map[string]any{}
	for _, kv := range set.ToSlice() {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}
	return out
}
