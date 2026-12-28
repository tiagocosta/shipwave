package logx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type contextTestSuite struct {
	suite.Suite
	out *bytes.Buffer
	log *slog.Logger
}

func TestContextTestSuite(t *testing.T) {
	suite.Run(t, new(contextTestSuite))
}

func (suite *contextTestSuite) SetupTest() {
	suite.out = &bytes.Buffer{}
	suite.log = New(suite.out, slog.LevelDebug, JSON)
}

// records decodes the records written, without their time.
func (suite *contextTestSuite) records() []map[string]any {
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(suite.out.String()), "\n") {
		var record map[string]any
		suite.Require().NoError(json.Unmarshal([]byte(line), &record), line)
		delete(record, "time")
		records = append(records, record)
	}
	return records
}

func (suite *contextTestSuite) Test_GivenAScope_WhenLogging_ThenTheRecordsCarryItsAttributes() {
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"))

	suite.log.InfoContext(ctx, "order paid", slog.Int("order_id", 7))

	suite.Equal([]map[string]any{
		{"level": "INFO", "msg": "order paid", "order_id": float64(7), "request_id": "r-1"},
	}, suite.records())
}

func (suite *contextTestSuite) Test_GivenNoScope_WhenLogging_ThenTheRecordIsUnchanged() {
	suite.log.InfoContext(context.Background(), "started")
	suite.log.Info("no context")

	suite.Equal([]map[string]any{
		{"level": "INFO", "msg": "started"},
		{"level": "INFO", "msg": "no context"},
	}, suite.records())
}

// The request log is written by a middleware outside the one that knows the
// user: Add on the inner context reaches it.
func (suite *contextTestSuite) Test_GivenAnInnerContext_WhenAdd_ThenTheRecordsOfTheOuterOneCarryIt() {
	outer := NewScope(context.Background(), slog.String("request_id", "r-1"))
	type key struct{}
	inner := context.WithValue(outer, key{}, "auth")

	suite.True(Add(inner, slog.Int("user_id", 42)))
	suite.log.InfoContext(outer, "http request")

	suite.Equal([]map[string]any{
		{"level": "INFO", "msg": "http request", "request_id": "r-1", "user_id": float64(42)},
	}, suite.records())
}

func (suite *contextTestSuite) Test_GivenNoScope_WhenAdd_ThenNothingAndFalse() {
	ctx := context.Background()

	suite.False(Add(ctx, slog.Int("user_id", 42)))
	suite.Nil(Attrs(ctx))
}

func (suite *contextTestSuite) Test_GivenAKeyAlreadyInTheScope_WhenAdd_ThenItIsReplaced() {
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"), slog.Int("user_id", 1))

	Add(ctx, slog.Int("user_id", 2), slog.String("queue", "q"))

	suite.Equal([]slog.Attr{slog.String("request_id", "r-1"), slog.Int("user_id", 2), slog.String("queue", "q")},
		Attrs(ctx))
}

func (suite *contextTestSuite) Test_GivenANestedScope_WhenAdd_ThenTheParentScopeIsUnchanged() {
	parent := NewScope(context.Background(), slog.String("consumer", "c"))

	child := NewScope(parent, slog.String("message_id", "m-1"))
	Add(child, slog.Int("user_id", 3))

	suite.Equal([]slog.Attr{slog.String("consumer", "c")}, Attrs(parent))
	suite.Equal([]slog.Attr{slog.String("consumer", "c"), slog.String("message_id", "m-1"), slog.Int("user_id", 3)},
		Attrs(child), "it starts with the attributes of the parent")
}

func (suite *contextTestSuite) Test_GivenAScope_WhenAttrsIsChanged_ThenTheScopeIsNot() {
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"))

	Attrs(ctx)[0] = slog.String("request_id", "changed")

	suite.Equal("r-1", Attrs(ctx)[0].Value.String())
}

func (suite *contextTestSuite) Test_GivenANilContext_WhenAttrs_ThenNone() {
	var ctx context.Context

	suite.Nil(Attrs(ctx))
}

func (suite *contextTestSuite) Test_GivenALoggerWithAttrsAndAGroup_WhenLogging_ThenTheScopeIsKept() {
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"))

	suite.log.With(slog.String("component", "relay")).InfoContext(ctx, "with")
	suite.log.WithGroup("g").InfoContext(ctx, "group", slog.Int("n", 1))

	suite.Equal([]map[string]any{
		{"level": "INFO", "msg": "with", "component": "relay", "request_id": "r-1"},
		{"level": "INFO", "msg": "group", "g": map[string]any{"n": float64(1), "request_id": "r-1"}},
	}, suite.records())
}

func (suite *contextTestSuite) Test_GivenALevelBelowTheLogger_WhenLogging_ThenItIsLeftOut() {
	log := New(suite.out, slog.LevelWarn, Text)
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"))

	log.InfoContext(ctx, "dropped")
	log.WarnContext(ctx, "kept")

	suite.NotContains(suite.out.String(), "dropped")
	suite.Contains(suite.out.String(), "msg=kept request_id=r-1")
}

// The record is cloned before the scope is added: the caller's record, which
// a handler may keep, is not changed.
func (suite *contextTestSuite) Test_GivenARecord_WhenHandled_ThenTheCallersRecordIsUnchanged() {
	var got slog.Record
	h := NewContextHandler(handlerFunc(func(_ context.Context, r slog.Record) error { got = r; return nil }))
	ctx := NewScope(context.Background(), slog.String("request_id", "r-1"))
	r := slog.NewRecord(got.Time, slog.LevelInfo, "m", 0)

	suite.Require().NoError(h.Handle(ctx, r))

	suite.Equal(0, r.NumAttrs())
	suite.Equal(1, got.NumAttrs())
}

// A record past 5 attributes keeps the rest in a slice its copies share:
// handled twice without the clone, both copies would write to it, which
// slog detects and marks with a "!BUG" attribute.
func (suite *contextTestSuite) Test_GivenARecordWithManyAttributes_WhenHandledTwice_ThenEachCopyHasItsOwn() {
	var got []slog.Record
	h := NewContextHandler(handlerFunc(func(_ context.Context, r slog.Record) error { got = append(got, r); return nil }))
	r := slog.NewRecord(time.Time{}, slog.LevelInfo, "m", 0)
	for i := range 8 {
		r.AddAttrs(slog.Int("a"+strconv.Itoa(i), i))
	}

	suite.Require().NoError(h.Handle(NewScope(context.Background(), slog.String("request_id", "r-1")), r))
	suite.Require().NoError(h.Handle(NewScope(context.Background(), slog.String("request_id", "r-2")), r))

	suite.Equal(8, r.NumAttrs())
	suite.Require().Len(got, 2)
	for i, want := range []string{"r-1", "r-2"} {
		suite.Equal(9, got[i].NumAttrs(), "the 8 and the request id, no \"!BUG\"")
		suite.Equal(want, lastAttr(got[i]).Value.String())
	}
}

// lastAttr is the last attribute of r.
func lastAttr(r slog.Record) slog.Attr {
	var last slog.Attr
	r.Attrs(func(a slog.Attr) bool { last = a; return true })
	return last
}

func (suite *contextTestSuite) Test_GivenConcurrentAdds_WhenLogging_ThenItIsSafe() {
	ctx := NewScope(context.Background())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			Add(ctx, slog.Int("n", i))
			suite.log.InfoContext(ctx, "concurrent")
		})
	}
	wg.Wait()

	suite.Len(suite.records(), 20)
	suite.Len(Attrs(ctx), 1, "one key, replaced")
}

// handlerFunc is a handler of every level that calls itself.
type handlerFunc func(context.Context, slog.Record) error

func (f handlerFunc) Enabled(context.Context, slog.Level) bool        { return true }
func (f handlerFunc) Handle(ctx context.Context, r slog.Record) error { return f(ctx, r) }
func (f handlerFunc) WithAttrs([]slog.Attr) slog.Handler              { return f }
func (f handlerFunc) WithGroup(string) slog.Handler                   { return f }
