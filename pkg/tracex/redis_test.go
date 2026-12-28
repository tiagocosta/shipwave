package tracex

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type redisTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
	rdb      *redis.Client
}

func TestRedisTestSuite(t *testing.T) {
	suite.Run(t, new(redisTestSuite))
}

func (suite *redisTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))
	server := miniredis.RunT(suite.T())
	suite.rdb = redis.NewClient(&redis.Options{Addr: server.Addr()})
	suite.T().Cleanup(func() { _ = suite.rdb.Close() })
	suite.Require().NoError(Redis(suite.rdb, suite.provider))
}

// inRequest returns the context of a request's span, ended when the test ends.
func (suite *redisTestSuite) inRequest() context.Context {
	ctx, span := suite.provider.Tracer("test").Start(context.Background(), "request")
	suite.T().Cleanup(func() { span.End() })
	return ctx
}

func (suite *redisTestSuite) Test_GivenACommandOfARequest_WhenRun_ThenItIsAChildSpanWithoutItsArguments() {
	ctx := suite.inRequest()

	suite.Require().NoError(suite.rdb.Set(ctx, "user:42:email", "ana@example.com", 0).Err())

	suite.Require().Len(suite.spans.Ended(), 1, "the command, and no dial")
	span := suite.spans.Ended()[0]
	suite.Equal("set", span.Name())
	suite.True(span.Parent().IsValid())
	for _, kv := range span.Attributes() {
		value := kv.Value.Emit()
		suite.False(strings.Contains(value, "ana@example.com") || strings.Contains(value, "user:42"),
			"%s=%s: no key or value", kv.Key, value)
		suite.NotContains(string(kv.Key), "code.", "no caller")
	}
}

func (suite *redisTestSuite) Test_GivenACommandOutsideARequest_WhenRun_ThenItIsNotTraced() {
	suite.Require().NoError(suite.rdb.Set(context.Background(), "k", "v", 0).Err())

	suite.Empty(suite.spans.Ended())
}

func (suite *redisTestSuite) Test_GivenAMiss_WhenGet_ThenTheSpanIsNotAnError() {
	suite.Require().ErrorIs(suite.rdb.Get(suite.inRequest(), "missing").Err(), redis.Nil)

	suite.Require().Len(suite.spans.Ended(), 1)
	suite.Equal(codes.Unset, suite.spans.Ended()[0].Status().Code)
}

func (suite *redisTestSuite) Test_GivenAFailedCommand_WhenRun_ThenTheSpanIsAnError() {
	ctx := suite.inRequest()
	suite.Require().NoError(suite.rdb.Set(ctx, "k", "v", 0).Err())

	suite.Require().Error(suite.rdb.LPush(ctx, "k", "x").Err(), "the wrong type")

	suite.Require().Len(suite.spans.Ended(), 2)
	suite.Equal(codes.Error, suite.spans.Ended()[1].Status().Code)
}

func (suite *redisTestSuite) Test_GivenAPipeline_WhenRun_ThenItIsOneSpan() {
	_, err := suite.rdb.Pipelined(suite.inRequest(), func(p redis.Pipeliner) error {
		p.Set(context.Background(), "a", "1", 0)
		p.Get(context.Background(), "a")
		return nil
	})
	suite.Require().NoError(err)

	suite.Require().Len(suite.spans.Ended(), 1)
	suite.Equal("redis.pipeline set get", suite.spans.Ended()[0].Name())
}

// A new connection sends hello (and auth, with a password) and client
// setinfo first: not the app's work, so not traced.
// The setup of a new connection (client setinfo, and select for a DB other
// than 0) is not traced, with either protocol.
func (suite *redisTestSuite) Test_GivenAPassword_WhenTheFirstCommandRuns_ThenOnlyItIsTraced() {
	for _, protocol := range []int{2, 3} {
		suite.Run(fmt.Sprint("RESP", protocol), func() {
			suite.SetupTest()
			server := miniredis.RunT(suite.T())
			server.RequireAuth("s3cret")
			// DB 1: a select joins the setup of the connection
			rdb := redis.NewClient(&redis.Options{Addr: server.Addr(), Password: "s3cret", Protocol: protocol, DB: 1})
			suite.T().Cleanup(func() { _ = rdb.Close() })
			suite.Require().NoError(Redis(rdb, suite.provider))

			suite.Require().NoError(rdb.Ping(suite.inRequest()).Err())

			suite.Require().Len(suite.spans.Ended(), 1)
			suite.Equal("ping", suite.spans.Ended()[0].Name())
		})
	}
}
