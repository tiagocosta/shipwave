package migrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/tiagocosta/shipwave/pkg/database"
)

// These tests run the migrations on real databases, in containers
// (testcontainers), with the migrate URL of database.Settings, as
// "shipwave migrate" does: each test on a new database of its own. They are
// skipped without Docker.

const (
	adminPassword = "admin"
	// firstDatabase is the database the container starts with, where the
	// databases of the tests are created.
	firstDatabase = "shipwave"
)

type migrationsTestSuite struct {
	suite.Suite
	dbType string
	ctx    context.Context
	// admin is the settings of the container, on firstDatabase
	admin    database.Settings
	adminDB  *sql.DB
	settings database.Settings
	db       *sql.DB
	root     string
	mig      *Migrator
}

func TestPostgresMigrationsTestSuite(t *testing.T) {
	suite.Run(t, &migrationsTestSuite{dbType: database.Postgres})
}

func TestMysqlMigrationsTestSuite(t *testing.T) {
	suite.Run(t, &migrationsTestSuite{dbType: database.Mysql})
}

func TestMariaDBMigrationsTestSuite(t *testing.T) {
	suite.Run(t, &migrationsTestSuite{dbType: database.MariaDB})
}

func (suite *migrationsTestSuite) SetupSuite() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	suite.ctx = context.Background()

	container, port, err := suite.run()
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	host, err := container.Host(suite.ctx)
	suite.Require().NoError(err)
	mapped, err := container.MappedPort(suite.ctx, port)
	suite.Require().NoError(err)

	suite.admin = database.Settings{
		Type: suite.dbType, Host: host, Port: mapped.Port(),
		User: "root", Password: adminPassword, Name: firstDatabase,
	}
	if suite.dbType == database.Postgres {
		suite.admin.User, suite.admin.SSLMode = "postgres", "disable"
	}
	suite.adminDB = suite.open(suite.admin)
}

// run starts the server of the suite, and returns its port in the container.
func (suite *migrationsTestSuite) run() (testcontainers.Container, string, error) {
	switch suite.dbType {
	case database.Postgres:
		c, err := postgres.Run(suite.ctx, "postgres:16-alpine",
			postgres.WithDatabase(firstDatabase), postgres.WithUsername("postgres"), postgres.WithPassword(adminPassword),
			postgres.BasicWaitStrategies())
		return c, "5432/tcp", err
	case database.Mysql:
		c, err := mysql.Run(suite.ctx, "mysql:8.4",
			mysql.WithDatabase(firstDatabase), mysql.WithUsername("root"), mysql.WithPassword(adminPassword))
		return c, "3306/tcp", err
	default:
		c, err := mariadb.Run(suite.ctx, "mariadb:10.6",
			mariadb.WithDatabase(firstDatabase), mariadb.WithUsername("root"), mariadb.WithPassword(adminPassword))
		return c, "3306/tcp", err
	}
}

// open opens the database of settings, closed at the end of the test or of
// the suite.
func (suite *migrationsTestSuite) open(settings database.Settings) *sql.DB {
	db, err := database.OpenDB(settings, "")
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = db.Pool.Close() })
	return db.Pool
}

var databases atomic.Int64

// SetupTest creates a project root with three migrations and an empty
// database of its own.
func (suite *migrationsTestSuite) SetupTest() {
	suite.settings = suite.admin
	suite.settings.Name = fmt.Sprintf("test_%d", databases.Add(1))
	_, err := suite.adminDB.ExecContext(suite.ctx, "CREATE DATABASE "+suite.settings.Name)
	suite.Require().NoError(err)
	suite.db = suite.open(suite.settings)

	suite.root = suite.T().TempDir()
	suite.Require().NoError(os.Mkdir(filepath.Join(suite.root, "migrations"), 0o755))
	for i, table := range []string{"cars", "drivers", "races"} {
		suite.writeMigration(i+1, "create_"+table,
			fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", table),
			fmt.Sprintf("DROP TABLE %s;", table),
		)
	}

	suite.mig = NewMigrator(suite.root, suite.settings.MigrateURL())
}

func (suite *migrationsTestSuite) writeMigration(version int, name, up, down string) {
	dir := filepath.Join(suite.root, "migrations")
	base := fmt.Sprintf("%d_%s", version, name)
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, base+".up.sql"), []byte(up), 0o644))
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, base+".down.sql"), []byte(down), 0o644))
}

// version returns the version recorded by golang-migrate, or ok=false when
// no migration is applied.
func (suite *migrationsTestSuite) version() (version int, dirty bool, ok bool) {
	row := suite.db.QueryRowContext(suite.ctx, "SELECT version, dirty FROM schema_migrations LIMIT 1")
	err := row.Scan(&version, &dirty)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, false
	}
	suite.Require().NoError(err)
	return version, dirty, true
}

func (suite *migrationsTestSuite) assertVersion(want int) {
	v, dirty, ok := suite.version()
	suite.Require().True(ok, "expected version %d, got none", want)
	suite.Equal(want, v)
	suite.False(dirty)
}

func (suite *migrationsTestSuite) assertNoVersion() {
	_, _, ok := suite.version()
	suite.False(ok, "expected no applied migration")
}

// tables returns the tables of the database, but the one of golang-migrate.
func (suite *migrationsTestSuite) tables() []string {
	schema := "DATABASE()"
	if suite.dbType == database.Postgres {
		schema = "'public'"
	}
	rows, err := suite.db.QueryContext(suite.ctx, "SELECT table_name FROM information_schema.tables "+
		"WHERE table_schema = "+schema+" AND table_name <> 'schema_migrations' ORDER BY table_name")
	suite.Require().NoError(err)
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		suite.Require().NoError(rows.Scan(&name))
		names = append(names, name)
	}
	suite.Require().NoError(rows.Err())
	return names
}

func (suite *migrationsTestSuite) TestUp() {
	suite.Require().NoError(suite.mig.Up())

	suite.assertVersion(3)
	suite.Equal([]string{"cars", "drivers", "races"}, suite.tables())
}

func (suite *migrationsTestSuite) TestUpWithNoChange() {
	suite.Require().NoError(suite.mig.Up())

	suite.NoError(suite.mig.Up(), "running up on an up-to-date database is not an error")
	suite.assertVersion(3)
}

// emptyMigrations removes the migrations of SetupTest, leaving the
// migrations folder of a new project.
func (suite *migrationsTestSuite) emptyMigrations() {
	dir := filepath.Join(suite.root, "migrations")
	suite.Require().NoError(os.RemoveAll(dir))
	suite.Require().NoError(os.Mkdir(dir, 0o755))
}

func (suite *migrationsTestSuite) Test_GivenNoMigrationYet_WhenUp_ThenNothingIsAppliedAndNoError() {
	suite.emptyMigrations()

	suite.NoError(suite.mig.Up())
	suite.assertNoVersion()
	suite.Empty(suite.tables())

	suite.writeMigration(1, "create_cars", "CREATE TABLE cars (id INTEGER PRIMARY KEY);", "DROP TABLE cars;")
	suite.Require().NoError(suite.mig.Up(), "the first migration is applied once it exists")
	suite.assertVersion(1)
}

func (suite *migrationsTestSuite) Test_GivenADatabaseAtAVersionAndNoMigrationLeft_WhenUp_ThenFails() {
	suite.Require().NoError(suite.mig.Up())
	suite.emptyMigrations()

	suite.Error(suite.mig.Up(), "the folder lost the migrations the database has")
	suite.assertVersion(3)
}

func (suite *migrationsTestSuite) TestUpAppliesOnlyNewMigrations() {
	suite.Require().NoError(suite.mig.Up())
	suite.writeMigration(4, "create_teams", "CREATE TABLE teams (id INTEGER PRIMARY KEY);", "DROP TABLE teams;")

	suite.Require().NoError(suite.mig.Up())

	suite.assertVersion(4)
	suite.Equal([]string{"cars", "drivers", "races", "teams"}, suite.tables())
}

// A migration file has many statements, as the generated ones do: MySQL and
// MariaDB run them with multiStatements, which golang-migrate sets.
func (suite *migrationsTestSuite) Test_GivenAMigrationOfManyStatements_WhenUp_ThenAllRun() {
	suite.writeMigration(4, "create_teams",
		"CREATE TABLE teams (id INTEGER PRIMARY KEY);\nINSERT INTO teams (id) VALUES (1), (2);\nCREATE TABLE coaches (id INTEGER PRIMARY KEY);\n",
		"DROP TABLE coaches;\nDROP TABLE teams;\n")

	suite.Require().NoError(suite.mig.Up())

	suite.assertVersion(4)
	suite.Equal([]string{"cars", "coaches", "drivers", "races", "teams"}, suite.tables())
	var teams int
	suite.Require().NoError(suite.db.QueryRowContext(suite.ctx, "SELECT count(*) FROM teams").Scan(&teams))
	suite.Equal(2, teams)

	suite.Require().NoError(suite.mig.Steps(-1))
	suite.Equal([]string{"cars", "drivers", "races"}, suite.tables(), "the down file of many statements too")
}

func (suite *migrationsTestSuite) TestUpWithInvalidSQL() {
	suite.writeMigration(4, "broken", "CREATE TABLE oops (", "")

	suite.Error(suite.mig.Up())

	v, dirty, ok := suite.version()
	suite.Require().True(ok)
	suite.Equal(4, v)
	suite.True(dirty, "a failed migration leaves the database dirty")
}

func (suite *migrationsTestSuite) TestDownAll() {
	suite.Require().NoError(suite.mig.Up())

	suite.Require().NoError(suite.mig.DownAll())

	suite.assertNoVersion()
	suite.Empty(suite.tables())
}

func (suite *migrationsTestSuite) TestDownAllWithNoChange() {
	suite.NoError(suite.mig.DownAll(), "running down on an empty database is not an error")
	suite.assertNoVersion()
}

func (suite *migrationsTestSuite) TestStepsUp() {
	suite.Require().NoError(suite.mig.Steps(2))

	suite.assertVersion(2)
	suite.Equal([]string{"cars", "drivers"}, suite.tables())
}

func (suite *migrationsTestSuite) TestStepsDown() {
	suite.Require().NoError(suite.mig.Up())

	suite.Require().NoError(suite.mig.Steps(-1))
	suite.assertVersion(2)

	suite.Require().NoError(suite.mig.Steps(-2))
	suite.assertNoVersion()
	suite.Empty(suite.tables())
}

func (suite *migrationsTestSuite) TestStepsBeyondAvailable() {
	suite.Require().NoError(suite.mig.Up())

	suite.Error(suite.mig.Steps(1), "there is no migration left to apply")
	suite.assertVersion(3)
}

func (suite *migrationsTestSuite) TestStepsDownOnEmptyDatabase() {
	suite.Error(suite.mig.Steps(-1), "there is no migration to roll back")
	suite.assertNoVersion()
}

// breakMigration adds migration 4 with invalid SQL and runs Up, leaving the
// database dirty at version 4 with migrations 1 to 3 applied.
func (suite *migrationsTestSuite) breakMigration() {
	suite.writeMigration(4, "create_teams", "CREATE TABLE teams (", "DROP TABLE teams;")
	suite.Require().Error(suite.mig.Up())

	v, dirty, ok := suite.version()
	suite.Require().True(ok)
	suite.Require().Equal(4, v)
	suite.Require().True(dirty)
}

func (suite *migrationsTestSuite) TestForceOnDirtyDatabase() {
	suite.breakMigration()

	res, err := suite.mig.Force()

	suite.Require().NoError(err)
	suite.Equal(ForceResult{Forced: true, DirtyVersion: 4, Version: 3}, res)
	suite.assertVersion(3)
	suite.Equal([]string{"cars", "drivers", "races"}, suite.tables(), "the migrations that succeeded stay applied")
}

func (suite *migrationsTestSuite) TestForceThenUpAfterFixingTheMigration() {
	suite.breakMigration()
	_, err := suite.mig.Force()
	suite.Require().NoError(err)

	suite.writeMigration(4, "create_teams", "CREATE TABLE teams (id INTEGER PRIMARY KEY);", "DROP TABLE teams;")

	suite.Require().NoError(suite.mig.Up(), "only the fixed migration must run again")
	suite.assertVersion(4)
	suite.Equal([]string{"cars", "drivers", "races", "teams"}, suite.tables())
}

func (suite *migrationsTestSuite) TestForceWhenTheFirstMigrationFailed() {
	suite.Require().NoError(os.RemoveAll(filepath.Join(suite.root, "migrations")))
	suite.Require().NoError(os.Mkdir(filepath.Join(suite.root, "migrations"), 0o755))
	suite.writeMigration(1, "create_cars", "CREATE TABLE cars (", "DROP TABLE cars;")
	suite.Require().Error(suite.mig.Up())

	res, err := suite.mig.Force()

	suite.Require().NoError(err)
	suite.Equal(ForceResult{Forced: true, DirtyVersion: 1, Version: NilVersion}, res)
	suite.assertNoVersion()
}

func (suite *migrationsTestSuite) TestForceWhenTheFailedMigrationWasRemoved() {
	suite.breakMigration()
	dir := filepath.Join(suite.root, "migrations")
	suite.Require().NoError(os.Remove(filepath.Join(dir, "4_create_teams.up.sql")))
	suite.Require().NoError(os.Remove(filepath.Join(dir, "4_create_teams.down.sql")))

	res, err := suite.mig.Force()

	suite.Require().NoError(err)
	suite.Equal(ForceResult{Forced: true, DirtyVersion: 4, Version: 3}, res)
	suite.assertVersion(3)
}

func (suite *migrationsTestSuite) TestForceOnCleanDatabase() {
	suite.Require().NoError(suite.mig.Steps(2))

	res, err := suite.mig.Force()

	suite.Require().NoError(err)
	suite.False(res.Forced, "a clean database must be left untouched")
	suite.assertVersion(2)
}

func (suite *migrationsTestSuite) TestForceOnEmptyDatabase() {
	res, err := suite.mig.Force()

	suite.Require().NoError(err)
	suite.False(res.Forced)
	suite.assertNoVersion()
}

// createTablesByHand creates what migrations 1 and 2 create, outside the
// migrations: the database has their tables and no version.
func (suite *migrationsTestSuite) createTablesByHand() {
	for _, table := range []string{"cars", "drivers"} {
		_, err := suite.db.ExecContext(suite.ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY)")
		suite.Require().NoError(err)
	}
}

func (suite *migrationsTestSuite) Test_GivenTablesCreatedByHand_WhenForceVersionThenUp_ThenOnlyTheLaterMigrationsRun() {
	suite.createTablesByHand()

	res, err := suite.mig.ForceVersion(2)

	suite.Require().NoError(err)
	suite.Equal(ForceVersionResult{From: NilVersion, Version: 2}, res)
	suite.assertVersion(2)
	suite.Equal([]string{"cars", "drivers"}, suite.tables(), "no migration ran")

	suite.Require().NoError(suite.mig.Up(), "migrations 1 and 2 must not run again")
	suite.assertVersion(3)
	suite.Equal([]string{"cars", "drivers", "races"}, suite.tables())
}

func (suite *migrationsTestSuite) Test_GivenADirtyDatabase_WhenForceVersionOfTheFailedMigration_ThenItCountsAsApplied() {
	suite.breakMigration()

	res, err := suite.mig.ForceVersion(4)

	suite.Require().NoError(err)
	suite.Equal(ForceVersionResult{From: 4, FromDirty: true, Version: 4}, res)
	suite.assertVersion(4)
	suite.Require().NoError(suite.mig.Up(), "nothing is left to apply")
	suite.assertVersion(4)
}

func (suite *migrationsTestSuite) Test_GivenACleanDatabase_WhenForceAnEarlierVersion_ThenUpAppliesTheMigrationsAfterIt() {
	suite.Require().NoError(suite.mig.Steps(1))

	res, err := suite.mig.ForceVersion(1)
	suite.Require().NoError(err)
	suite.Equal(ForceVersionResult{From: 1, Version: 1}, res)

	res, err = suite.mig.ForceVersion(3)
	suite.Require().NoError(err)
	suite.Equal(ForceVersionResult{From: 1, Version: 3}, res)
	suite.assertVersion(3)
	suite.Equal([]string{"cars"}, suite.tables(), "forcing a later version runs nothing")
}

func (suite *migrationsTestSuite) Test_GivenAVersionOfNoMigration_WhenForceVersion_ThenErrUnknownVersionAndNoChange() {
	suite.Require().NoError(suite.mig.Steps(1))

	for _, version := range []uint{4, 20, 0} {
		_, err := suite.mig.ForceVersion(version)

		suite.ErrorIs(err, ErrUnknownVersion, "%d", version)
		suite.ErrorContains(err, fmt.Sprint(version))
		suite.assertVersion(1)
	}
}

func (suite *migrationsTestSuite) Test_GivenAnUnreadableMigration_WhenForceVersion_ThenFailsWithItsErrorAndNoChange() {
	suite.Require().NoError(suite.mig.Steps(1))
	file := filepath.Join(suite.root, "migrations", "2_create_drivers.up.sql")
	suite.Require().NoError(os.Chmod(file, 0o000))
	defer func() { _ = os.Chmod(file, 0o644) }()

	_, err := suite.mig.ForceVersion(2)

	suite.Error(err)
	suite.NotErrorIs(err, ErrUnknownVersion, "the migration exists: it cannot be read")
	suite.assertVersion(1)
}

func (suite *migrationsTestSuite) Test_GivenNoMigrationsFolder_WhenForceVersion_ThenFails() {
	suite.Require().NoError(os.RemoveAll(filepath.Join(suite.root, "migrations")))

	_, err := suite.mig.ForceVersion(1)

	suite.Error(err)
	suite.NotErrorIs(err, ErrUnknownVersion)
}

// migratorTestSuite has the tests that reach no database.
type migratorTestSuite struct {
	suite.Suite
}

func TestMigratorTestSuite(t *testing.T) {
	suite.Run(t, new(migratorTestSuite))
}

func (suite *migratorTestSuite) TestNewMigrator() {
	mig := NewMigrator("/projects/shop", "postgres://localhost/shop")

	suite.Equal("file:///projects/shop/migrations", mig.sourceURL)
	suite.Equal("postgres://localhost/shop", mig.databaseURL)
}

func (suite *migratorTestSuite) TestMissingMigrationsFolder() {
	mig := NewMigrator(suite.T().TempDir(), "postgres://postgres@127.0.0.1:1/shipwave?sslmode=disable&connect_timeout=1")

	suite.Error(mig.Up())
	suite.Error(mig.DownAll())
	suite.Error(mig.Steps(1))
	_, err := mig.Force()
	suite.Error(err)
}

func (suite *migratorTestSuite) TestInvalidDatabaseURL() {
	mig := NewMigrator(suite.T().TempDir(), "unknown-driver://localhost/db")

	err := mig.Up()
	suite.Require().Error(err)
	suite.Contains(err.Error(), "error while creating migration")
	suite.Error(mig.DownAll())
	suite.Error(mig.Steps(1))
	_, err = mig.Force()
	suite.Error(err)
}
