package metricx_test

import (
	"testing"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// isMonotonic tells whether the int64 sum called name only grows.
func isMonotonic(t *testing.T, metrics map[string]metricdata.Metrics, name string) bool {
	t.Helper()
	data, ok := metrics[name].Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s is a %T, not an int64 sum", name, metrics[name].Data)
	}
	return data.IsMonotonic
}
