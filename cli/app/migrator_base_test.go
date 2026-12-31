package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/tiagocosta/shipwave/cli/migrations"
	"github.com/tiagocosta/shipwave/pkg/database"
)

// These tests cover wiring and error propagation: the migrations themselves
// are tested on real databases in the migrations package. The one that runs a
// migrator runs it on a PostgreSQL container, and is skipped without Docker.
type migratorBaseTestSuite struct {
	suite.Suite
	cli *ShipwaveCli
}

func TestMigratorBaseTestSuite(t *testing.T) {
	suite.Run(t, new(migratorBaseTestSuite))
}

func (suite *migratorBaseTestSuite) SetupTest() {
	suite.cli = &ShipwaveCli{
		RootPath: suite.T().TempDir(),
		config: &projectConfig{AppName: "github.com/acme/shop", Database: database.Settings{
			Type: database.Postgres, Host: "127.0.0.1", Port: "1", User: "shipwave", Name: "shop",
		}},
	}
	suite.cli.Migrator = migrations.NewMigrator(suite.cli.RootPath, "unknown-driver://localhost/db")
}

func (suite *migratorBaseTestSuite) TestInitMigrator() {
	suite.cli.Migrator = nil

	suite.Require().NoError(suite.cli.InitMigrator())

	want := migrations.NewMigrator(suite.cli.RootPath, suite.cli.config.Database.MigrateURL())
	suite.Equal(want, suite.cli.Migrator, "the migrations run on the database of .env")
}

func (suite *migratorBaseTestSuite) TestInitMigratorRejectsAnUnsupportedDatabase() {
	for _, dbType := range []string{"", "sqlite"} {
		suite.cli.Migrator = nil
		suite.cli.config.Database.Type = dbType

		err := suite.cli.InitMigrator()

		suite.ErrorIs(err, ErrUnsupportedDatabase, dbType)
		suite.Contains(err.Error(), "postgres, mysql or mariadb", dbType)
		suite.Contains(err.Error(), `(got "`+dbType+`")`, dbType)
		suite.Nil(suite.cli.Migrator, dbType)
	}
}

func (suite *migratorBaseTestSuite) TestExecuteWithoutMigrator() {
	suite.cli.Migrator = nil

	suite.NotPanics(func() {
		suite.ErrorIs(suite.cli.ExecuteUpMigrations(), ErrMigratorNotInitialized)
		suite.ErrorIs(suite.cli.ExecuteDownMigrations(), ErrMigratorNotInitialized)
		suite.ErrorIs(suite.cli.ExecuteDownAllMigrations(), ErrMigratorNotInitialized)
		suite.ErrorIs(suite.cli.ExecuteRollbackMigrations(1), ErrMigratorNotInitialized)
		_, err := suite.cli.ExecuteForceMigrations()
		suite.ErrorIs(err, ErrMigratorNotInitialized)
		_, err = suite.cli.ExecuteForceVersionMigrations(1)
		suite.ErrorIs(err, ErrMigratorNotInitialized)
		suite.ErrorIs(suite.cli.ResetMigrations(), ErrMigratorNotInitialized)
	})
}

func (suite *migratorBaseTestSuite) TestExecuteUpMigrationsReturnsError() {
	suite.Error(suite.cli.ExecuteUpMigrations())
}

func (suite *migratorBaseTestSuite) TestExecuteDownMigrationsReturnsError() {
	suite.Error(suite.cli.ExecuteDownMigrations())
}

func (suite *migratorBaseTestSuite) TestExecuteDownAllMigrationsReturnsError() {
	suite.Error(suite.cli.ExecuteDownAllMigrations())
}

func (suite *migratorBaseTestSuite) TestExecuteRollbackMigrationsReturnsError() {
	suite.Error(suite.cli.ExecuteRollbackMigrations(2))
}

func (suite *migratorBaseTestSuite) TestExecuteForceMigrationsReturnsError() {
	_, err := suite.cli.ExecuteForceMigrations()
	suite.Error(err)
}

func (suite *migratorBaseTestSuite) Test_GivenAnUnreachableDatabase_WhenExecuteForceVersionMigrations_ThenReturnsError() {
	_, err := suite.cli.ExecuteForceVersionMigrations(1)
	suite.Error(err)
}

func (suite *migratorBaseTestSuite) Test_GivenMigrations_WhenExecuteForceVersionMigrations_ThenTheDatabaseHasThatVersion() {
	dir := filepath.Join(suite.cli.RootPath, "migrations")
	suite.Require().NoError(os.Mkdir(dir, 0o755))
	for _, name := range []string{"1_a", "2_b"} {
		suite.Require().NoError(os.WriteFile(filepath.Join(dir, name+".up.sql"), []byte("SELECT 1;"), 0o644))
		suite.Require().NoError(os.WriteFile(filepath.Join(dir, name+".down.sql"), []byte("SELECT 1;"), 0o644))
	}
	suite.cli.Migrator = migrations.NewMigrator(suite.cli.RootPath, suite.postgres().MigrateURL())

	res, err := suite.cli.ExecuteForceVersionMigrations(1)

	suite.Require().NoError(err)
	suite.Equal(migrations.ForceVersionResult{From: migrations.NilVersion, Version: 1}, res)
}

func (suite *migratorBaseTestSuite) TestResetMigrationsReturnsError() {
	suite.Error(suite.cli.ResetMigrations())
}

// postgres starts a PostgreSQL container, until the test ends, and returns
// its settings.
func (suite *migratorBaseTestSuite) postgres() database.Settings {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	ctx := context.Background()
	container, err := postgres.Run(ctx, "postgres:18-alpine",
		postgres.WithDatabase("shop"), postgres.WithUsername("shipwave"), postgres.WithPassword("shipwave"),
		postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	host, err := container.Host(ctx)
	suite.Require().NoError(err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	suite.Require().NoError(err)
	return database.Settings{
		Type: database.Postgres, Host: host, Port: port.Port(),
		User: "shipwave", Password: "shipwave", Name: "shop", SSLMode: "disable",
	}
}
