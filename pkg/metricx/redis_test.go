package metricx_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/metricx"
	"github.com/tiagocosta/shipwave/pkg/metricx/metrictest"
)

type redisTestSuite struct {
	suite.Suite
	measures *metrictest.Recorder
	server   *miniredis.Miniredis
	rdb      *redis.Client
}

func TestRedisTestSuite(t *testing.T) {
	suite.Run(t, new(redisTestSuite))
}

func (suite *redisTestSuite) SetupTest() {
	var provider *metricx.Provider
	provider, suite.measures = metrictest.New(suite.T())
	suite.server = miniredis.RunT(suite.T())
	suite.rdb = redis.NewClient(&redis.Options{Addr: suite.server.Addr(), PoolSize: 7})
	suite.T().Cleanup(func() { _ = suite.rdb.Close() })
	suite.Require().NoError(metricx.Redis(suite.rdb, provider))
}

// operations returns the commands measured: their count by name, and
// error.type when it failed.
func (suite *redisTestSuite) operations() map[string]uint64 {
	out := map[string]uint64{}
	for _, point := range suite.measures.Histogram(metricx.DBOperationDuration) {
		suite.Equal("redis", point.Attrs["db.system.name"])
		name, _ := point.Attrs["db.operation.name"].(string)
		if errorType, ok := point.Attrs["error.type"]; ok {
			name += " " + errorType.(string)
		}
		out[name] += point.Count
	}
	return out
}

// Each command is measured by its name, never by its keys or values; a miss
// is not an error, and the setup of the connection is not measured.
func (suite *redisTestSuite) Test_GivenCommands_WhenRun_ThenTheirDurationIsMeasuredByNameWithoutTheirKeys() {
	ctx := context.Background()
	suite.Require().NoError(suite.rdb.Set(ctx, "user:42:email", "ana@example.com", 0).Err())
	suite.Require().ErrorIs(suite.rdb.Get(ctx, "user:43:email").Err(), redis.Nil)

	suite.Equal(map[string]uint64{"set": 1, "get": 1}, suite.operations(), "no hello nor client setinfo")
	for _, point := range suite.measures.Histogram(metricx.DBOperationDuration) {
		for key, value := range point.Attrs {
			text, _ := value.(string)
			suite.False(strings.Contains(text, "user:4") || strings.Contains(text, "ana@example.com"), "%s=%v: no key or value", key, value)
		}
		suite.Equal([]float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}, point.Bounds)
	}
	suite.Equal("s", suite.measures.Metrics()[metricx.DBOperationDuration].Unit)
}

func (suite *redisTestSuite) Test_GivenAPipeline_WhenRun_ThenItIsOneOperation() {
	_, err := suite.rdb.Pipelined(context.Background(), func(pipe redis.Pipeliner) error {
		pipe.Set(context.Background(), "a", "1", 0)
		pipe.Set(context.Background(), "b", "2", 0)
		return nil
	})
	suite.Require().NoError(err)

	suite.Equal(map[string]uint64{"pipeline": 1}, suite.operations())
}

func (suite *redisTestSuite) Test_GivenFailures_WhenRun_ThenTheyHaveTheirErrorType() {
	ctx := context.Background()
	suite.Require().NoError(suite.rdb.Set(ctx, "name", "ana", 0).Err())
	suite.Require().Error(suite.rdb.Incr(ctx, "name").Err(), "not a number")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	suite.Require().Error(suite.rdb.Get(canceled, "name").Err())
	suite.server.Close()
	suite.Require().Error(suite.rdb.Get(ctx, "name").Err())

	ops := suite.operations()
	suite.Equal(uint64(1), ops["incr redis"], "%v", ops)
	suite.Equal(uint64(1), ops["get canceled"], "%v", ops)
	suite.Equal(uint64(1), ops["get network"], "%v", ops)
}

// The pool is measured too, called by its address.
func (suite *redisTestSuite) Test_GivenAConnection_WhenCollected_ThenThePoolIsMeasured() {
	suite.Require().NoError(suite.rdb.Ping(context.Background()).Err())

	byState := map[any]int64{}
	for _, point := range suite.measures.Sum(metricx.DBConnectionCount) {
		suite.Equal(suite.server.Addr(), point.Attrs["db.client.connection.pool.name"])
		byState[point.Attrs["db.client.connection.state"]] = point.Value
	}
	suite.Equal(map[any]int64{"used": 0, "idle": 1}, byState, "the connection of the ping, back in the pool")
	maxOpen := suite.measures.Sum(metricx.DBConnectionMax)
	suite.Require().Len(maxOpen, 1)
	suite.Equal(int64(7), maxOpen[0].Value, "the PoolSize")
	for _, name := range []string{metricx.DBConnectionWaits, metricx.DBConnectionTimeouts, metricx.DBConnectionPendingRequests} {
		points := suite.measures.Sum(name)
		suite.Require().Len(points, 1, name)
		suite.Zero(points[0].Value, name)
	}
	suite.True(isMonotonic(suite.T(), suite.measures.Metrics(), metricx.DBConnectionTimeouts))
	suite.False(isMonotonic(suite.T(), suite.measures.Metrics(), metricx.DBConnectionPendingRequests))
}

// A connection waited for, all of them in use, is counted with its wait.
func (suite *redisTestSuite) Test_GivenAFullPool_WhenACommandWaits_ThenTheWaitIsCounted() {
	rdb := redis.NewClient(&redis.Options{Addr: suite.server.Addr(), PoolSize: 1})
	defer rdb.Close()
	provider, measures := metrictest.New(suite.T())
	suite.Require().NoError(metricx.Redis(rdb, provider))
	ctx := context.Background()
	suite.Require().NoError(rdb.Ping(ctx).Err())
	conn := rdb.Conn() // holds the only connection
	suite.Require().NoError(conn.Ping(ctx).Err())
	done := make(chan error, 1)
	go func() { done <- rdb.Ping(ctx).Err() }()
	time.Sleep(50 * time.Millisecond)

	suite.Require().NoError(conn.Close())
	suite.Require().NoError(<-done)

	waits := measures.Sum(metricx.DBConnectionWaits)
	suite.Require().Len(waits, 1)
	suite.Equal(int64(1), waits[0].Value)
	waited := measures.FloatSum(metricx.DBConnectionWaitDuration)
	suite.Require().Len(waited, 1)
	suite.Greater(waited[0].Value, 0.0)
}
