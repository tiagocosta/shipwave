package tracexgorm

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type user struct {
	ID    int64
	Email string
}

type tracexgormTestSuite struct {
	suite.Suite
	spans    *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
	pool     *sql.DB
	db       *gorm.DB
}

func TestTracexgormTestSuite(t *testing.T) {
	suite.Run(t, new(tracexgormTestSuite))
}

// SetupTest opens GORM with the plugin on a PostgreSQL pool where nothing
// listens: the dry runs build the SQL without a database, and the real
// queries fail.
func (suite *tracexgormTestSuite) SetupTest() {
	suite.spans = tracetest.NewSpanRecorder()
	suite.provider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(suite.spans))
	var err error
	suite.pool, err = sql.Open("pgx", "postgres://app:secret@127.0.0.1:1/app?connect_timeout=1")
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = suite.pool.Close() })
	suite.db = suite.open(postgres.New(postgres.Config{Conn: suite.pool}))
}

func (suite *tracexgormTestSuite) open(dialector gorm.Dialector) *gorm.DB {
	db, err := gorm.Open(dialector, &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
	suite.Require().NoError(err)
	suite.Require().NoError(db.Use(Plugin(suite.provider)))
	return db
}

// inRequest returns the context of a request's span.
func (suite *tracexgormTestSuite) inRequest() context.Context {
	ctx, span := suite.provider.Tracer("test").Start(context.Background(), "request")
	suite.T().Cleanup(func() { span.End() })
	return ctx
}

func (suite *tracexgormTestSuite) dryRun(ctx context.Context) *gorm.DB {
	return suite.db.WithContext(ctx).Session(&gorm.Session{DryRun: true, SkipDefaultTransaction: true})
}

// only returns the one span ended, with its attributes.
func (suite *tracexgormTestSuite) only() (sdktrace.ReadOnlySpan, map[attribute.Key]string) {
	suite.Require().Len(suite.spans.Ended(), 1)
	span := suite.spans.Ended()[0]
	attrs := map[attribute.Key]string{}
	for _, kv := range span.Attributes() {
		attrs[kv.Key] = kv.Value.Emit()
	}
	return span, attrs
}

func (suite *tracexgormTestSuite) Test_GivenAQueryOfARequest_WhenRun_ThenItIsAChildSpanWithTheSQLButNotTheValues() {
	var users []user
	suite.Require().NoError(suite.dryRun(suite.inRequest()).Where("email = ?", "ana@example.com").Find(&users).Error)

	span, attrs := suite.only()
	suite.Equal("SELECT users", span.Name())
	suite.Equal(trace.SpanKindClient, span.SpanKind())
	suite.True(span.Parent().IsValid())
	suite.Equal(`SELECT * FROM "users" WHERE email = $1`, attrs["db.query.text"])
	suite.Equal("postgresql", attrs["db.system.name"])
	suite.Equal("SELECT", attrs["db.operation.name"])
	suite.Equal("users", attrs["db.collection.name"])
	for key, value := range attrs {
		suite.NotContains(value, "ana@example.com", key)
	}
	suite.Equal(codes.Unset, span.Status().Code)
}

func (suite *tracexgormTestSuite) Test_GivenEachOperation_WhenRun_ThenTheSpanIsNamedAfterIt() {
	ctx := suite.inRequest()
	db := suite.dryRun(ctx)
	ana := user{ID: 1, Email: "ana@example.com"}

	suite.Require().NoError(db.Create(&ana).Error)
	suite.Require().NoError(db.Model(&ana).Update("email", "bia@example.com").Error)
	suite.Require().NoError(db.Delete(&ana).Error)
	suite.Require().NoError(db.Exec("UPDATE users SET email = ? WHERE id = ?", "x@example.com", 1).Error)
	_ = db.Raw("select count(*) from users").Row()

	var names []string
	for _, span := range suite.spans.Ended() {
		names = append(names, span.Name())
	}
	suite.Equal([]string{"INSERT users", "UPDATE users", "DELETE users", "UPDATE", "SELECT"}, names,
		"a raw query has no table of the model")
}

func (suite *tracexgormTestSuite) Test_GivenAQueryOutsideARequest_WhenRun_ThenItIsNotTraced() {
	var users []user
	suite.Require().NoError(suite.dryRun(context.Background()).Find(&users).Error)

	suite.Empty(suite.spans.Ended())
}

func (suite *tracexgormTestSuite) Test_GivenTheDatabaseDown_WhenAQueryRuns_ThenTheSpanIsAnError() {
	var users []user
	suite.Require().Error(suite.db.WithContext(suite.inRequest()).Find(&users).Error)

	span, attrs := suite.only()
	suite.Equal(codes.Error, span.Status().Code)
	suite.Equal("query failed", span.Status().Description)
	suite.NotEmpty(attrs["error.type"])
}

// failWith makes the queries fail with err, as the database would.
func (suite *tracexgormTestSuite) failWith(err error) {
	suite.Require().NoError(suite.db.Callback().Query().Before("gorm:query").Register("test:fail", func(tx *gorm.DB) {
		_ = tx.AddError(err)
	}))
}

// The message of an error of the database may quote a value: the span has
// its type and SQLSTATE only.
func (suite *tracexgormTestSuite) Test_GivenAnErrorThatQuotesAValue_WhenAQueryFails_ThenTheSpanHasItsCodeButNotItsMessage() {
	suite.failWith(&pgconn.PgError{Code: "23505", Message: "duplicate key value: ana@example.com"})

	var users []user
	suite.Require().Error(suite.dryRun(suite.inRequest()).Find(&users).Error)

	span, attrs := suite.only()
	suite.Equal(codes.Error, span.Status().Code)
	suite.Equal("*pgconn.PgError", attrs["error.type"])
	suite.Equal("23505", attrs["db.response.status_code"])
	for key, value := range attrs {
		suite.NotContains(value, "ana@example.com", key)
	}
	suite.NotContains(span.Status().Description, "ana@example.com")
	suite.Empty(span.Events(), "no error event with the message")
}

func (suite *tracexgormTestSuite) Test_GivenNoRecord_WhenAQueryFindsNone_ThenTheSpanIsNotAnError() {
	for _, err := range []error{gorm.ErrRecordNotFound, sql.ErrNoRows} {
		suite.Run(err.Error(), func() {
			suite.SetupTest()
			suite.failWith(err)

			var users []user
			suite.Require().True(errors.Is(suite.dryRun(suite.inRequest()).Find(&users).Error, err))

			span, attrs := suite.only()
			suite.Equal(codes.Unset, span.Status().Code)
			suite.NotContains(attrs, attribute.Key("error.type"))
		})
	}
}

func (suite *tracexgormTestSuite) Test_GivenMySQL_WhenAQueryRuns_ThenTheSystemIsMySQL() {
	pool, err := sql.Open("mysql", "app:secret@tcp(127.0.0.1:1)/app")
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = pool.Close() })
	db := suite.open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}))

	var users []user
	suite.Require().NoError(db.WithContext(suite.inRequest()).Session(&gorm.Session{DryRun: true, SkipDefaultTransaction: true}).Find(&users).Error)

	_, attrs := suite.only()
	suite.Equal("mysql", attrs["db.system.name"])
	suite.True(strings.HasPrefix(attrs["db.query.text"], "SELECT * FROM `users`"))
}

func (suite *tracexgormTestSuite) Test_GivenThePluginTwice_WhenUse_ThenFails() {
	suite.Error(suite.db.Use(Plugin(suite.provider)), "GORM refuses a plugin it already has")
}
