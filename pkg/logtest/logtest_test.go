package logtest

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

type logtestTestSuite struct {
	suite.Suite
}

func TestLogtestTestSuite(t *testing.T) {
	suite.Run(t, new(logtestTestSuite))
}

func (suite *logtestTestSuite) Test_GivenARecord_WhenLogged_ThenItsLevelMessageAndAttrs() {
	logger, logs := New()
	failure := errors.New("boom")

	logger.Error("payment failed", "order_id", 7, "error", failure, "took", time.Second)

	records := logs.Records()
	suite.Require().Len(records, 1)
	suite.Equal(slog.LevelError, records[0].Level)
	suite.Equal("payment failed", records[0].Message)
	suite.Equal(map[string]any{"order_id": int64(7), "error": failure, "took": time.Second}, records[0].Attrs)
}

func (suite *logtestTestSuite) Test_GivenEveryLevel_WhenLogged_ThenEachIsRecorded() {
	logger, logs := New()

	logger.Debug("d")
	logger.Info("i")
	logger.Warn("w")
	logger.Error("e")

	suite.Equal([]string{"d", "i", "w", "e"}, logs.Messages())
	var levels []slog.Level
	for _, record := range logs.Records() {
		levels = append(levels, record.Level)
	}
	suite.Equal([]slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError}, levels)
}

func (suite *logtestTestSuite) Test_GivenAttrsAndGroups_WhenLogged_ThenTheyAreFlattened() {
	logger, logs := New()

	logger.With("app", "shop").WithGroup("req").With("id", "r1").Info("done",
		"status", 200, slog.Group("user", "id", 7), slog.Attr{})

	record, ok := logs.Find("done")
	suite.Require().True(ok)
	suite.Equal(map[string]any{
		"app":         "shop",
		"req.id":      "r1",
		"req.status":  int64(200),
		"req.user.id": int64(7),
	}, record.Attrs)
}

func (suite *logtestTestSuite) Test_GivenAnEmptyGroupName_WhenWithGroup_ThenNoGroup() {
	logger, logs := New()

	logger.WithGroup("").Info("done", "status", 200)

	record, _ := logs.Find("done")
	suite.Equal(map[string]any{"status": int64(200)}, record.Attrs)
}

func (suite *logtestTestSuite) Test_GivenALogValuer_WhenLogged_ThenItsValue() {
	logger, logs := New()

	logger.Info("done", "secret", redacted{})

	record, _ := logs.Find("done")
	suite.Equal("***", record.Attrs["secret"])
}

type redacted struct{}

func (redacted) LogValue() slog.Value { return slog.StringValue("***") }

func (suite *logtestTestSuite) Test_GivenNoRecord_WhenFind_ThenNotFound() {
	logger, logs := New()
	logger.Info("other")

	_, ok := logs.Find("missing")

	suite.False(ok)
}

func (suite *logtestTestSuite) Test_GivenAContextWithAScope_WhenLogging_ThenTheRecordHasItsAttributes() {
	logger, logs := New()
	ctx := logx.NewScope(context.Background(), slog.String("request_id", "r-1"))
	logx.Add(ctx, slog.Int("user_id", 7))

	logger.InfoContext(ctx, "done", slog.Bool("ok", true))

	record, _ := logs.Find("done")
	suite.Equal(map[string]any{"ok": true, "request_id": "r-1", "user_id": int64(7)}, record.Attrs)
}

func (suite *logtestTestSuite) Test_GivenRepeatedMessages_WhenCount_ThenHowManyHaveIt() {
	logger, logs := New()
	logger.Info("retry")
	logger.Warn("other")
	logger.Error("retry")

	suite.Equal(2, logs.Count("retry"))
	suite.Equal(1, logs.Count("other"))
	suite.Zero(logs.Count("missing"))
}

func (suite *logtestTestSuite) Test_GivenRecords_WhenReset_ThenNone() {
	logger, logs := New()
	logger.Info("before")

	logs.Reset()
	logger.Info("after")

	suite.Equal([]string{"after"}, logs.Messages())
}

func (suite *logtestTestSuite) Test_GivenConcurrentLoggers_WhenLogged_ThenEveryRecordIsKept() {
	logger, logs := New()

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { logger.Info("concurrent") })
	}
	wg.Wait()

	suite.Len(logs.Records(), 50)
}

func (suite *logtestTestSuite) Test_GivenTheRecords_WhenChanged_ThenTheRecorderKeepsItsOwn() {
	logger, logs := New()
	logger.Info("kept")

	logs.Records()[0] = Record{Message: "changed"}

	suite.Equal([]string{"kept"}, logs.Messages())
}
