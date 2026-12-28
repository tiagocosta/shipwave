package amqpx

import (
	"context"
	"errors"
	"fmt"
	"strings"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// FailuresHeader counts how many times a message failed before: Fail sets
	// it on the copy it sends to a retry or dead letter queue.
	FailuresHeader = "x-failures"
	// ErrorHeader keeps the error of the last failure of a message, for
	// whoever looks at the dead letter queue.
	ErrorHeader = "x-last-error"

	// maxErrorHeader bounds the error kept in ErrorHeader, in bytes.
	maxErrorHeader = 1024
)

// Outcome is what Fail did with a delivery.
type Outcome int

const (
	// Retried: the message waits in a retry queue, then goes back to its queue.
	Retried Outcome = iota + 1
	// DeadLettered: the message is in the dead letter queue, for good.
	DeadLettered
)

func (o Outcome) String() string {
	switch o {
	case Retried:
		return "retried"
	case DeadLettered:
		return "dead-lettered"
	}
	return "unknown"
}

// permanentError marks an error that a new attempt would not fix.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// Permanent marks err as a failure that a new attempt would not fix, such as
// a body that cannot be decoded: Fail sends its message to the dead letter
// queue at once, without the retries. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent tells whether err, or an error it wraps, was marked Permanent.
func IsPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}

// Attempt is the number of the attempt that d is, counting from 1: 1 the
// first time the message is delivered, 2 after it failed once, and so on.
// Redeliveries of the broker, as after a dropped connection, are not
// counted: only the failures handed to Fail.
func Attempt(d amqp.Delivery) int {
	return failures(d.Headers) + 1
}

// failures reads FailuresHeader, whatever integer type the broker gave it.
func failures(headers amqp.Table) int {
	switch n := headers[FailuresHeader].(type) {
	case int:
		return n
	case int8:
		return int(n)
	case int16:
		return int(n)
	case int32:
		return int(n)
	case int64:
		return int(n)
	case uint8:
		return int(n)
	case uint16:
		return int(n)
	case uint32:
		return int(n)
	}
	return 0
}

// Fail ends a delivery of q that its handler could not process, because of
// cause. The message goes to the next retry queue of q, to come back to q
// after its delay; or, when cause is Permanent or the retries of q are
// spent, to the dead letter queue of q. The copy keeps the body and the
// properties, with FailuresHeader and ErrorHeader set. Only after the broker
// confirms the copy is the delivery acked, so the message is never lost; if
// the ack then fails, the broker delivers it again and it is in two places,
// which a consumer that tells duplicates apart by MessageId ignores.
//
// On an error, the delivery is not acked: nack it with requeue, so it is
// tried again.
func (c *Conn) Fail(ctx context.Context, q Queue, d amqp.Delivery, cause error) (Outcome, error) {
	failed := failures(d.Headers)
	target, outcome := DeadLetterQueue(q.Name), DeadLettered
	if !IsPermanent(cause) && failed < len(q.Retry) {
		target, outcome = RetryQueue(q.Name, q.Retry[failed]), Retried
	}

	// the default exchange drops a message for a queue that does not exist,
	// and confirms it: check first, so the message is not lost
	if err := c.queueExists(target); err != nil {
		return 0, err
	}
	if err := c.PublishConfirmed(ctx, "", target, failedCopy(d, failed+1, cause)); err != nil {
		return 0, fmt.Errorf("amqpx: send to %s: %w", target, err)
	}
	if err := d.Ack(false); err != nil {
		return outcome, fmt.Errorf("amqpx: ack after sending to %s: %w", target, err)
	}
	return outcome, nil
}

// queueExists checks that queue exists, on a channel of its own, since the
// broker closes the channel of a check that fails.
func (c *Conn) queueExists(queue string) error {
	ch, err := c.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	if _, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("amqpx: queue %s: %w", queue, err)
	}
	return nil
}

// failedCopy is the message of d to send to a retry or dead letter queue.
// It leaves out what would make the broker drop or refuse the copy: the
// expiration, the user id, and the x-death headers of earlier
// dead-letterings.
func failedCopy(d amqp.Delivery, failures int, cause error) amqp.Publishing {
	headers := amqp.Table{}
	for k, v := range d.Headers {
		if k == "x-death" || strings.HasPrefix(k, "x-first-death-") || strings.HasPrefix(k, "x-last-death-") {
			continue
		}
		headers[k] = v
	}
	headers[FailuresHeader] = int32(failures)
	reason := cause.Error()
	if len(reason) > maxErrorHeader {
		reason = reason[:maxErrorHeader]
	}
	headers[ErrorHeader] = reason

	return amqp.Publishing{
		Headers:         headers,
		ContentType:     d.ContentType,
		ContentEncoding: d.ContentEncoding,
		DeliveryMode:    d.DeliveryMode,
		Priority:        d.Priority,
		CorrelationId:   d.CorrelationId,
		ReplyTo:         d.ReplyTo,
		MessageId:       d.MessageId,
		Timestamp:       d.Timestamp,
		Type:            d.Type,
		AppId:           d.AppId,
		Body:            d.Body,
	}
}
