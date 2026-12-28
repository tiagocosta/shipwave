package amqpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

func (suite *amqpxTestSuite) Test_GivenAnError_WhenPermanent_ThenItIsPermanentAndKeepsTheError() {
	cause := errors.New("bad body")

	err := Permanent(cause)

	suite.True(IsPermanent(err))
	suite.True(IsPermanent(fmt.Errorf("handle: %w", err)), "a wrapped Permanent is permanent")
	suite.ErrorIs(err, cause)
	suite.Equal("bad body", err.Error())
	suite.False(IsPermanent(cause))
	suite.False(IsPermanent(nil))
	suite.NoError(Permanent(nil))
}

func (suite *amqpxTestSuite) Test_GivenTheFailuresHeader_WhenAttempt_ThenItCountsFromOne() {
	suite.Equal(1, Attempt(amqp.Delivery{}), "a first delivery")
	for _, n := range []any{int(2), int8(2), int16(2), int32(2), int64(2), uint8(2), uint16(2), uint32(2)} {
		suite.Equal(3, Attempt(amqp.Delivery{Headers: amqp.Table{FailuresHeader: n}}), "%T", n)
	}
	suite.Equal(1, Attempt(amqp.Delivery{Headers: amqp.Table{FailuresHeader: "2"}}), "not a number")
}

func (suite *amqpxTestSuite) Test_GivenADelivery_WhenFailedCopy_ThenItKeepsTheMessageAndSetsTheFailure() {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	d := amqp.Delivery{
		Headers: amqp.Table{
			"tenant":                    "acme",
			FailuresHeader:              int32(1),
			ErrorHeader:                 "old",
			"x-death":                   []any{amqp.Table{"count": int64(1)}},
			"x-first-death-queue":       "q.retry.1s",
			"x-first-death-reason":      "expired",
			"x-last-death-queue":        "q.retry.1s",
			"x-last-death-reason":       "expired",
			"x-first-death-exchange":    "",
			"x-delivery-count-is-other": "kept",
		},
		ContentType:     "application/json",
		ContentEncoding: "gzip",
		DeliveryMode:    amqp.Transient,
		Priority:        3,
		CorrelationId:   "corr",
		ReplyTo:         "reply",
		Expiration:      "60000",
		MessageId:       "id-1",
		Timestamp:       at,
		Type:            "orders.paid",
		UserId:          "guest",
		AppId:           "shop",
		Body:            []byte(`{"order_id":1}`),
	}

	msg := failedCopy(d, 2, errors.New("database down"))

	suite.Equal(amqp.Publishing{
		Headers: amqp.Table{
			"tenant":                    "acme",
			FailuresHeader:              int32(2),
			ErrorHeader:                 "database down",
			"x-delivery-count-is-other": "kept",
		},
		ContentType:     "application/json",
		ContentEncoding: "gzip",
		DeliveryMode:    amqp.Transient,
		Priority:        3,
		CorrelationId:   "corr",
		ReplyTo:         "reply",
		MessageId:       "id-1",
		Timestamp:       at,
		Type:            "orders.paid",
		AppId:           "shop",
		Body:            []byte(`{"order_id":1}`),
	}, msg, "no expiration, user id or x-death")
	suite.Equal(int32(1), d.Headers[FailuresHeader], "the delivery is not changed")
}

func (suite *amqpxTestSuite) Test_GivenALongError_WhenFailedCopy_ThenTheErrorHeaderIsCut() {
	msg := failedCopy(amqp.Delivery{}, 1, errors.New(strings.Repeat("x", 5000)))

	suite.Len(msg.Headers[ErrorHeader], maxErrorHeader)
}

func (suite *amqpxTestSuite) Test_GivenAnOutcome_WhenString_ThenItNamesIt() {
	suite.Equal("retried", Retried.String())
	suite.Equal("dead-lettered", DeadLettered.String())
	suite.Equal("unknown", Outcome(0).String())
}

func (suite *amqpxTestSuite) Test_GivenErrors_WhenRefused_ThenOnlyTheOnesAnotherTryDoesNotFix() {
	suite.True(refused(&amqp.Error{Code: amqp.NotFound}))
	suite.True(refused(fmt.Errorf("consume: %w", &amqp.Error{Code: amqp.AccessRefused})))
	suite.True(refused(&amqp.Error{Code: amqp.ResourceLocked}))
	suite.False(refused(&amqp.Error{Code: amqp.ConnectionForced}))
	suite.False(refused(&amqp.Error{Code: amqp.ChannelError}))
	suite.False(refused(ErrNotConnected))
	suite.False(refused(nil))
}

func (suite *amqpxTestSuite) Test_GivenAPrefetchUnderOne_WhenConsume_ThenFails() {
	c := &Conn{done: make(chan struct{})}

	err := c.Consume(context.Background(), "q", 0, func(context.Context, amqp.Delivery) {})

	suite.ErrorContains(err, "prefetch 0 is not positive")
}

func (suite *amqpxTestSuite) Test_GivenAClosedConn_WhenConsume_ThenErrClosed() {
	c := &Conn{done: make(chan struct{}), opts: options{minBackoff: time.Millisecond, maxBackoff: time.Millisecond}}
	close(c.done)

	err := c.Consume(context.Background(), "q", 1, func(context.Context, amqp.Delivery) {})

	suite.ErrorIs(err, ErrClosed)
}

func (suite *amqpxTestSuite) Test_GivenTheConnectionIsDown_WhenConsume_ThenItWaitsUntilCanceled() {
	log, logs := logtest.New()
	c := &Conn{done: make(chan struct{}), opts: options{minBackoff: time.Millisecond, maxBackoff: 5 * time.Millisecond, log: log}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := c.Consume(ctx, "q", 1, func(context.Context, amqp.Delivery) {})

	suite.NoError(err)
	suite.Empty(logs.Records(), "waiting for the connection is not logged")
}

func (suite *amqpxTestSuite) Test_GivenTheConnIsClosedWhileWaiting_WhenConsume_ThenErrClosed() {
	c := &Conn{done: make(chan struct{}), opts: options{minBackoff: time.Hour, maxBackoff: time.Hour, log: slog.New(slog.DiscardHandler)}}
	time.AfterFunc(50*time.Millisecond, func() { close(c.done) })

	err := c.Consume(context.Background(), "q", 1, func(context.Context, amqp.Delivery) {})

	suite.ErrorIs(err, ErrClosed)
}
