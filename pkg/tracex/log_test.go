package tracex

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/trace"
)

// captureHandler keeps the attributes of each record it handles, with the
// groups of WithGroup in front of their names.
type captureHandler struct {
	group   string
	records *[][]string
}

func (h captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	var keys []string
	r.Attrs(func(a slog.Attr) bool {
		keys = append(keys, h.group+a.Key+"="+a.Value.String())
		return true
	})
	*h.records = append(*h.records, keys)
	return nil
}

func (h captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h captureHandler) WithGroup(name string) slog.Handler {
	return captureHandler{group: h.group + name + ".", records: h.records}
}

type logHandlerTestSuite struct {
	suite.Suite
	records [][]string
	log     *slog.Logger
}

func TestLogHandlerTestSuite(t *testing.T) {
	suite.Run(t, new(logHandlerTestSuite))
}

func (suite *logHandlerTestSuite) SetupTest() {
	suite.records = nil
	suite.log = slog.New(LogHandler(captureHandler{records: &suite.records}))
}

// spanContext returns ctx with a span of the trace 01... and the span 02...
func spanContext(flags trace.TraceFlags) context.Context {
	return trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: flags,
	}))
}

func (suite *logHandlerTestSuite) Test_GivenASampledSpan_WhenLogged_ThenTheRecordHasItsIds() {
	suite.log.InfoContext(spanContext(trace.FlagsSampled), "order paid", slog.Int("order_id", 3))

	suite.Equal([][]string{{
		"order_id=3",
		"trace_id=01000000000000000000000000000000",
		"span_id=0200000000000000",
	}}, suite.records)
}

func (suite *logHandlerTestSuite) Test_GivenNoSampledSpan_WhenLogged_ThenTheRecordHasNoIds() {
	suite.log.InfoContext(context.Background(), "no span")
	suite.log.InfoContext(spanContext(0), "a trace the collector does not have")

	suite.Equal([][]string{nil, nil}, suite.records)
}

func (suite *logHandlerTestSuite) Test_GivenAGroup_WhenLogged_ThenTheIdsAreInIt() {
	suite.log.WithGroup("job").With(slog.String("ignored", "by the capture")).
		InfoContext(spanContext(trace.FlagsSampled), "ran")

	suite.Equal([][]string{{
		"job.trace_id=01000000000000000000000000000000",
		"job.span_id=0200000000000000",
	}}, suite.records)
}

// A record with more than five attributes shares their storage with its
// copies, with room for more after ten added one by one: the handler must
// clone it before adding the ids, or a record handled twice (by two
// handlers, say) writes over the ids of the first copy.
func (suite *logHandlerTestSuite) Test_GivenARecordHandledTwice_WhenHandled_ThenEachCopyHasTheIdsOnce() {
	handler := LogHandler(captureHandler{records: &suite.records})
	record := slog.Record{Message: "many attrs"}
	for i := range 10 {
		record.AddAttrs(slog.Int(string(rune('a'+i)), i))
	}
	ctx := spanContext(trace.FlagsSampled)

	suite.Require().NoError(handler.Handle(ctx, record))
	suite.Require().NoError(handler.Handle(ctx, record))

	suite.Require().Len(suite.records, 2)
	for _, keys := range suite.records {
		suite.Len(keys, 12, "the ids once, and no !BUG: %v", keys)
	}
	suite.Equal(10, record.NumAttrs(), "the record given is not changed")
}

func (suite *logHandlerTestSuite) Test_GivenALevel_WhenEnabled_ThenTheNextHandlerDecides() {
	handler := LogHandler(slog.NewTextHandler(nil, &slog.HandlerOptions{Level: slog.LevelWarn}))

	suite.False(handler.Enabled(context.Background(), slog.LevelInfo))
	suite.True(handler.Enabled(context.Background(), slog.LevelError))
}
