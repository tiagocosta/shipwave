package database

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

// These tests need no server; the ones on real databases are in
// database_live_test.go.

type databaseTestSuite struct {
	suite.Suite
}

func TestDatabaseTestSuite(t *testing.T) {
	suite.Run(t, new(databaseTestSuite))
}

// unreachable are the settings of a database of dbType on a closed port, so
// the connection fails fast.
func unreachable(dbType string) Settings {
	return Settings{Type: dbType, Host: "127.0.0.1", Port: "1", User: "shipwave", Password: "secret-password", Name: "shipwave", SSLMode: "disable"}
}

func (suite *databaseTestSuite) assertOpenFails(s Settings, errMsg string) {
	db, err := OpenDB(s, "gorm")

	suite.Nil(db)
	suite.Require().Error(err)
	suite.Contains(err.Error(), errMsg)
	if s.Password != "" {
		suite.NotContains(err.Error(), s.Password, "the error goes to the logs")
	}
}

func (suite *databaseTestSuite) TestOpenDBUnsupportedType() {
	suite.assertOpenFails(Settings{Type: "sqlite"}, `unsupported database type "sqlite"`)
}

func (suite *databaseTestSuite) TestOpenDBEmptyType() {
	suite.assertOpenFails(Settings{}, `unsupported database type ""`)
}

func (suite *databaseTestSuite) TestOpenDBPostgresInvalidSettings() {
	s := unreachable(Postgres)
	s.Port = "not-a-number"

	suite.assertOpenFails(s, "invalid postgres settings")
}

func (suite *databaseTestSuite) TestOpenDBUnreachable() {
	for _, dbType := range []string{Postgres, Mysql, MariaDB} {
		suite.assertOpenFails(unreachable(dbType), "failed to connect to "+dbType+" database")
	}
}

func (suite *databaseTestSuite) Test_GivenTheDefaultPool_ThenItHasTheLimitsOfTheApps() {
	suite.Equal(Pool{MaxOpen: 25, MaxIdle: 25, MaxLifetime: 30 * time.Minute, MaxIdleTime: time.Minute}, DefaultPool())
}

// sql.Open does not connect: the pool is checked without a server.
func (suite *databaseTestSuite) pool(p Pool) *sql.DB {
	db, err := sql.Open("mysql", unreachable(Mysql).DSN())
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = db.Close() })
	p.apply(db)
	return db
}

func (suite *databaseTestSuite) Test_GivenAPool_WhenApplied_ThenTheOpenConnectionsAreLimited() {
	suite.Equal(7, suite.pool(Pool{MaxOpen: 7}).Stats().MaxOpenConnections)
}

func (suite *databaseTestSuite) Test_GivenAZeroPool_WhenApplied_ThenDatabaseSQLKeepsItsDefaults() {
	suite.Equal(0, suite.pool(Pool{}).Stats().MaxOpenConnections, "no limit, as database/sql")
}
