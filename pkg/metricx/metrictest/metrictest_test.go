package metrictest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type metrictestTestSuite struct {
	suite.Suite
}

func TestMetrictestTestSuite(t *testing.T) {
	suite.Run(t, new(metrictestTestSuite))
}

func (suite *metrictestTestSuite) Test_GivenAHistogram_WhenRecorded_ThenItsPointsHaveTheirAttributes() {
	provider, recorder := New(suite.T())
	histogram, err := provider.Meter("test").Float64Histogram("orders.amount", metric.WithExplicitBucketBoundaries(10, 100))
	suite.Require().NoError(err)

	histogram.Record(context.Background(), 5, metric.WithAttributes(attribute.String("currency", "BRL"), attribute.Int("items", 2)))
	histogram.Record(context.Background(), 50, metric.WithAttributes(attribute.String("currency", "BRL"), attribute.Int("items", 2)))

	suite.Equal([]HistogramPoint{{
		Attrs:  map[string]any{"currency": "BRL", "items": int64(2)},
		Count:  2,
		Sum:    55,
		Bounds: []float64{10, 100},
	}}, recorder.Histogram("orders.amount"))
}

func (suite *metrictestTestSuite) Test_GivenACounter_WhenAdded_ThenItsSumIsByAttributes() {
	provider, recorder := New(suite.T())
	counter, err := provider.Meter("test").Int64Counter("orders.created")
	suite.Require().NoError(err)

	counter.Add(context.Background(), 2, metric.WithAttributes(attribute.String("channel", "web")))
	counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String("channel", "web")))

	suite.Equal([]SumPoint{{Attrs: map[string]any{"channel": "web"}, Value: 3}}, recorder.Sum("orders.created"))
}

func (suite *metrictestTestSuite) Test_GivenNothingMeasured_WhenRead_ThenNoPoints() {
	_, recorder := New(suite.T())

	suite.Nil(recorder.Histogram("orders.amount"))
	suite.Nil(recorder.Sum("orders.created"))
	suite.Contains(recorder.Metrics(), "go.goroutine.count", "the runtime of the provider")
}

func (suite *metrictestTestSuite) Test_GivenAFloatCounter_WhenAdded_ThenItsSumIsByAttributes() {
	provider, recorder := New(suite.T())
	counter, err := provider.Meter("test").Float64Counter("orders.revenue")
	suite.Require().NoError(err)

	counter.Add(context.Background(), 1.5, metric.WithAttributes(attribute.String("currency", "BRL")))
	counter.Add(context.Background(), 2, metric.WithAttributes(attribute.String("currency", "BRL")))

	suite.Equal([]FloatSumPoint{{Attrs: map[string]any{"currency": "BRL"}, Value: 3.5}}, recorder.FloatSum("orders.revenue"))
	suite.Empty(recorder.FloatSum("orders.refunds"))
}

func (suite *metrictestTestSuite) Test_GivenGauges_WhenObserved_ThenTheirLastValuesAreRead() {
	provider, recorder := New(suite.T())
	meter := provider.Meter("test")
	queued, err := meter.Int64ObservableGauge("jobs.queued")
	suite.Require().NoError(err)
	load, err := meter.Float64ObservableGauge("cpu.load")
	suite.Require().NoError(err)
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(queued, 4, metric.WithAttributes(attribute.String("queue", "mail")))
		o.ObserveFloat64(load, 0.75)
		return nil
	}, queued, load)
	suite.Require().NoError(err)

	suite.Equal([]GaugePoint{{Attrs: map[string]any{"queue": "mail"}, Value: 4}}, recorder.Gauge("jobs.queued"))
	suite.Equal([]FloatGaugePoint{{Attrs: map[string]any{}, Value: 0.75}}, recorder.FloatGauge("cpu.load"))
	suite.Empty(recorder.Gauge("jobs.done"))
	suite.Empty(recorder.FloatGauge("cpu.idle"))
}
