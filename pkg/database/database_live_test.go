package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// These tests open each database as the apps do, with the DSN and the
// migrate URL of Settings, on a real server in a container (testcontainers):
// the images of the repository tests of the generated projects. They are
// skipped without Docker.

const (
	liveDatabase = "test"
	// liveAdmin is the user the container starts with, and the one that
	// creates liveUser: the entrypoint of the MySQL image does not escape a
	// quote in the password it is given.
	liveAdmin         = "root"
	liveAdminPassword = "admin"
	liveUser          = "shipwave"
	// livePassword has the characters a DSN or a URL could take for its own:
	// a space, quotes, a backslash, @, /, ? and #.
	livePassword = `p@ss w'o\rd/?#"`
)

// liveDatabaseTestSuite runs on one server, of dbType.
type liveDatabaseTestSuite struct {
	suite.Suite
	dbType   string
	ctx      context.Context
	settings Settings
	admin    Settings
	db       *Database
}

func TestPostgresLiveTestSuite(t *testing.T) {
	suite.Run(t, &liveDatabaseTestSuite{dbType: Postgres})
}

func TestMysqlLiveTestSuite(t *testing.T) {
	suite.Run(t, &liveDatabaseTestSuite{dbType: Mysql})
}

func TestMariaDBLiveTestSuite(t *testing.T) {
	suite.Run(t, &liveDatabaseTestSuite{dbType: MariaDB})
}

func (suite *liveDatabaseTestSuite) SetupSuite() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	suite.ctx = context.Background()

	container, port, err := suite.run()
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	host, err := container.Host(suite.ctx)
	suite.Require().NoError(err)
	mapped, err := container.MappedPort(suite.ctx, port)
	suite.Require().NoError(err)

	admin := Settings{
		Type:     suite.dbType,
		Host:     host,
		Port:     mapped.Port(),
		User:     liveAdmin,
		Password: liveAdminPassword,
		Name:     liveDatabase,
	}
	if suite.dbType == Postgres {
		admin.User = "postgres"
		admin.SSLMode = "disable"
	}
	suite.createUser(admin)
	suite.admin = admin
	suite.settings = admin
	suite.settings.User, suite.settings.Password = liveUser, livePassword
}

// createUser creates liveUser, with livePassword, owner of the database.
func (suite *liveDatabaseTestSuite) createUser(admin Settings) {
	db, err := OpenDB(admin, "gorm")
	suite.Require().NoError(err)
	defer db.Pool.Close()

	var statements []string
	if suite.dbType == Postgres {
		// standard_conforming_strings: only the quote is escaped
		password := strings.ReplaceAll(livePassword, "'", "''")
		statements = []string{
			"CREATE ROLE " + liveUser + " LOGIN PASSWORD '" + password + "'",
			"ALTER DATABASE " + liveDatabase + " OWNER TO " + liveUser,
			// not UTC, so only the timezone of the DSN makes the sessions UTC
			"ALTER DATABASE " + liveDatabase + " SET timezone TO 'America/Sao_Paulo'",
		}
	} else {
		password := strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(livePassword)
		statements = []string{
			"CREATE USER '" + liveUser + "'@'%' IDENTIFIED BY '" + password + "'",
			"GRANT ALL ON " + liveDatabase + ".* TO '" + liveUser + "'@'%'",
		}
	}
	for _, statement := range statements {
		_, err := db.Pool.ExecContext(suite.ctx, statement)
		suite.Require().NoError(err, statement)
	}
}

// run starts the server of the suite, and returns its port in the container.
func (suite *liveDatabaseTestSuite) run() (testcontainers.Container, string, error) {
	switch suite.dbType {
	case Postgres:
		c, err := postgres.Run(suite.ctx, "postgres:18-alpine",
			postgres.WithDatabase(liveDatabase), postgres.WithUsername("postgres"), postgres.WithPassword(liveAdminPassword),
			postgres.BasicWaitStrategies())
		return c, "5432/tcp", err
	case Mysql:
		c, err := mysql.Run(suite.ctx, "mysql:8.4",
			mysql.WithDatabase(liveDatabase), mysql.WithUsername(liveAdmin), mysql.WithPassword(liveAdminPassword))
		return c, "3306/tcp", err
	default:
		c, err := mariadb.Run(suite.ctx, "mariadb:10.6",
			mariadb.WithDatabase(liveDatabase), mariadb.WithUsername(liveAdmin), mariadb.WithPassword(liveAdminPassword))
		return c, "3306/tcp", err
	}
}

func (suite *liveDatabaseTestSuite) TearDownTest() {
	if suite.db != nil {
		suite.NoError(suite.db.Pool.Close())
		suite.db = nil
	}
}

// open opens the database of the suite, as the apps do.
func (suite *liveDatabaseTestSuite) open() *Database {
	db, err := OpenDB(suite.settings, "gorm")
	suite.Require().NoError(err)
	suite.db = db
	return db
}

func (suite *liveDatabaseTestSuite) Test_GivenTheSettings_WhenOpenDB_ThenItConnectsWithThePassword() {
	db := suite.open()

	suite.Equal(suite.dbType, db.DBType)
	suite.Equal("gorm", db.QueryType)
	var one int
	suite.Require().NoError(db.Pool.QueryRowContext(suite.ctx, "SELECT 1").Scan(&one))
	suite.Equal(1, one, "the password went through the DSN as it is")
}

func (suite *liveDatabaseTestSuite) Test_GivenAnOpenDatabase_WhenPing_ThenItAnswers() {
	db := suite.open()

	suite.NoError(db.Ping(suite.ctx))
}

// The readiness of the app pings the database with a deadline: with all the
// connections in use, the ping waits for one until then.
func (suite *liveDatabaseTestSuite) Test_GivenAllTheConnectionsInUse_WhenPingWithADeadline_ThenItFailsAtTheDeadline() {
	db := suite.openWith(Pool{MaxOpen: 1})
	suite.conns(db, 1)
	ctx, cancel := context.WithTimeout(suite.ctx, 100*time.Millisecond)
	defer cancel()

	err := db.Ping(ctx)

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.ErrorContains(err, "database: ")
}

func (suite *liveDatabaseTestSuite) Test_GivenAClosedDatabase_WhenPing_ThenItFails() {
	db := suite.open()
	suite.Require().NoError(db.Pool.Close())
	suite.db = nil

	suite.ErrorContains(db.Ping(suite.ctx), "database: sql: database is closed")
}

func (suite *liveDatabaseTestSuite) Test_GivenTheSettings_WhenOpenDB_ThenTheTimesAreInUTC() {
	db := suite.open()

	if suite.dbType == Postgres {
		var zone string
		suite.Require().NoError(db.Pool.QueryRowContext(suite.ctx, "SHOW timezone").Scan(&zone))
		suite.True(strings.EqualFold("utc", zone), "the session time zone, got %s", zone)
	}
	// a time without its zone, read as one of the session's zone: UTC
	var at time.Time
	suite.Require().NoError(db.Pool.QueryRowContext(suite.ctx,
		"SELECT CAST('2026-12-24 10:30:00' AS "+suite.timestampType()+")").Scan(&at),
		"a time is read as a time.Time")
	suite.True(time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC).Equal(at), "got %s", at)
}

// timestampType is the type of a time the session reads in its zone: on
// Postgres, a timestamptz from a text without a zone; on MySQL and MariaDB, a
// DATETIME, read in the loc of the DSN.
func (suite *liveDatabaseTestSuite) timestampType() string {
	if suite.dbType == Postgres {
		return "TIMESTAMPTZ"
	}
	return "DATETIME"
}

func (suite *liveDatabaseTestSuite) Test_GivenAWrongPassword_WhenOpenDB_ThenItFailsWithoutThePassword() {
	settings := suite.settings
	settings.Password = "not-the-password"

	db, err := OpenDB(settings, "gorm")

	suite.Nil(db)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "failed to connect to "+suite.dbType+" database")
	suite.NotContains(err.Error(), "not-the-password", "the error goes to the logs")
}

// The migrations of "shipwave migrate" run with the migrate URL: a file of
// two statements goes up and down.
func (suite *liveDatabaseTestSuite) Test_GivenTheMigrateURL_WhenAMigrationRunsUpAndDown_ThenItsStatementsRun() {
	dir := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, "1_orders.up.sql"),
		[]byte("CREATE TABLE orders (id INT PRIMARY KEY);\nINSERT INTO orders (id) VALUES (1), (2);\n"), 0o644))
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, "1_orders.down.sql"),
		[]byte("DROP TABLE orders;\n"), 0o644))
	m, err := migrate.New("file://"+dir, suite.settings.MigrateURL())
	suite.Require().NoError(err, "the password went through the URL as it is")
	defer m.Close()
	db := suite.open()

	suite.Require().NoError(m.Up())
	var count int
	suite.Require().NoError(db.Pool.QueryRowContext(suite.ctx, "SELECT count(*) FROM orders").Scan(&count))
	suite.Equal(2, count, "both statements of the file ran")

	suite.Require().NoError(m.Down())
	err = db.Pool.QueryRowContext(suite.ctx, "SELECT count(*) FROM orders").Scan(&count)
	suite.Require().Error(err, "the table is gone")
	suite.False(errors.Is(err, sql.ErrNoRows))
}

// openWith opens the database of the suite with pool.
func (suite *liveDatabaseTestSuite) openWith(pool Pool) *Database {
	suite.settings.Pool = pool
	defer func() { suite.settings.Pool = Pool{} }()
	return suite.open()
}

// conns takes n connections of db, released at the end of the test.
func (suite *liveDatabaseTestSuite) conns(db *Database, n int) []*sql.Conn {
	conns := make([]*sql.Conn, 0, n)
	for range n {
		conn, err := db.Pool.Conn(suite.ctx)
		suite.Require().NoError(err)
		suite.T().Cleanup(func() { _ = conn.Close() })
		conns = append(conns, conn)
	}
	return conns
}

// Past MaxOpen, a query waits for a connection, up to the end of its
// context, instead of opening one more on the server.
func (suite *liveDatabaseTestSuite) Test_GivenAllTheConnectionsInUse_WhenAnotherIsNeeded_ThenItWaitsForOne() {
	db := suite.openWith(Pool{MaxOpen: 2})
	held := suite.conns(db, 2)

	ctx, cancel := context.WithTimeout(suite.ctx, 200*time.Millisecond)
	defer cancel()
	_, err := db.Pool.Conn(ctx)
	suite.Require().ErrorIs(err, context.DeadlineExceeded, "no third connection")
	suite.Equal(2, db.Pool.Stats().OpenConnections)
	suite.Positive(db.Pool.Stats().WaitCount)

	got := make(chan error, 1)
	go func() {
		conn, err := db.Pool.Conn(suite.ctx)
		if err == nil {
			err = conn.Close()
		}
		got <- err
	}()
	suite.Require().NoError(held[0].Close())
	suite.Require().NoError(<-got, "it gets the one released")
	suite.Equal(2, db.Pool.Stats().OpenConnections)
}

func (suite *liveDatabaseTestSuite) Test_GivenMaxIdle_WhenTheConnectionsAreReleased_ThenOnlyMaxIdleStayOpen() {
	db := suite.openWith(Pool{MaxOpen: 3, MaxIdle: 1})

	for _, conn := range suite.conns(db, 3) {
		suite.Require().NoError(conn.Close())
	}

	stats := db.Pool.Stats()
	suite.Equal(1, stats.Idle)
	suite.Equal(int64(2), stats.MaxIdleClosed)
}

func (suite *liveDatabaseTestSuite) Test_GivenMaxLifetime_WhenAConnectionIsOlder_ThenItIsReplaced() {
	db := suite.openWith(Pool{MaxLifetime: 100 * time.Millisecond})

	suite.Eventually(func() bool {
		suite.Require().NoError(db.Pool.PingContext(suite.ctx))
		return db.Pool.Stats().MaxLifetimeClosed > 0
	}, 5*time.Second, 50*time.Millisecond)
}

func (suite *liveDatabaseTestSuite) Test_GivenMaxIdleTime_WhenAConnectionIdlesLonger_ThenItIsClosed() {
	db := suite.openWith(Pool{MaxIdleTime: 100 * time.Millisecond})

	suite.Eventually(func() bool { return db.Pool.Stats().MaxIdleTimeClosed > 0 },
		5*time.Second, 50*time.Millisecond, "the connection of the ping of OpenDB")
}

// exec runs statement as the admin of the server.
func (suite *liveDatabaseTestSuite) exec(statement string) {
	db, err := OpenDB(suite.admin, "gorm")
	suite.Require().NoError(err)
	defer db.Pool.Close()
	_, err = db.Pool.ExecContext(suite.ctx, statement)
	suite.Require().NoError(err, statement)
}

// A server out of connections refuses one more, as max_connections does to
// the replicas of an app with a pool too large for it: the app answers 503.
func (suite *liveDatabaseTestSuite) Test_GivenTheServerOutOfConnections_WhenOneMoreIsOpened_ThenTheErrorIsUnavailable() {
	limit, unlimit := "ALTER ROLE "+liveUser+" CONNECTION LIMIT 1", "ALTER ROLE "+liveUser+" CONNECTION LIMIT -1"
	if suite.dbType != Postgres {
		limit = "ALTER USER '" + liveUser + "'@'%' WITH MAX_USER_CONNECTIONS 1"
		unlimit = "ALTER USER '" + liveUser + "'@'%' WITH MAX_USER_CONNECTIONS 0"
	}
	// before the connections: MySQL counts only those opened with a limit
	suite.exec(limit)
	defer suite.exec(unlimit)
	db := suite.openWith(Pool{MaxOpen: 2})
	suite.conns(db, 1)

	_, err := db.Pool.Conn(suite.ctx)

	suite.Require().Error(err)
	suite.True(IsUnavailable(err), "%v", err)
}

// A query that fails on its own is not the database being unavailable.
func (suite *liveDatabaseTestSuite) Test_GivenAWrongQuery_WhenItFails_ThenTheErrorIsNotUnavailable() {
	db := suite.open()

	_, err := db.Pool.ExecContext(suite.ctx, "SELECT FROM WHERE")

	suite.Require().Error(err)
	suite.False(IsUnavailable(err), "%v", err)
}

// A connection the server ends, as when it restarts, fails the query in it.
func (suite *liveDatabaseTestSuite) Test_GivenTheServerEndsTheConnection_WhenAQueryRunsInIt_ThenTheErrorIsUnavailable() {
	if suite.dbType != Postgres {
		suite.T().Skip("KILL of MySQL and MariaDB: the driver hides it behind a retry of database/sql")
	}
	db := suite.open()
	conn := suite.conns(db, 1)[0]
	var pid int
	suite.Require().NoError(conn.QueryRowContext(suite.ctx, "SELECT pg_backend_pid()").Scan(&pid))
	suite.exec(fmt.Sprintf("SELECT pg_terminate_backend(%d)", pid))

	_, err := conn.ExecContext(suite.ctx, "SELECT 1")

	suite.Require().Error(err)
	suite.True(IsUnavailable(err), "%v", err)
}

// The statement in the doc of DeleteInBatches runs on each database: a batch
// deletes at most its limit of the rows of the condition, and the batches end
// when the rows do.
func (suite *liveDatabaseTestSuite) Test_GivenTheStatementOfTheDoc_WhenDeleteInBatches_ThenEachBatchDeletesUpToItsLimit() {
	db := suite.open()
	_, err := db.Pool.ExecContext(suite.ctx, "CREATE TABLE batch_rows (id INT PRIMARY KEY, expired INT NOT NULL)")
	suite.Require().NoError(err)
	defer db.Pool.ExecContext(suite.ctx, "DROP TABLE batch_rows")
	for id := 1; id <= 30; id++ {
		_, err := db.Pool.ExecContext(suite.ctx, fmt.Sprintf("INSERT INTO batch_rows VALUES (%d, %d)", id, min(id%6, 1)))
		suite.Require().NoError(err)
	}
	statement := "DELETE FROM batch_rows WHERE id IN " +
		"(SELECT id FROM (SELECT id FROM batch_rows WHERE expired = 1 LIMIT ?) AS batch)"
	if suite.dbType == Postgres {
		statement = strings.Replace(statement, "?", "$1", 1)
	}
	var batches []int64

	deleted, err := DeleteInBatches(suite.ctx, 10, time.Second, func(ctx context.Context, limit int) (int64, error) {
		result, err := db.Pool.ExecContext(ctx, statement, limit)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		batches = append(batches, n)
		return n, err
	})

	suite.Require().NoError(err)
	suite.Equal(int64(25), deleted)
	suite.Equal([]int64{10, 10, 5}, batches)
	var left int
	suite.Require().NoError(db.Pool.QueryRowContext(suite.ctx, "SELECT COUNT(*) FROM batch_rows WHERE expired = 0").Scan(&left))
	suite.Equal(5, left, "the rows out of the condition stay")
}
