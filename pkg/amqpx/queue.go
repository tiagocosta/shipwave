package amqpx

import (
	"errors"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// ErrInvalidQueue is returned by DeclareQueue for a Queue it cannot declare.
var ErrInvalidQueue = errors.New("amqpx: invalid queue")

// QueueType is the type of the queues of a Queue: Classic or Quorum.
type QueueType string

const (
	// Classic queues keep their messages on one node of the broker: when it
	// is down, so are they. The default.
	Classic QueueType = ""
	// Quorum queues replicate their messages on a majority of the nodes of a
	// cluster, so they survive the loss of a node; on one node they work as
	// classic ones. A message delivered more than the delivery limit of the
	// broker (20 by default, in RabbitMQ 4), as one whose handler crashes
	// the app each time, goes to the dead letter queue.
	Quorum QueueType = "quorum"
)

// ParseQueueType reads a queue type as an app configures it: "classic" (or
// empty) or "quorum".
func ParseQueueType(s string) (QueueType, error) {
	switch s {
	case "", "classic":
		return Classic, nil
	case "quorum":
		return Quorum, nil
	}
	return "", fmt.Errorf("amqpx: unknown queue type %q (want classic or quorum)", s)
}

// Queue is a durable queue of a consumer, with its bindings and retries.
type Queue struct {
	// Name of the queue, such as "billing.create-account".
	Name string
	// Bindings route messages from exchanges to the queue.
	Bindings []Binding
	// Retry are the waits before each new attempt of a message that failed:
	// []time.Duration{time.Second, 10 * time.Second} tries a message up to 3
	// times. Empty: a failed message goes to the dead letter queue at once.
	Retry []time.Duration
	// Type is the type of the queue, its dead letter queue and its retry
	// queues. RabbitMQ does not change the type of a queue that exists: the
	// declaration fails until it is deleted, or given a new name.
	Type QueueType
}

// Binding routes the messages of Exchange whose routing key matches Key, such
// as "users.*" on a topic exchange, to a queue.
type Binding struct {
	Exchange string
	Key      string
}

// DeadLetterQueue is the name of the queue that keeps the messages of queue
// that failed for good, for someone to look at: queue + ".dlq".
func DeadLetterQueue(queue string) string {
	return queue + ".dlq"
}

// RetryQueue is the name of the queue where a failed message of queue waits
// delay before going back to it: queue + ".retry." + delay, such as
// "billing.create-account.retry.10s". The delay is in the name because
// RabbitMQ does not change the arguments of a queue that exists: a new delay
// is a new queue.
func RetryQueue(queue string, delay time.Duration) string {
	return queue + ".retry." + delay.String()
}

// queueSpec is a queue to declare, with its arguments.
type queueSpec struct {
	name string
	args amqp.Table
}

// specs returns the queues of q: the queue itself, its dead letter queue, and
// one retry queue per delay. A retry queue holds each message for its delay
// (x-message-ttl) and then dead-letters it, through the default exchange, back
// to the queue.
func (q Queue) specs() ([]queueSpec, error) {
	if q.Name == "" {
		return nil, fmt.Errorf("%w: no name", ErrInvalidQueue)
	}
	if q.Type != Classic && q.Type != Quorum {
		return nil, fmt.Errorf("%w: %s: unknown type %q (want classic or quorum)", ErrInvalidQueue, q.Name, q.Type)
	}
	for _, b := range q.Bindings {
		if b.Exchange == "" {
			return nil, fmt.Errorf("%w: %s: a binding needs an exchange (the default exchange cannot be bound)", ErrInvalidQueue, q.Name)
		}
	}

	specs := []queueSpec{
		{name: q.Name},
		{name: DeadLetterQueue(q.Name)},
	}
	seen := make(map[time.Duration]bool, len(q.Retry))
	for _, delay := range q.Retry {
		if delay < time.Millisecond {
			return nil, fmt.Errorf("%w: %s: retry delay %s is under 1ms", ErrInvalidQueue, q.Name, delay)
		}
		if seen[delay] {
			return nil, fmt.Errorf("%w: %s: retry delay %s given twice", ErrInvalidQueue, q.Name, delay)
		}
		seen[delay] = true
		specs = append(specs, queueSpec{
			name: RetryQueue(q.Name, delay),
			args: amqp.Table{
				"x-message-ttl":             delay.Milliseconds(),
				"x-dead-letter-exchange":    "",
				"x-dead-letter-routing-key": q.Name,
			},
		})
	}
	if q.Type == Quorum {
		for i := range specs {
			if specs[i].args == nil {
				specs[i].args = amqp.Table{}
			}
			specs[i].args["x-queue-type"] = string(Quorum)
		}
		// past the delivery limit, a message goes to the dead letter queue,
		// rather than being dropped
		specs[0].args["x-dead-letter-exchange"] = ""
		specs[0].args["x-dead-letter-routing-key"] = DeadLetterQueue(q.Name)
	}
	return specs, nil
}

// DeclareQueue declares q, its dead letter queue and its retry queues, all
// durable, and binds q to its exchanges, which must exist. It is idempotent:
// call it in a Setup, so a reconnection declares the queues again.
func DeclareQueue(ch *amqp.Channel, q Queue) error {
	specs, err := q.specs()
	if err != nil {
		return err
	}
	for _, s := range specs {
		if _, err := ch.QueueDeclare(s.name, true, false, false, false, s.args); err != nil {
			return fmt.Errorf("amqpx: declare queue %s: %w", s.name, err)
		}
	}
	for _, b := range q.Bindings {
		if err := ch.QueueBind(q.Name, b.Key, b.Exchange, false, nil); err != nil {
			return fmt.Errorf("amqpx: bind queue %s to %s (%s): %w", q.Name, b.Exchange, b.Key, err)
		}
	}
	return nil
}
