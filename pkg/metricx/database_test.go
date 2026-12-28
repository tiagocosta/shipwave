package metricx_test

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/metricx"
	"github.com/tiagocosta/shipwave/pkg/metricx/metrictest"
)

// fakePool is a pool whose stats the test sets.
type fakePool struct {
	mu    sync.Mutex
	stats sql.DBStats
}

func (p *fakePool) Stats() sql.DBStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

func (p *fakePool) set(stats sql.DBStats) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats = stats
}

type dbPoolTestSuite struct {
	suite.Suite
	measures *metrictest.Recorder
	pool     *fakePool
}

func TestDBPoolTestSuite(t *testing.T) {
	suite.Run(t, new(dbPoolTestSuite))
}

func (suite *dbPoolTestSuite) SetupTest() {
	var provider *metricx.Provider
	provider, suite.measures = metrictest.New(suite.T())
	suite.pool = &fakePool{}
	suite.Require().NoError(metricx.DBPool(provider, "shop", suite.pool))
}

// sums returns the points of the int64 sum called name, by the value of the
// attribute key.
func (suite *dbPoolTestSuite) sums(name, key string) map[any]int64 {
	out := map[any]int64{}
	for _, point := range suite.measures.Sum(name) {
		suite.Equal("shop", point.Attrs["db.client.connection.pool.name"], name)
		out[point.Attrs[key]] = point.Value
	}
	return out
}

func (suite *dbPoolTestSuite) Test_GivenAPool_WhenCollected_ThenItsConnectionsAreMeasuredByState() {
	suite.pool.set(sql.DBStats{MaxOpenConnections: 25, OpenConnections: 7, InUse: 5, Idle: 2})

	suite.Equal(map[any]int64{"used": 5, "idle": 2}, suite.sums(metricx.DBConnectionCount, "db.client.connection.state"))
	suite.Equal(map[any]int64{nil: 25}, suite.sums(metricx.DBConnectionMax, ""))
}

// The stats are read at each collection: the measures follow the pool.
func (suite *dbPoolTestSuite) Test_GivenAPoolThatChanges_WhenCollectedAgain_ThenTheMeasuresFollowIt() {
	suite.pool.set(sql.DBStats{InUse: 5, Idle: 2})
	suite.sums(metricx.DBConnectionCount, "db.client.connection.state")

	suite.pool.set(sql.DBStats{InUse: 1, Idle: 6})

	suite.Equal(map[any]int64{"used": 1, "idle": 6}, suite.sums(metricx.DBConnectionCount, "db.client.connection.state"))
}

func (suite *dbPoolTestSuite) Test_GivenWaitsAndClosings_WhenCollected_ThenTheyAreCounted() {
	suite.pool.set(sql.DBStats{
		WaitCount: 3, WaitDuration: 1500 * time.Millisecond,
		MaxIdleClosed: 4, MaxIdleTimeClosed: 5, MaxLifetimeClosed: 6,
	})

	suite.Equal(map[any]int64{nil: 3}, suite.sums(metricx.DBConnectionWaits, ""))
	waited := suite.measures.FloatSum(metricx.DBConnectionWaitDuration)
	suite.Require().Len(waited, 1)
	suite.InDelta(1.5, waited[0].Value, 1e-9, "in seconds")
	suite.Equal(map[any]int64{"max_idle": 4, "max_idle_time": 5, "max_lifetime": 6}, suite.sums(metricx.DBConnectionClosed, "reason"))
	suite.Equal("{wait}", suite.measures.Metrics()[metricx.DBConnectionWaits].Unit)
	suite.Equal("s", suite.measures.Metrics()[metricx.DBConnectionWaitDuration].Unit)
}

// The waits and the closings only grow: they are counters, which a backend
// turns into rates.
func (suite *dbPoolTestSuite) Test_GivenTheCounts_WhenCollected_ThenTheyAreMonotonicAndTheConnectionsAreNot() {
	metrics := suite.measures.Metrics()

	for name, monotonic := range map[string]bool{
		metricx.DBConnectionCount:  false,
		metricx.DBConnectionMax:    false,
		metricx.DBConnectionWaits:  true,
		metricx.DBConnectionClosed: true,
	} {
		suite.Equal(monotonic, isMonotonic(suite.T(), metrics, name), name)
	}
}
