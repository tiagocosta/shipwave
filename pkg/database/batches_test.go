package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type batchesTestSuite struct {
	suite.Suite
}

func TestBatchesTestSuite(t *testing.T) {
	suite.Run(t, new(batchesTestSuite))
}

// table is a table of rows, deleted a batch at a time.
type table struct {
	rows  int
	calls []int
	// fail fails the call of this number (from 1) with err.
	fail int
	err  error
	// deadlines has the time left to the deadline of each call, or zero when
	// it had none.
	deadlines []time.Duration
}

func (t *table) deleteBatch(ctx context.Context, limit int) (int64, error) {
	t.calls = append(t.calls, limit)
	var left time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		left = time.Until(deadline)
	}
	t.deadlines = append(t.deadlines, left)
	if len(t.calls) == t.fail {
		return 0, t.err
	}
	deleted := min(limit, t.rows)
	t.rows -= deleted
	return int64(deleted), nil
}

func (suite *batchesTestSuite) Test_GivenMoreRowsThanABatch_WhenDeleteInBatches_ThenItDeletesBatchesUntilOneIsShort() {
	rows := &table{rows: 25}

	deleted, err := DeleteInBatches(context.Background(), 10, time.Second, rows.deleteBatch)

	suite.Require().NoError(err)
	suite.Equal(int64(25), deleted)
	suite.Equal([]int{10, 10, 10}, rows.calls)
	suite.Zero(rows.rows)
}

func (suite *batchesTestSuite) Test_GivenRowsOfExactlyBatches_WhenDeleteInBatches_ThenAnEmptyBatchEndsIt() {
	rows := &table{rows: 20}

	deleted, err := DeleteInBatches(context.Background(), 10, time.Second, rows.deleteBatch)

	suite.Require().NoError(err)
	suite.Equal(int64(20), deleted)
	suite.Equal([]int{10, 10, 10}, rows.calls)
}

func (suite *batchesTestSuite) Test_GivenNoRows_WhenDeleteInBatches_ThenOneBatchDeletesNothing() {
	rows := &table{}

	deleted, err := DeleteInBatches(context.Background(), 10, time.Second, rows.deleteBatch)

	suite.Require().NoError(err)
	suite.Zero(deleted)
	suite.Equal([]int{10}, rows.calls)
}

func (suite *batchesTestSuite) Test_GivenABatchFails_WhenDeleteInBatches_ThenItStopsAndCountsTheBatchesBefore() {
	cause := errors.New("connection refused")
	rows := &table{rows: 50, fail: 3, err: cause}

	deleted, err := DeleteInBatches(context.Background(), 10, time.Second, rows.deleteBatch)

	suite.ErrorIs(err, cause)
	suite.Equal(int64(20), deleted)
	suite.Len(rows.calls, 3)
	suite.Equal(30, rows.rows)
}

func (suite *batchesTestSuite) Test_GivenATimeout_WhenDeleteInBatches_ThenEachBatchHasItsOwn() {
	rows := &table{rows: 25}

	_, err := DeleteInBatches(context.Background(), 10, time.Second, rows.deleteBatch)

	suite.Require().NoError(err)
	suite.Require().Len(rows.deadlines, 3)
	for i, left := range rows.deadlines {
		suite.InDelta(time.Second, left, float64(100*time.Millisecond), "batch %d", i)
	}
}

func (suite *batchesTestSuite) Test_GivenNoTimeout_WhenDeleteInBatches_ThenTheBatchesHaveOnlyTheDeadlineOfCtx() {
	for _, timeout := range []time.Duration{0, -time.Second} {
		rows := &table{rows: 5}

		_, err := DeleteInBatches(context.Background(), 10, timeout, rows.deleteBatch)

		suite.Require().NoError(err)
		suite.Equal([]time.Duration{0}, rows.deadlines, "timeout %s", timeout)
	}
}

func (suite *batchesTestSuite) Test_GivenASizeBelowOne_WhenDeleteInBatches_ThenTheBatchesHaveOneRow() {
	for _, size := range []int{0, -3} {
		rows := &table{rows: 2}

		deleted, err := DeleteInBatches(context.Background(), size, time.Second, rows.deleteBatch)

		suite.Require().NoError(err)
		suite.Equal(int64(2), deleted)
		suite.Equal([]int{1, 1, 1}, rows.calls, "size %d", size)
	}
}

func (suite *batchesTestSuite) Test_GivenCtxCanceledBetweenBatches_WhenDeleteInBatches_ThenItStopsWithTheCtxError() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rows := &table{rows: 50}
	cancelAfterTwo := func(ctx context.Context, limit int) (int64, error) {
		deleted, err := rows.deleteBatch(ctx, limit)
		if len(rows.calls) == 2 {
			cancel()
		}
		return deleted, err
	}

	deleted, err := DeleteInBatches(ctx, 10, time.Second, cancelAfterTwo)

	suite.ErrorIs(err, context.Canceled)
	suite.Equal(int64(20), deleted)
	suite.Len(rows.calls, 2)
}

func (suite *batchesTestSuite) Test_GivenCtxCanceledBefore_WhenDeleteInBatches_ThenNoBatchRuns() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rows := &table{rows: 5}

	deleted, err := DeleteInBatches(ctx, 10, time.Second, rows.deleteBatch)

	suite.ErrorIs(err, context.Canceled)
	suite.Zero(deleted)
	suite.Empty(rows.calls)
}

func (suite *batchesTestSuite) Test_GivenTheDefaultBatchSize_ThenItIsAThousand() {
	suite.Equal(1000, DefaultBatchSize)
}
