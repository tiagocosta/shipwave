package amqpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Handle processes a delivery: it must end it with d.Ack, or with Conn.Fail
// for a delivery it could not process. It runs in its own goroutine, one per
// delivery the broker sent and the handler has not ended, up to the
// prefetch. Its context is not canceled when Consume stops, so a delivery in
// progress finishes; bound it with a timeout of its own.
type Handle func(ctx context.Context, d amqp.Delivery)

// consumerTags numbers the consumers of the process, for unique tags.
var consumerTags atomic.Uint64

// Consume delivers the messages of queue to handle until ctx is canceled,
// with up to prefetch deliveries in progress at a time. When the connection
// or the channel drops, it consumes again once the connection is back, so
// the caller runs it once for the life of the app. A delivery that was in
// progress when its channel dropped cannot be acked any more: the broker
// delivers it again.
//
// While the connection is down, it waits for the reconnection, and consumes
// again as soon as the connection is back.
//
// When ctx is canceled, Consume stops receiving, waits for the handlers in
// progress, and returns nil; the deliveries received but not handled go back
// to the queue. It returns ErrClosed when the Conn is closed, and an error
// when the broker refuses the consumer for good, as when the queue does not
// exist or access is refused.
func (c *Conn) Consume(ctx context.Context, queue string, prefetch int, handle Handle) error {
	if prefetch < 1 {
		return fmt.Errorf("amqpx: consume %s: prefetch %d is not positive", queue, prefetch)
	}
	delay := c.opts.minBackoff
	for {
		// taken before consuming, so a reconnection while it fails is seen
		reconnected := c.reconnection()
		started, err := c.consumeOnce(ctx, queue, prefetch, handle)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrClosed) {
			return ErrClosed
		}
		if refused(err) {
			return fmt.Errorf("amqpx: consume %s: %w", queue, err)
		}
		select {
		case <-c.done:
			return ErrClosed
		default:
		}
		if started {
			delay = c.opts.minBackoff
		}
		if !errors.Is(err, ErrNotConnected) {
			c.opts.log.WarnContext(ctx, "amqpx consumer stopped",
				slog.String("queue", queue), slog.Duration("retry_in", delay), slog.Any("error", err))
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-c.done:
			timer.Stop()
			return ErrClosed
		case <-reconnected:
			// a new connection: consume on it now
			timer.Stop()
			delay = c.opts.minBackoff
			continue
		case <-timer.C:
		}
		delay = nextDelay(delay, c.opts.maxBackoff)
	}
}

// consumeOnce consumes on one channel until ctx is canceled or the channel
// drops; started tells whether the broker accepted the consumer.
func (c *Conn) consumeOnce(ctx context.Context, queue string, prefetch int, handle Handle) (started bool, err error) {
	ch, err := c.Channel()
	if err != nil {
		return false, err
	}
	// runs after the handlers in progress return: their acks need the channel
	defer ch.Close()
	closed := ch.NotifyClose(make(chan *amqp.Error, 1))

	if err := ch.Qos(prefetch, 0, false); err != nil {
		return false, err
	}
	tag := fmt.Sprintf("%s.%s.%d", c.opts.name, queue, consumerTags.Add(1))
	deliveries, err := ch.Consume(queue, tag, false, false, false, false, nil)
	if err != nil {
		return false, err
	}

	var handlers sync.WaitGroup
	defer handlers.Wait()
	handlerCtx := context.WithoutCancel(ctx)
	for {
		select {
		case <-ctx.Done():
			// stops the deliveries; those received and not handled go back to
			// the queue when the channel closes
			_ = ch.Cancel(tag, false)
			return true, nil
		case d, ok := <-deliveries:
			if !ok {
				return true, channelLost(closed)
			}
			handlers.Go(func() { handle(handlerCtx, d) })
		}
	}
}

// channelLost returns why a channel stopped delivering.
func channelLost(closed chan *amqp.Error) error {
	select {
	case reason, ok := <-closed:
		if ok && reason != nil {
			return reason
		}
	case <-time.After(100 * time.Millisecond):
	}
	return errors.New("the channel stopped delivering")
}

// refused tells whether the broker refused a consumer for a reason that
// consuming again does not fix: a queue that does not exist, access refused,
// or an exclusive consumer on the queue.
func refused(err error) bool {
	var amqpErr *amqp.Error
	if !errors.As(err, &amqpErr) {
		return false
	}
	switch amqpErr.Code {
	case amqp.NotFound, amqp.AccessRefused, amqp.ResourceLocked:
		return true
	}
	return false
}
