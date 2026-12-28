package amqpx

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

// consume runs c.Consume in a goroutine; stop cancels it and returns what it
// returned.
func (suite *brokerTestSuite) consume(c *Conn, queue string, prefetch int, handle Handle) (stop func() error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Consume(ctx, queue, prefetch, handle) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				suite.Fail("Consume did not return")
			}
		})
		return err
	}
	suite.T().Cleanup(func() { _ = stop() })
	return stop
}

func (suite *brokerTestSuite) declare(c *Conn, q Queue) {
	ch, err := c.Channel()
	suite.Require().NoError(err)
	defer ch.Close()
	suite.Require().NoError(DeclareQueue(ch, q))
}

func (suite *brokerTestSuite) send(c *Conn, queue string, msg amqp.Publishing) {
	suite.Require().NoError(c.PublishConfirmed(context.Background(), "", queue, msg))
}

// messages counts the messages ready in queue.
func (suite *brokerTestSuite) messages(queue string) int {
	q, err := suite.adminChannel().QueueDeclarePassive(queue, true, false, false, false, nil)
	suite.Require().NoError(err)
	return q.Messages
}

func (suite *brokerTestSuite) Test_GivenMessages_WhenConsume_ThenEachOneIsHandledAndCancelStopsIt() {
	queue := suite.name("queue")
	log, logs := logtest.New()
	c := suite.dial(WithLog(log))
	suite.declare(c, Queue{Name: queue})
	received := make(chan string, 3)

	stop := suite.consume(c, queue, 10, func(_ context.Context, d amqp.Delivery) {
		received <- string(d.Body)
		suite.NoError(d.Ack(false))
	})
	for _, body := range []string{"a", "b", "c"} {
		suite.send(c, queue, amqp.Publishing{Body: []byte(body)})
	}

	var got []string
	for range 3 {
		select {
		case body := <-received:
			got = append(got, body)
		case <-time.After(5 * time.Second):
			suite.FailNow("a message was not handled", "got %v", got)
		}
	}
	suite.ElementsMatch([]string{"a", "b", "c"}, got)
	suite.NoError(stop())
	suite.Equal(0, suite.messages(queue), "every message was acked")
	suite.Empty(logs.Records(), "a cancel is not a failure")
}

func (suite *brokerTestSuite) Test_GivenAPrefetch_WhenConsume_ThenAtMostThatManyAreInProgress() {
	queue := suite.name("queue")
	c := suite.dial()
	suite.declare(c, Queue{Name: queue})
	var running, most, handled atomic.Int32
	release := make(chan struct{})

	suite.consume(c, queue, 2, func(_ context.Context, d amqp.Delivery) {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		running.Add(-1)
		handled.Add(1)
		suite.NoError(d.Ack(false))
	})
	for range 5 {
		suite.send(c, queue, amqp.Publishing{Body: []byte("x")})
	}

	suite.Eventually(func() bool { return running.Load() == 2 }, 5*time.Second, 10*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	suite.Equal(int32(2), running.Load(), "the broker sends no more than the prefetch")
	close(release)
	suite.Eventually(func() bool { return handled.Load() == 5 }, 5*time.Second, 10*time.Millisecond)
	suite.Equal(int32(2), most.Load())
}

func (suite *brokerTestSuite) Test_GivenAHandlerInProgress_WhenCanceled_ThenConsumeWaitsForItTakingNoMoreMessages() {
	queue := suite.name("queue")
	c := suite.dial()
	suite.declare(c, Queue{Name: queue})
	started, release := make(chan struct{}), make(chan struct{})
	var ackErr error
	var handlerCtx context.Context

	stop := suite.consume(c, queue, 2, func(ctx context.Context, d amqp.Delivery) {
		handlerCtx = ctx
		close(started)
		<-release
		ackErr = d.Ack(false)
	})
	suite.send(c, queue, amqp.Publishing{Body: []byte("x")})
	<-started

	stopped := make(chan error, 1)
	go func() { stopped <- stop() }()
	select {
	case <-stopped:
		suite.FailNow("Consume returned with a handler in progress")
	case <-time.After(200 * time.Millisecond):
	}
	suite.NoError(handlerCtx.Err(), "the handler's context is not canceled")
	suite.send(c, queue, amqp.Publishing{Body: []byte("later")})
	time.Sleep(200 * time.Millisecond)
	suite.Equal(1, suite.messages(queue), "a consumer that stops takes no new message")
	close(release)

	suite.NoError(<-stopped)
	suite.NoError(ackErr, "the channel stays open for the handlers in progress")
	suite.Equal(1, suite.messages(queue), "only the message handled was acked")
}

func (suite *brokerTestSuite) Test_GivenDeliveriesNotHandledYet_WhenCanceled_ThenTheyGoBackToTheQueue() {
	queue := suite.name("queue")
	c := suite.dial()
	suite.declare(c, Queue{Name: queue})
	started := make(chan struct{}, 10)

	// the handler never acks: the deliveries stay with the consumer until it stops
	stop := suite.consume(c, queue, 10, func(context.Context, amqp.Delivery) { started <- struct{}{} })
	for range 3 {
		suite.send(c, queue, amqp.Publishing{Body: []byte("x")})
	}
	for range 3 {
		<-started
	}
	suite.Equal(0, suite.messages(queue))

	suite.NoError(stop())

	suite.Eventually(func() bool { return suite.messages(queue) == 3 }, 5*time.Second, 20*time.Millisecond)
}

func (suite *brokerTestSuite) Test_GivenADroppedConnection_WhenConsuming_ThenItConsumesAgainAfterTheReconnection() {
	queue := suite.name("queue")
	log, logs := logtest.New()
	c := suite.dial(WithLog(log), WithSetup(func(ch *amqp.Channel) error {
		return DeclareQueue(ch, Queue{Name: queue})
	}))
	received := make(chan string, 10)
	suite.consume(c, queue, 1, func(_ context.Context, d amqp.Delivery) {
		received <- string(d.Body)
		_ = d.Ack(false)
	})
	suite.send(c, queue, amqp.Publishing{Body: []byte("before")})
	suite.Equal("before", suite.receive(received))

	suite.closeAllConnections()
	suite.Eventually(func() bool { return logs.Count("amqpx reconnected") == 1 }, 10*time.Second, 20*time.Millisecond)
	suite.Eventually(func() bool {
		return c.PublishConfirmed(context.Background(), "", queue, amqp.Publishing{Body: []byte("after")}) == nil
	}, 5*time.Second, 50*time.Millisecond)

	suite.Equal("after", suite.receive(received))

	// a second drop waits the shortest delay again, as the consumer had
	// worked since the first one
	suite.closeAllConnections()
	suite.Eventually(func() bool { return logs.Count("amqpx reconnected") == 2 }, 10*time.Second, 20*time.Millisecond)
	suite.Eventually(func() bool {
		return c.PublishConfirmed(context.Background(), "", queue, amqp.Publishing{Body: []byte("again")}) == nil
	}, 5*time.Second, 50*time.Millisecond)
	suite.Equal("again", suite.receive(received))
	suite.Equal(2, logs.Count("amqpx consumer stopped"), logs.Messages())
	for _, record := range logs.Records() {
		if record.Message == "amqpx consumer stopped" {
			suite.Equal(slog.LevelWarn, record.Level)
			suite.Equal(queue, record.Attrs["queue"])
			suite.Equal(50*time.Millisecond, record.Attrs["retry_in"], "the shortest delay")
			suite.NotNil(record.Attrs["error"])
		}
	}
}

// A consumer waiting for its next attempt, a long backoff, consumes again as
// soon as the connection is back, without waiting for it to end.
func (suite *brokerTestSuite) Test_GivenALongBackoff_WhenTheConnectionIsBack_ThenTheConsumerResumesAtOnce() {
	queue := suite.name("queue")
	log, logs := logtest.New()
	c := suite.dial(WithLog(log), WithBackoff(3*time.Second, 3*time.Second), withJitter(func(d time.Duration) time.Duration { return d / 3 }),
		WithSetup(func(ch *amqp.Channel) error { return DeclareQueue(ch, Queue{Name: queue}) }))
	received := make(chan string, 10)
	suite.consume(c, queue, 1, func(_ context.Context, d amqp.Delivery) {
		received <- string(d.Body)
		_ = d.Ack(false)
	})
	suite.send(c, queue, amqp.Publishing{Body: []byte("before")})
	suite.Equal("before", suite.receive(received))

	dropped := time.Now()
	suite.closeAllConnections()
	suite.Require().NoError(suite.adminChannel().PublishWithContext(context.Background(), "", queue, false, false,
		amqp.Publishing{Body: []byte("after")}))

	suite.Equal("after", suite.receive(received))
	resumed := time.Since(dropped)
	suite.Equal(1, logs.Count("amqpx reconnected"))
	suite.Less(resumed, 2500*time.Millisecond, "the reconnection after 1s wakes the consumer before its 3s backoff")
}

func (suite *brokerTestSuite) receive(received chan string) string {
	select {
	case body := <-received:
		return body
	case <-time.After(10 * time.Second):
		suite.FailNow("no message was handled")
		return ""
	}
}

func (suite *brokerTestSuite) Test_GivenAQueueThatDoesNotExist_WhenConsume_ThenFails() {
	c := suite.dial()

	err := c.Consume(context.Background(), suite.name("missing"), 1, func(context.Context, amqp.Delivery) {})

	suite.ErrorContains(err, "amqpx: consume "+suite.name("missing"))
	var amqpErr *amqp.Error
	suite.Require().ErrorAs(err, &amqpErr)
	suite.Equal(amqp.NotFound, amqpErr.Code)
}

func (suite *brokerTestSuite) Test_GivenTheConnIsClosed_WhenConsuming_ThenConsumeReturnsErrClosed() {
	queue := suite.name("queue")
	log, logs := logtest.New()
	c := suite.dial(WithLog(log))
	suite.declare(c, Queue{Name: queue})
	done := make(chan error, 1)
	go func() {
		done <- c.Consume(context.Background(), queue, 1, func(context.Context, amqp.Delivery) {})
	}()
	time.Sleep(100 * time.Millisecond)

	suite.Require().NoError(c.Close())

	select {
	case err := <-done:
		suite.ErrorIs(err, ErrClosed)
	case <-time.After(5 * time.Second):
		suite.Fail("Consume did not return")
	}
	suite.Zero(logs.Count("amqpx consumer stopped"), "closing is not a failure")
}

// failing consumes queue, failing every delivery with the error that cause
// returns for its attempt; it sends what Fail did to outcomes.
func (suite *brokerTestSuite) failing(c *Conn, q Queue, cause func(attempt int) error, outcomes chan Outcome) {
	suite.consume(c, q.Name, 1, func(ctx context.Context, d amqp.Delivery) {
		outcome, err := c.Fail(ctx, q, d, cause(Attempt(d)))
		suite.NoError(err)
		outcomes <- outcome
	})
}

func (suite *brokerTestSuite) Test_GivenRetries_WhenAMessageFails_ThenItIsRetriedThenDeadLettered() {
	q := Queue{Name: suite.name("queue"), Retry: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}}
	c := suite.dial()
	suite.declare(c, q)
	outcomes := make(chan Outcome, 10)
	var attempts []int
	var mu sync.Mutex

	suite.failing(c, q, func(attempt int) error {
		mu.Lock()
		attempts = append(attempts, attempt)
		mu.Unlock()
		return errors.New("database down")
	}, outcomes)
	suite.send(c, q.Name, amqp.Publishing{MessageId: "id-1", Type: "orders.paid", ContentType: "application/json",
		Headers: amqp.Table{"tenant": "acme"}, Body: []byte(`{"order_id":1}`)})

	suite.Equal([]Outcome{Retried, Retried, DeadLettered}, []Outcome{suite.outcome(outcomes), suite.outcome(outcomes), suite.outcome(outcomes)})
	mu.Lock()
	suite.Equal([]int{1, 2, 3}, attempts)
	mu.Unlock()

	dead, ok := suite.get(DeadLetterQueue(q.Name), 5*time.Second)
	suite.Require().True(ok)
	suite.Equal("id-1", dead.MessageId)
	suite.Equal("orders.paid", dead.Type)
	suite.Equal("application/json", dead.ContentType)
	suite.Equal(`{"order_id":1}`, string(dead.Body))
	suite.Equal(uint8(amqp.Persistent), dead.DeliveryMode)
	suite.Equal("acme", dead.Headers["tenant"])
	suite.Equal(3, failures(dead.Headers))
	suite.Equal("database down", dead.Headers[ErrorHeader])
	suite.Equal(0, suite.messages(q.Name))
	suite.Equal(0, suite.messages(RetryQueue(q.Name, 100*time.Millisecond)))
	suite.Equal(0, suite.messages(RetryQueue(q.Name, 200*time.Millisecond)))
}

func (suite *brokerTestSuite) Test_GivenAPermanentError_WhenAMessageFails_ThenItIsDeadLetteredAtOnce() {
	q := Queue{Name: suite.name("queue"), Retry: []time.Duration{100 * time.Millisecond}}
	c := suite.dial()
	suite.declare(c, q)
	outcomes := make(chan Outcome, 10)

	suite.failing(c, q, func(int) error { return Permanent(errors.New("bad body")) }, outcomes)
	suite.send(c, q.Name, amqp.Publishing{MessageId: "id-1", Body: []byte("x")})

	suite.Equal(DeadLettered, suite.outcome(outcomes))
	dead, ok := suite.get(DeadLetterQueue(q.Name), 5*time.Second)
	suite.Require().True(ok)
	suite.Equal(1, failures(dead.Headers))
	suite.Equal("bad body", dead.Headers[ErrorHeader])
	select {
	case o := <-outcomes:
		suite.Failf("handled again", "outcome %s", o)
	case <-time.After(300 * time.Millisecond):
	}
}

func (suite *brokerTestSuite) Test_GivenNoRetryQueue_WhenFail_ThenItFailsAndTheDeliveryIsNotAcked() {
	q := Queue{Name: suite.name("queue"), Retry: []time.Duration{time.Second}}
	c := suite.dial()
	// declared without its retry and dead letter queues
	ch := suite.adminChannel()
	_, err := ch.QueueDeclare(q.Name, true, false, false, false, nil)
	suite.Require().NoError(err)
	failed := make(chan error, 1)

	stop := suite.consume(c, q.Name, 1, func(ctx context.Context, d amqp.Delivery) {
		_, err := c.Fail(ctx, q, d, errors.New("database down"))
		failed <- err
	})
	suite.send(c, q.Name, amqp.Publishing{Body: []byte("x")})

	select {
	case err := <-failed:
		suite.ErrorContains(err, "amqpx: queue "+RetryQueue(q.Name, time.Second))
	case <-time.After(5 * time.Second):
		suite.FailNow("Fail was not called")
	}
	suite.NoError(stop())
	suite.Eventually(func() bool { return suite.messages(q.Name) == 1 }, 5*time.Second, 20*time.Millisecond,
		"the message is not lost")
}

func (suite *brokerTestSuite) outcome(outcomes chan Outcome) Outcome {
	select {
	case o := <-outcomes:
		return o
	case <-time.After(10 * time.Second):
		suite.FailNow("Fail was not called")
		return 0
	}
}
