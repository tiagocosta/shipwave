package app

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/tiagocosta/shipwave/cli/migrations"
	"github.com/tiagocosta/shipwave/pkg/database"
	"golang.org/x/crypto/bcrypt"
)

// The seed of the users of make load runs on a real database of each type,
// after the auth migrations of that type: the same SQL works on all of them,
// adds the users once, active and with the password of the scenarios.
type loadtestSeedTestSuite struct {
	suite.Suite
	dbType string
}

func TestLoadtestSeedTestSuite(t *testing.T) {
	for _, dbType := range []string{database.Postgres, database.Mysql, database.MariaDB} {
		t.Run(dbType, func(t *testing.T) {
			suite.Run(t, &loadtestSeedTestSuite{dbType: dbType})
		})
	}
}

// start starts a database of the type of the suite, until the test ends, and
// returns its settings.
func (suite *loadtestSeedTestSuite) start() database.Settings {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	ctx := context.Background()
	var (
		container testcontainers.Container
		err       error
		port      = "3306/tcp"
	)
	switch suite.dbType {
	case database.Postgres:
		container, err = postgres.Run(ctx, "postgres:16-alpine",
			postgres.WithDatabase("shop"), postgres.WithUsername("shipwave"), postgres.WithPassword("shipwave"),
			postgres.BasicWaitStrategies())
		port = "5432/tcp"
	case database.Mysql:
		container, err = mysql.Run(ctx, "mysql:8.4",
			mysql.WithDatabase("shop"), mysql.WithUsername("shipwave"), mysql.WithPassword("shipwave"))
	default:
		container, err = mariadb.Run(ctx, "mariadb:10.6",
			mariadb.WithDatabase("shop"), mariadb.WithUsername("shipwave"), mariadb.WithPassword("shipwave"))
	}
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	host, err := container.Host(ctx)
	suite.Require().NoError(err)
	mapped, err := container.MappedPort(ctx, port)
	suite.Require().NoError(err)
	return database.Settings{
		Type: suite.dbType, Host: host, Port: mapped.Port(),
		User: "shipwave", Password: "shipwave", Name: "shop", SSLMode: "disable",
	}
}

func (suite *loadtestSeedTestSuite) Test_GivenTheAuthTables_WhenTheSeedRunsTwice_ThenTheUsersAreThereOnce() {
	settings := suite.start()
	cli := newTestCli(suite.T(), "github.com/acme/shop", suite.dbType)
	cli.config.Database = settings
	suite.Require().NoError(cli.createAuthMigrations())
	cli.Migrator = migrations.NewMigrator(cli.RootPath, settings.MigrateURL())
	suite.Require().NoError(cli.ExecuteUpMigrations())
	suite.Require().NoError(cli.createLoadtestFiles("shop", true))
	seed, err := os.ReadFile(filepath.Join(cli.RootPath, "loadtest", "seed", "users.sql"))
	suite.Require().NoError(err)

	db, err := database.OpenDB(settings, "")
	suite.Require().NoError(err)
	defer db.Pool.Close()
	ctx := context.Background()
	// a user of the app before the seed is kept as it is
	_, err = db.Pool.ExecContext(ctx, `INSERT INTO users (first_name, last_name, email, user_active, password)
		VALUES ('Ana', 'Lima', 'load-7@example.com', FALSE, 'x')`)
	suite.Require().NoError(err)

	for range 2 {
		_, err = db.Pool.ExecContext(ctx, string(seed))
		suite.Require().NoError(err)
	}

	var count, active int
	suite.Require().NoError(db.Pool.QueryRowContext(ctx,
		`SELECT COUNT(*), SUM(CASE WHEN user_active THEN 1 ELSE 0 END) FROM users`).Scan(&count, &active))
	suite.Equal(loadtestUsers, count, "each user once")
	suite.Equal(loadtestUsers-1, active, "all active but the user already there")
	for _, email := range []string{"load-1@example.com", "load-10@example.com", "load-1999@example.com"} {
		suite.NoError(db.Pool.QueryRowContext(ctx, `SELECT email FROM users WHERE email = '`+email+`'`).Scan(new(string)), email)
	}

	var password string
	suite.Require().NoError(db.Pool.QueryRowContext(ctx, `SELECT password FROM users WHERE email = 'load-2000@example.com'`).Scan(&password))
	suite.NoError(bcrypt.CompareHashAndPassword([]byte(password), []byte(loadtestPassword)))
	var kept string
	suite.Require().NoError(db.Pool.QueryRowContext(ctx, `SELECT password FROM users WHERE email = 'load-7@example.com'`).Scan(&kept))
	suite.Equal("x", kept)
	for _, email := range []string{"load-0@example.com", "load-2001@example.com"} {
		suite.ErrorIs(db.Pool.QueryRowContext(ctx, `SELECT email FROM users WHERE email = '`+email+`'`).Scan(new(string)),
			sql.ErrNoRows, email)
	}
}
