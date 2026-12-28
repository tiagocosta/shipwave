package gormlog

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type user struct {
	ID    int64
	Email string
}

type gormlogTestSuite struct {
	suite.Suite
	log  *slog.Logger
	logs *logtest.Recorder
}

func TestGormlogTestSuite(t *testing.T) {
	suite.Run(t, new(gormlogTestSuite))
}

func (suite *gormlogTestSuite) SetupTest() {
	suite.log, suite.logs = logtest.New()
}

// open opens GORM with the logger on a PostgreSQL pool where nothing
// listens: the dry runs build the SQL without a database, and the real
// queries fail. Each query takes delay more, as a slow database would.
func (suite *gormlogTestSuite) open(dialector func(*sql.DB) gorm.Dialector, driver, dsn string, log logger.Interface, delay time.Duration) *gorm.DB {
	pool, err := sql.Open(driver, dsn)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = pool.Close() })
	db, err := gorm.Open(dialector(pool), &gorm.Config{DisableAutomaticPing: true, Logger: log})
	suite.Require().NoError(err)
	suite.Require().NoError(db.Callback().Query().Before("gorm:query").Register("test:delay", func(*gorm.DB) { time.Sleep(delay) }))
	return db
}

func postgresDB(pool *sql.DB) gorm.Dialector { return postgres.New(postgres.Config{Conn: pool}) }

func mysqlDB(pool *sql.DB) gorm.Dialector {
	return mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true})
}

const pgDSN = "postgres://app:secret@127.0.0.1:1/app?connect_timeout=1"

// request is the context of a request, whose log scope has its id.
func request() context.Context {
	return logx.NewScope(context.Background(), slog.String("request_id", "r-1"))
}

func (suite *gormlogTestSuite) Test_GivenASlowQuery_WhenRun_ThenItIsLoggedWithItsPlaceholdersButNotItsValues() {
	for _, c := range []struct {
		dialector func(*sql.DB) gorm.Dialector
		driver    string
		dsn       string
		sql       string
	}{
		{postgresDB, "pgx", pgDSN, `SELECT * FROM "users" WHERE email = $1`},
		{mysqlDB, "mysql", "app:secret@tcp(127.0.0.1:1)/app", "SELECT * FROM `users` WHERE email = ?"},
	} {
		suite.Run(c.driver, func() {
			suite.SetupTest()
			db := suite.open(c.dialector, c.driver, c.dsn, New(suite.log, time.Millisecond), 5*time.Millisecond)

			var users []user
			suite.Require().NoError(db.WithContext(request()).Session(&gorm.Session{DryRun: true}).
				Where("email = ?", "ana@example.com").Find(&users).Error)

			record, ok := suite.logs.Find("slow query")
			suite.Require().True(ok)
			suite.Equal(slog.LevelWarn, record.Level)
			suite.Equal(c.sql, record.Attrs["sql"])
			suite.GreaterOrEqual(record.Attrs["duration_ms"], 5.0)
			suite.Contains(record.Attrs, "rows")
			suite.Equal("r-1", record.Attrs["request_id"], "the ids of the query's context")
			for key, value := range record.Attrs {
				suite.NotContains(fmt.Sprint(value), "ana@example.com", key)
			}
		})
	}
}

func (suite *gormlogTestSuite) Test_GivenAFastQuery_WhenRun_ThenNothingIsLogged() {
	db := suite.open(postgresDB, "pgx", pgDSN, New(suite.log, time.Hour), 0)

	var users []user
	suite.Require().NoError(db.Session(&gorm.Session{DryRun: true}).Find(&users).Error)

	suite.Empty(suite.logs.Records())
}

func (suite *gormlogTestSuite) Test_GivenNoThreshold_WhenASlowQueryRuns_ThenNothingIsLogged() {
	db := suite.open(postgresDB, "pgx", pgDSN, New(suite.log, 0), 5*time.Millisecond)

	var users []user
	suite.Require().NoError(db.Session(&gorm.Session{DryRun: true}).Find(&users).Error)

	suite.Empty(suite.logs.Records())
}

// The error goes to the caller, which answers it or logs it: GORM does not
// log it too, with a message that may quote a value.
func (suite *gormlogTestSuite) Test_GivenAFailedSlowQuery_WhenRun_ThenNothingIsLogged() {
	db := suite.open(postgresDB, "pgx", pgDSN, New(suite.log, time.Millisecond), 5*time.Millisecond)

	var users []user
	suite.Require().Error(db.WithContext(request()).Where("email = ?", "ana@example.com").Find(&users).Error)

	suite.Empty(suite.logs.Records())
}

func (suite *gormlogTestSuite) Test_GivenSilent_WhenASlowQueryRuns_ThenNothingIsLogged() {
	db := suite.open(postgresDB, "pgx", pgDSN, New(suite.log, time.Millisecond).LogMode(logger.Silent), 5*time.Millisecond)

	var users []user
	suite.Require().NoError(db.Session(&gorm.Session{DryRun: true}).Find(&users).Error)

	suite.Empty(suite.logs.Records())
}

func (suite *gormlogTestSuite) Test_GivenTheMessagesOfGorm_WhenLogged_ThenAtTheirLevel() {
	log := New(suite.log, 0)
	ctx := request()

	log.Info(ctx, "info %d", 1)
	log.Warn(ctx, "warn %d", 2)
	log.Error(ctx, "error %d", 3)
	log.LogMode(logger.Error).Warn(ctx, "dropped")
	log.LogMode(logger.Info).Info(ctx, "shown %s", "now")

	suite.Equal([]string{"warn 2", "error 3", "shown now"}, suite.logs.Messages())
	records := suite.logs.Records()
	suite.Equal(slog.LevelWarn, records[0].Level)
	suite.Equal(slog.LevelError, records[1].Level)
	suite.Equal(slog.LevelDebug, records[2].Level)
	suite.Equal("r-1", records[1].Attrs["request_id"])
}

// Without a logger, it logs to slog's default one at the time of the record,
// the one cmd/main.go sets.
func (suite *gormlogTestSuite) Test_GivenNoLogger_WhenLogging_ThenTheDefaultOneGetsIt() {
	log := New(nil, 0)
	previous := slog.Default()
	slog.SetDefault(suite.log)
	defer slog.SetDefault(previous)

	log.Warn(context.Background(), "to the default")

	suite.Equal([]string{"to the default"}, suite.logs.Messages())
}
