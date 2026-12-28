// Package amqpx extends the RabbitMQ client (github.com/rabbitmq/amqp091-go)
// with what is easy to get wrong when building on it: a connection that
// reconnects on its own, publishing that waits for the broker's confirmation,
// consuming that survives the reconnections, and queues with delayed retries
// and a dead letter queue (DeclareQueue, Fail). The app keeps its own code:
// the topology it declares, the outbox relay and the consumers.
package amqpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

var (
	// ErrClosed is returned by a Conn after Close.
	ErrClosed = errors.New("amqpx: connection closed")
	// ErrNotConnected is returned while the connection is down, before it
	// reconnects.
	ErrNotConnected = errors.New("amqpx: not connected to the broker")
	// ErrNotConfirmed is returned when the broker did not take a message: it
	// rejected it (nack), or the channel closed first, as when the exchange
	// does not exist.
	ErrNotConfirmed = errors.New("amqpx: message not confirmed by the broker")
)

// Setup runs on a channel of each new connection, the first one and each
// reconnection, before the connection is used: declare the topology there,
// since a broker that restarted may have lost what was not durable.
type Setup func(ch *amqp.Channel) error

type options struct {
	setups      []Setup
	minBackoff  time.Duration
	maxBackoff  time.Duration
	dialTimeout time.Duration
	heartbeat   time.Duration
	name        string
	log         *slog.Logger
	// jitter gives the wait before a reconnection attempt, from its delay
	jitter func(time.Duration) time.Duration
}

// Option configures Dial.
type Option func(*options)

// WithSetup adds a Setup, run in the order given.
func WithSetup(setup Setup) Option {
	return func(o *options) { o.setups = append(o.setups, setup) }
}

// WithBackoff sets the wait between reconnection attempts: min at first,
// doubling up to max, each one between half of it and all of it, so the
// instances of an app do not all dial a broker that restarts at the same
// time. Default: 500ms up to 5s.
func WithBackoff(min, max time.Duration) Option {
	return func(o *options) { o.minBackoff, o.maxBackoff = min, max }
}

// WithDialTimeout sets how long a connection attempt may take. Default: 5s.
func WithDialTimeout(timeout time.Duration) Option {
	return func(o *options) { o.dialTimeout = timeout }
}

// WithHeartbeat sets the heartbeat interval, which detects a dead connection.
// Default: 10s.
func WithHeartbeat(interval time.Duration) Option {
	return func(o *options) { o.heartbeat = interval }
}

// WithName names the connection, as the management UI shows it.
func WithName(name string) Option {
	return func(o *options) { o.name = name }
}

// WithLog sets the logger of the disconnections and reconnections. Default:
// slog.Default().
func WithLog(l *slog.Logger) Option {
	return func(o *options) { o.log = l }
}

// Conn is a connection to RabbitMQ that reconnects on its own: when the
// connection drops, it dials again with backoff and runs the Setups on the
// new one. Calls made while it is down fail with ErrNotConnected, so a caller
// such as an outbox relay retries later. It is safe for concurrent use.
type Conn struct {
	url  string
	opts options

	mu   sync.Mutex
	conn *amqp.Connection

	// publishing uses one confirm-mode channel, opened on demand; pubMu keeps
	// one publish at a time on it
	pubMu    sync.Mutex
	pubCh    *amqp.Channel
	pubClose chan *amqp.Error

	// reconnected is closed when a new connection is up, its Setups run,
	// and replaced by a new one: the consumers waiting for it consume again
	// at once
	reconnected chan struct{}

	done      chan struct{}
	closeOnce sync.Once
	watching  sync.WaitGroup
}

func defaultOptions() options {
	return options{
		minBackoff:  500 * time.Millisecond,
		maxBackoff:  5 * time.Second,
		dialTimeout: 5 * time.Second,
		heartbeat:   10 * time.Second,
		log:         slog.Default(),
		jitter:      halfToFull,
	}
}

// Dial connects to url (amqp://user:pass@host:5672/vhost) and runs the
// Setups. It fails when the first connection or a Setup fails, so a wrong URL
// or topology stops the app at startup; after that, Conn reconnects on its own.
func Dial(url string, opts ...Option) (*Conn, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	if o.minBackoff <= 0 || o.maxBackoff < o.minBackoff {
		return nil, fmt.Errorf("amqpx: invalid backoff %s to %s", o.minBackoff, o.maxBackoff)
	}

	c := &Conn{url: url, opts: o, done: make(chan struct{})}
	closed, err := c.connect()
	if err != nil {
		return nil, err
	}

	c.watching.Add(1)
	go c.watch(closed)
	return c, nil
}

// connect dials, runs the Setups and makes the new connection the current one.
// It returns the channel that reports when the connection closes.
func (c *Conn) connect() (chan *amqp.Error, error) {
	config := amqp.Config{
		Heartbeat:  c.opts.heartbeat,
		Dial:       amqp.DefaultDial(c.opts.dialTimeout),
		Properties: amqp.NewConnectionProperties(),
	}
	if c.opts.name != "" {
		config.Properties.SetClientConnectionName(c.opts.name)
	}

	conn, err := amqp.DialConfig(c.url, config)
	if err != nil {
		return nil, fmt.Errorf("amqpx: dial: %w", err)
	}
	if err := c.setup(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))

	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		// Close ran during the dial: do not leave this connection open
		_ = conn.Close()
		return nil, ErrClosed
	default:
	}
	c.conn = conn
	if c.reconnected != nil {
		close(c.reconnected)
	}
	c.reconnected = make(chan struct{})
	return closed, nil
}

// reconnection returns a channel closed by the next new connection.
func (c *Conn) reconnection() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reconnected
}

func (c *Conn) setup(conn *amqp.Connection) error {
	for i, setup := range c.opts.setups {
		ch, err := conn.Channel()
		if err != nil {
			return fmt.Errorf("amqpx: setup %d: %w", i, err)
		}
		err = setup(ch)
		// a failed declaration closes the channel itself: ignore that error
		_ = ch.Close()
		if err != nil {
			return fmt.Errorf("amqpx: setup %d: %w", i, err)
		}
	}
	return nil
}

// watch waits for the connection to drop and reconnects, until Close.
func (c *Conn) watch(closed chan *amqp.Error) {
	defer c.watching.Done()
	for {
		select {
		case <-c.done:
			return
		case reason := <-closed:
			if reason == nil {
				// closed by Close
				return
			}
			c.opts.log.Warn("amqpx connection lost", slog.String("reason", reason.Error()))
		}

		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()

		var ok bool
		if closed, ok = c.reconnect(); !ok {
			return
		}
		c.opts.log.Info("amqpx reconnected")
	}
}

// reconnect dials until it succeeds, with backoff, or Close is called.
func (c *Conn) reconnect() (chan *amqp.Error, bool) {
	delay := c.opts.minBackoff
	for {
		timer := time.NewTimer(c.opts.jitter(delay))
		select {
		case <-c.done:
			timer.Stop()
			return nil, false
		case <-timer.C:
		}

		closed, err := c.connect()
		if err == nil {
			return closed, true
		}
		if errors.Is(err, ErrClosed) {
			return nil, false
		}
		delay = nextDelay(delay, c.opts.maxBackoff)
		c.opts.log.Warn("amqpx reconnect failed", slog.Duration("retry_in", delay), slog.Any("error", err))
	}
}

// halfToFull is a random wait between half of d and d.
func halfToFull(d time.Duration) time.Duration {
	return d/2 + rand.N(d/2+1)
}

// nextDelay doubles delay up to max.
func nextDelay(delay, max time.Duration) time.Duration {
	return min(delay*2, max)
}

// Connected tells whether the connection is up.
func (c *Conn) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil && !c.conn.IsClosed()
}

// Ping tells why the connection cannot be used, ErrNotConnected while it
// reconnects or ErrClosed after Close, as the readiness of an app reports it.
// It does not go to the broker: the heartbeats already tell a connection that
// is lost.
func (c *Conn) Ping(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usable()
}

// Channel opens a channel on the current connection, for a consumer. A
// channel does not survive a reconnection: open a new one after it closes.
func (c *Conn) Channel() (*amqp.Channel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.usable(); err != nil {
		return nil, err
	}
	return c.conn.Channel()
}

// usable tells why the current connection cannot be used, if so. c.mu must
// be held.
func (c *Conn) usable() error {
	select {
	case <-c.done:
		return ErrClosed
	default:
	}
	if c.conn == nil || c.conn.IsClosed() {
		return ErrNotConnected
	}
	return nil
}

// PublishConfirmed publishes msg and waits until the broker confirms it took
// it. Only then is the message safe: an outbox relay marks it as published
// after a nil error, and leaves it for the next attempt otherwise. A message
// without a delivery mode is made persistent, so it survives a broker restart
// in a durable queue. A message that no queue is bound to receive is
// confirmed and dropped, as nobody subscribed to it.
func (c *Conn) PublishConfirmed(ctx context.Context, exchange, key string, msg amqp.Publishing) error {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()

	ch, closed, err := c.publishChannel()
	if err != nil {
		return err
	}
	if msg.DeliveryMode == 0 {
		msg.DeliveryMode = amqp.Persistent
	}

	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, msg)
	if err != nil {
		return fmt.Errorf("amqpx: publish: %w", err)
	}
	acked, err := confirm.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !acked {
		return notConfirmed(closed)
	}
	return nil
}

// notConfirmed returns ErrNotConfirmed, with the reason the broker closed the
// channel, if it did, such as an exchange that does not exist.
func notConfirmed(closed chan *amqp.Error) error {
	select {
	case reason, ok := <-closed:
		if ok && reason != nil {
			return fmt.Errorf("%w: %v", ErrNotConfirmed, reason)
		}
	case <-time.After(100 * time.Millisecond):
		// a nack without a closed channel
	}
	return ErrNotConfirmed
}

// publishChannel returns the confirm-mode channel of the publishing, opening
// it when there is none or it closed. c.pubMu must be held.
func (c *Conn) publishChannel() (*amqp.Channel, chan *amqp.Error, error) {
	if c.pubCh != nil && !c.pubCh.IsClosed() {
		return c.pubCh, c.pubClose, nil
	}

	ch, err := c.Channel()
	if err != nil {
		return nil, nil, err
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return nil, nil, fmt.Errorf("amqpx: confirm mode: %w", err)
	}
	c.pubCh = ch
	c.pubClose = ch.NotifyClose(make(chan *amqp.Error, 1))
	return c.pubCh, c.pubClose, nil
}

// Close closes the connection and stops reconnecting. Calls made after it
// fail with ErrClosed.
func (c *Conn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.mu.Lock()
		close(c.done)
		if c.conn != nil {
			err = c.conn.Close()
			c.conn = nil
		}
		c.mu.Unlock()
		c.watching.Wait()
	})
	if errors.Is(err, amqp.ErrClosed) {
		return nil
	}
	return err
}
