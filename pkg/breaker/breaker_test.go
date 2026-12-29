package breaker

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type breakerTestSuite struct {
	suite.Suite
	now     time.Time
	changes []bool
	breaker *Breaker
}

func TestBreakerTestSuite(t *testing.T) {
	suite.Run(t, new(breakerTestSuite))
}

func (suite *breakerTestSuite) SetupTest() {
	suite.now = time.Now()
	suite.changes = nil
	suite.breaker = New(3, 10*time.Second,
		WithClock(func() time.Time { return suite.now }),
		OnStateChange(func(open bool) { suite.changes = append(suite.changes, open) }))
}

// call enters and, when it may go through, leaves with outcome; it returns
// the error of Enter.
func (suite *breakerTestSuite) call(outcome Outcome) error {
	if err := suite.breaker.Enter(); err != nil {
		return err
	}
	suite.breaker.Leave(outcome)
	return nil
}

func (suite *breakerTestSuite) open() {
	for range 3 {
		suite.Require().NoError(suite.call(Failure))
	}
	suite.Require().True(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenFewerFailuresInARowThanTheLimit_WhenCalled_ThenTheCircuitStaysClosed() {
	suite.NoError(suite.call(Failure))
	suite.NoError(suite.call(Failure))
	suite.NoError(suite.call(Success), "a success clears the count")
	suite.NoError(suite.call(Failure))
	suite.NoError(suite.call(Failure))

	suite.False(suite.breaker.Open())
	suite.Empty(suite.changes)
}

func (suite *breakerTestSuite) Test_GivenFailuresInARow_WhenCalled_ThenTheCircuitOpensAndTheCallsFailAtOnce() {
	suite.open()

	suite.ErrorIs(suite.call(Success), ErrOpen)
	suite.now = suite.now.Add(10*time.Second - time.Millisecond)
	suite.ErrorIs(suite.call(Success), ErrOpen, "within the cooldown")
	suite.Equal([]bool{true}, suite.changes)
}

func (suite *breakerTestSuite) Test_GivenAnOpenCircuit_WhenTheCooldownEndsAndTheProbeWorks_ThenItCloses() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)

	suite.NoError(suite.call(Success))

	suite.False(suite.breaker.Open())
	suite.Equal([]bool{true, false}, suite.changes)
	suite.NoError(suite.call(Failure))
	suite.False(suite.breaker.Open(), "the count starts again")
}

func (suite *breakerTestSuite) Test_GivenAnOpenCircuit_WhenTheProbeFails_ThenItOpensForAnotherCooldown() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)

	suite.NoError(suite.call(Failure), "the probe goes through")

	suite.True(suite.breaker.Open())
	suite.ErrorIs(suite.call(Success), ErrOpen)
	suite.now = suite.now.Add(10 * time.Second)
	suite.NoError(suite.call(Success))
	suite.Equal([]bool{true, false}, suite.changes, "it never closed in between")
}

func (suite *breakerTestSuite) Test_GivenAProbeInProgress_WhenOthersCall_ThenTheyFailAtOnce() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)
	suite.Require().NoError(suite.breaker.Enter(), "the probe")

	suite.ErrorIs(suite.breaker.Enter(), ErrOpen)

	suite.breaker.Leave(Success)
	suite.NoError(suite.call(Success))
}

func (suite *breakerTestSuite) Test_GivenAnIgnoredProbe_WhenItEnds_ThenTheNextCallProbesAgain() {
	suite.open()
	suite.now = suite.now.Add(10 * time.Second)

	suite.NoError(suite.call(Ignored))

	suite.True(suite.breaker.Open())
	suite.NoError(suite.call(Success), "the next call probes")
	suite.False(suite.breaker.Open())
}

func (suite *breakerTestSuite) Test_GivenIgnoredCalls_WhenCalled_ThenTheyNeitherCountNorClear() {
	suite.NoError(suite.call(Failure))
	suite.NoError(suite.call(Failure))
	suite.NoError(suite.call(Ignored))
	suite.False(suite.breaker.Open())

	suite.NoError(suite.call(Failure))
	suite.True(suite.breaker.Open(), "the failures around it are in a row")
}

func (suite *breakerTestSuite) Test_GivenConcurrentCalls_WhenTheyFail_ThenItOpensOnceAndIsSafe() {
	var wg sync.WaitGroup
	var mu sync.Mutex
	changes := 0
	b := New(5, time.Hour, OnStateChange(func(bool) {
		mu.Lock()
		changes++
		mu.Unlock()
	}))
	for range 50 {
		wg.Go(func() {
			if b.Enter() == nil {
				b.Leave(Failure)
			}
		})
	}
	wg.Wait()

	suite.True(b.Open())
	suite.Equal(1, changes)
}

func (suite *breakerTestSuite) Test_GivenAFailure_WhenFailed_ThenItIsTheOutcome() {
	suite.Equal(Failure, Failed(true))
	suite.Equal(Success, Failed(false))
}

func (suite *breakerTestSuite) Test_GivenSettingsThatAreNotPositive_WhenNew_ThenItPanics() {
	suite.Panics(func() { New(0, time.Second) })
	suite.Panics(func() { New(1, 0) })
	suite.NotPanics(func() { New(1, time.Nanosecond) })
}
