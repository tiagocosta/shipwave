//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// tracedLiveTest runs in a project created --with-messaging --with-tracing,
// against a real PostgreSQL, RabbitMQ and Jaeger: an event published in a
// request reaches a consumer, through the outbox and the relay, and its
// handler runs in the trace of the request. It prints the trace id, for the
// e2e test to find the trace in Jaeger.
const tracedLiveTest = `package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"go.opentelemetry.io/otel/trace"
	"tmshop/internal/domain"
	gormdb "tmshop/internal/framework/database"
	"tmshop/internal/framework/config"
	"tmshop/internal/framework/messaging"
	gormrepo "tmshop/internal/framework/repository/gorm"
)

func TestTracedMessagingLive(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "..", ".env"))
	require.NoError(t, err)
	cfg.RabbitMQ.RelayInterval = 50 * time.Millisecond
	app, err := New(cfg)
	require.NoError(t, err)
	require.True(t, app.Tracing.Enabled(), "OTEL_EXPORTER_OTLP_ENDPOINT is set")
	require.NotNil(t, app.Consumers, "RABBITMQ_URL is set")
	ctx := context.Background()

	q := amqpx.Queue{
		Name:     "tmshop.live",
		Bindings: []amqpx.Binding{ {Exchange: messaging.EventsExchange, Key: "orders.*"} },
	}
	ch, err := app.Broker.Channel()
	require.NoError(t, err)
	require.NoError(t, amqpx.DeclareQueue(ch, q))
	require.NoError(t, ch.Close())

	handled := make(chan trace.SpanContext, 1)
	app.Consumers.Handle(q, messaging.HandlerFunc(func(ctx context.Context, _ amqp.Delivery) error {
		handled <- trace.SpanContextFromContext(ctx)
		return nil
	}))
	served := make(chan error, 1)
	go func() { served <- app.Consumers.Serve() }()
	relayCtx, stop := context.WithCancel(ctx)
	relayed := make(chan struct{})
	go func() {
		app.Relay.Start(relayCtx)
		close(relayed)
	}()

	// the request that publishes the event
	requestCtx, request := app.Tracing.Tracer("live").Start(ctx, "live request")
	transactor := gormrepo.NewTransactor(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool, app.Tracing))
	require.NoError(t, transactor.WithinTransaction(requestCtx, func(ctx context.Context) error {
		return app.Events.Publish(ctx, domain.OrderPaid{OrderID: 1})
	}))
	request.End()

	select {
	case sc := <-handled:
		require.Equal(t, request.SpanContext().TraceID(), sc.TraceID(), "the handler runs in the trace of the request")
		require.NotEqual(t, request.SpanContext().SpanID(), sc.SpanID(), "in the span of its processing")
	case <-time.After(15 * time.Second):
		t.Fatal("the event did not reach the consumer")
	}
	var traceParent string
	require.NoError(t, app.DB.Pool.QueryRow("SELECT trace_parent FROM outbox").Scan(&traceParent))
	require.Equal(t, "00-"+request.SpanContext().TraceID().String()+"-"+request.SpanContext().SpanID().String()+"-01", traceParent)

	stop()
	<-relayed
	app.Shutdown(ctx) // sends the spans
	require.NoError(t, <-served)
	fmt.Println("TRACE_ID=" + request.SpanContext().TraceID().String())
}
`

// TestTracedMessagingLive runs tracedLiveTest in a project created
// --with-messaging --with-tracing, then finds its trace in Jaeger: the
// request, its INSERT into the outbox, the publishing of the event (a child
// of the request) and its processing (a child of the publishing), with the
// queries of the consumer. PostgreSQL, RabbitMQ and Jaeger run in
// containers: the test is skipped without Docker.
func (suite *e2eTestSuite) TestTracedMessagingLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	dir := filepath.Join(suite.workDir, "tmshop")
	res := suite.shipwaveCli(suite.workDir, "new", "tmshop", "--with-messaging", "--with-tracing", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(dir, res.out)
	suite.T().Cleanup(func() { _ = os.RemoveAll(dir) })
	otlp, query := suite.jaeger()
	env := append(suite.liveServices("tmshop")("tmshop"), "OTEL_EXPORTER_OTLP_ENDPOINT="+otlp, "OTEL_SERVICE_NAME=tmshop-e2e")

	res = suite.execEnv(dir, env, suite.cli, "migrate", "up")
	suite.Require().Zero(res.code, res.out)
	suite.withOrderPaid(dir)
	testFile := filepath.Join(dir, "internal/framework/engine/messaging_live_test.go")
	suite.Require().NoError(os.WriteFile(testFile, []byte(tracedLiveTest), 0o644))

	res = suite.execEnv(dir, env, suite.realGo, "test", "-count=1", "-run", "^TestTracedMessagingLive$", "-v", "./internal/framework/engine/")
	suite.Require().Zero(res.code, res.out)
	match := regexp.MustCompile(`TRACE_ID=([0-9a-f]{32})`).FindStringSubmatch(res.out)
	suite.Require().NotNil(match, res.out)

	// the names of the spans of the trace, and the name of the parent of each
	var trace jaegerTrace
	parents := map[string]string{}
	suite.Require().Eventually(func() bool {
		trace = suite.jaegerTrace(query, match[1])
		names := map[string]string{}
		for _, span := range trace.Spans {
			names[span.SpanID] = span.OperationName
		}
		parents = map[string]string{}
		for _, span := range trace.Spans {
			parent := ""
			if len(span.References) > 0 {
				parent = names[span.References[0].SpanID]
			}
			parents[span.OperationName] = parent
		}
		_, done := parents["INSERT inbox"]
		return done
	}, 30*time.Second, 250*time.Millisecond, "the trace did not reach Jaeger: %v", parents)
	suite.Equal("", parents["live request"])
	suite.Equal("live request", parents["INSERT outbox"], "the event is stored in the request")
	suite.Equal("live request", parents["publish orders.paid"], "the relay continues the trace of the request")
	suite.Equal("publish orders.paid", parents["process tmshop.live"], "the consumer continues the trace of the publishing")
	suite.Equal("process tmshop.live", parents["INSERT inbox"], "the queries of the consumer are in its trace")
	suite.NotContains(parents, "SELECT outbox", "the polling of the relay is not traced")
}
