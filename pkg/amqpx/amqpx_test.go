package amqpx

import (
	"context"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/suite"
)

// These tests need no broker: the queue specs, the backoff and the errors of
// a connection that is down or closed. broker_test.go runs a real RabbitMQ.
type amqpxTestSuite struct {
	suite.Suite
}

func TestAmqpxTestSuite(t *testing.T) {
	suite.Run(t, new(amqpxTestSuite))
}

func (suite *amqpxTestSuite) Test_GivenAQueueWithRetries_WhenSpecs_ThenTheQueueItsDLQAndOneRetryQueuePerDelay() {
	q := Queue{Name: "billing.create-account", Retry: []time.Duration{time.Second, 10 * time.Second}}

	specs, err := q.specs()

	suite.Require().NoError(err)
	suite.Equal([]queueSpec{
		{name: "billing.create-account"},
		{name: "billing.create-account.dlq"},
		{name: "billing.create-account.retry.1s", args: amqp.Table{
			"x-message-ttl":             int64(1000),
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": "billing.create-account",
		}},
		{name: "billing.create-account.retry.10s", args: amqp.Table{
			"x-message-ttl":             int64(10000),
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": "billing.create-account",
		}},
	}, specs)
}

func (suite *amqpxTestSuite) Test_GivenAQuorumQueue_WhenSpecs_ThenEveryQueueIsQuorumAndTheQueueDeadLettersToItsDLQ() {
	specs, err := Queue{Name: "q", Retry: []time.Duration{time.Second}, Type: Quorum}.specs()

	suite.Require().NoError(err)
	suite.Equal([]queueSpec{
		{name: "q", args: amqp.Table{
			"x-queue-type":              "quorum",
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": "q.dlq",
		}},
		{name: "q.dlq", args: amqp.Table{"x-queue-type": "quorum"}},
		{name: "q.retry.1s", args: amqp.Table{
			"x-queue-type":              "quorum",
			"x-message-ttl":             int64(1000),
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": "q",
		}},
	}, specs)
}

func (suite *amqpxTestSuite) Test_GivenQueueTypes_WhenParseQueueType_ThenClassicOrQuorum() {
	for s, want := range map[string]QueueType{"": Classic, "classic": Classic, "quorum": Quorum} {
		got, err := ParseQueueType(s)

		suite.Require().NoError(err, s)
		suite.Equal(want, got, s)
	}
	for _, s := range []string{"Quorum", "stream", "qourum"} {
		_, err := ParseQueueType(s)

		suite.ErrorContains(err, "unknown queue type", s)
	}
}

func (suite *amqpxTestSuite) Test_GivenAQueueWithoutRetries_WhenSpecs_ThenTheQueueAndItsDLQ() {
	specs, err := Queue{Name: "q"}.specs()

	suite.Require().NoError(err)
	suite.Equal([]queueSpec{{name: "q"}, {name: "q.dlq"}}, specs)
}

func (suite *amqpxTestSuite) Test_GivenAnInvalidQueue_WhenSpecs_ThenErrInvalidQueue() {
	cases := map[string]Queue{
		"no name":                {},
		"binding to the default": {Name: "q", Bindings: []Binding{{Key: "q"}}},
		"zero delay":             {Name: "q", Retry: []time.Duration{0}},
		"negative delay":         {Name: "q", Retry: []time.Duration{-time.Second}},
		"delay under 1ms":        {Name: "q", Retry: []time.Duration{time.Microsecond}},
		"repeated delay":         {Name: "q", Retry: []time.Duration{time.Second, time.Second}},
		"unknown type":           {Name: "q", Type: "stream"},
	}

	for name, q := range cases {
		_, err := q.specs()

		suite.ErrorIs(err, ErrInvalidQueue, name)
	}
}

func (suite *amqpxTestSuite) Test_GivenTheMinimumDelay_WhenSpecs_ThenItIsAccepted() {
	_, err := Queue{Name: "q", Retry: []time.Duration{time.Millisecond}}.specs()

	suite.NoError(err)
}

func (suite *amqpxTestSuite) Test_GivenAQueue_WhenNamingItsQueues_ThenTheSuffixesAreAdded() {
	suite.Equal("orders.dlq", DeadLetterQueue("orders"))
	suite.Equal("orders.retry.1m30s", RetryQueue("orders", 90*time.Second))
}

func (suite *amqpxTestSuite) Test_GivenADelay_WhenNextDelay_ThenItDoublesUpToTheMax() {
	suite.Equal(2*time.Second, nextDelay(time.Second, 30*time.Second))
	suite.Equal(30*time.Second, nextDelay(20*time.Second, 30*time.Second))
	suite.Equal(30*time.Second, nextDelay(30*time.Second, 30*time.Second))
}

func (suite *amqpxTestSuite) Test_GivenNoOptions_WhenDial_ThenTheReconnectionsWaitUpToFiveSeconds() {
	o := defaultOptions()

	suite.Equal(500*time.Millisecond, o.minBackoff)
	suite.Equal(5*time.Second, o.maxBackoff)
	suite.Equal(5*time.Second, o.dialTimeout)
	suite.Equal(10*time.Second, o.heartbeat)
	suite.NotNil(o.log)
	suite.NotNil(o.jitter)
}

func (suite *amqpxTestSuite) Test_GivenADelay_WhenHalfToFull_ThenTheWaitIsBetweenHalfOfItAndAllOfIt() {
	seen := map[bool]bool{}
	for range 1000 {
		wait := halfToFull(4 * time.Second)

		suite.GreaterOrEqual(wait, 2*time.Second)
		suite.LessOrEqual(wait, 4*time.Second)
		seen[wait < 3*time.Second] = true
	}
	suite.Len(seen, 2, "the waits spread over the range")
	suite.Zero(halfToFull(0))
}

func (suite *amqpxTestSuite) Test_GivenAnInvalidBackoff_WhenDial_ThenFailsWithoutDialing() {
	for _, backoff := range [][2]time.Duration{{0, time.Second}, {2 * time.Second, time.Second}} {
		_, err := Dial("amqp://unused", WithBackoff(backoff[0], backoff[1]))

		suite.ErrorContains(err, "invalid backoff", "%v", backoff)
	}
}

func (suite *amqpxTestSuite) Test_GivenNoBroker_WhenDial_ThenFails() {
	// port 1 refuses the connection at once
	_, err := Dial("amqp://guest:guest@127.0.0.1:1/", WithDialTimeout(time.Second))

	suite.ErrorContains(err, "amqpx: dial")
}

func (suite *amqpxTestSuite) Test_GivenTheConnectionIsDown_WhenUsed_ThenErrNotConnected() {
	c := &Conn{done: make(chan struct{})}

	suite.False(c.Connected())
	suite.ErrorIs(c.Ping(context.Background()), ErrNotConnected)
	_, err := c.Channel()
	suite.ErrorIs(err, ErrNotConnected)
	suite.ErrorIs(c.PublishConfirmed(context.Background(), "x", "k", amqp.Publishing{}), ErrNotConnected)
}

func (suite *amqpxTestSuite) Test_GivenAClosedConn_WhenUsed_ThenErrClosed() {
	c := &Conn{done: make(chan struct{})}

	suite.NoError(c.Close())
	suite.NoError(c.Close(), "Close twice is not an error")
	suite.ErrorIs(c.Ping(context.Background()), ErrClosed)
	_, err := c.Channel()
	suite.ErrorIs(err, ErrClosed)
	suite.ErrorIs(c.PublishConfirmed(context.Background(), "x", "k", amqp.Publishing{}), ErrClosed)
}
