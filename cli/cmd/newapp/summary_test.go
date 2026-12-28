package newapp

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
)

type summaryTestSuite struct {
	suite.Suite
}

func TestSummaryTestSuite(t *testing.T) {
	suite.Run(t, new(summaryTestSuite))
}

func (suite *summaryTestSuite) print(s summary) string {
	// without colors, as in the other tests of the CLI output
	testutil.CaptureOutput(suite.T())
	buf := &bytes.Buffer{}
	printSummary(buf, s)
	return buf.String()
}

func (suite *summaryTestSuite) TestAllFeatures() {
	out := suite.print(summary{
		folder: "shop", module: "github.com/acme/shop", router: "gin",
		auth: true, grpc: true, messaging: true, tracing: true, metrics: true,
	})

	// with --with-auth the migrations, the outbox's too, are already applied
	suite.Equal(`
Project 'shop' created in ./shop
  module    github.com/acme/shop
  router    gin
  features  auth, gRPC, messaging, tracing, metrics

Next steps:
  cd shop
  docker compose up -d  # starts the database, Redis, RabbitMQ, Jaeger and Prometheus
  go run ./cmd          # starts the app
  make test             # runs the tests
`, out)
}

func (suite *summaryTestSuite) TestMessagingWithoutAuth() {
	out := suite.print(summary{folder: "shop", module: "shop", router: "std", messaging: true})

	suite.Contains(out, "  features  messaging\n")
	suite.Contains(out, "  docker compose up -d  # starts the database, Redis and RabbitMQ\n")
	suite.Contains(out, "  shipwave migrate up   # creates the outbox tables\n")
}

func (suite *summaryTestSuite) TestNoFeatures() {
	out := suite.print(summary{folder: "shop", module: "shop", router: "std"})

	suite.NotContains(out, "features")
	suite.NotContains(out, "migrate", "the base project has no migrations")
	suite.Contains(out, "# starts the database and Redis\n")
}

func (suite *summaryTestSuite) TestServicesOfEachFlag() {
	for _, tc := range []struct {
		s    summary
		want string
	}{
		{summary{tracing: true}, "the database, Redis and Jaeger"},
		{summary{metrics: true}, "the database, Redis and Prometheus"},
		{summary{messaging: true, metrics: true}, "the database, Redis, RabbitMQ and Prometheus"},
		{summary{auth: true, grpc: true}, "the database and Redis"},
	} {
		suite.Equal(tc.want, tc.s.services(), "%+v", tc.s)
	}
}
