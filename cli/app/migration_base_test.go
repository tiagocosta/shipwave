package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type migrationTestSuite struct {
	suite.Suite
	cli *ShipwaveCli
}

func TestMigrationTestSuite(t *testing.T) {
	suite.Run(t, new(migrationTestSuite))
}

// SetupTest creates a fresh project root with an empty migrations folder for each test.
func (suite *migrationTestSuite) SetupTest() {
	root := suite.T().TempDir()
	suite.Require().NoError(os.Mkdir(filepath.Join(root, "migrations"), 0o755))

	suite.cli = &ShipwaveCli{
		RootPath: root,
		config:   &projectConfig{AppName: "github.com/acme/shop"},
	}
}

func (suite *migrationTestSuite) setDBType(dbType string) {
	suite.cli.config.Database.Type = dbType
}

// migrationFiles returns the up and down file names found in the migrations folder.
func (suite *migrationTestSuite) migrationFiles() (up, down string) {
	entries, err := os.ReadDir(filepath.Join(suite.cli.RootPath, "migrations"))
	suite.Require().NoError(err)
	suite.Require().Len(entries, 2)

	for _, e := range entries {
		switch {
		case strings.HasSuffix(e.Name(), ".up.sql"):
			up = e.Name()
		case strings.HasSuffix(e.Name(), ".down.sql"):
			down = e.Name()
		}
	}
	suite.Require().NotEmpty(up, "up migration not found")
	suite.Require().NotEmpty(down, "down migration not found")
	return up, down
}

func (suite *migrationTestSuite) assertMigrationPair(name string) {
	up, down := suite.migrationFiles()

	suite.True(strings.HasSuffix(up, "_"+name+".up.sql"), up)
	suite.True(strings.HasSuffix(down, "_"+name+".down.sql"), down)
	suite.Equal(
		strings.TrimSuffix(up, ".up.sql"),
		strings.TrimSuffix(down, ".down.sql"),
		"up and down migrations must share the same version",
	)
}

func (suite *migrationTestSuite) TestCreateMigrationPostgres() {
	suite.setDBType("postgres")

	suite.Require().NoError(suite.cli.CreateMigration("create_cars_table"))
	suite.assertMigrationPair("create_cars_table")
}

func (suite *migrationTestSuite) TestCreateMigrationMysql() {
	suite.setDBType("mysql")

	suite.Require().NoError(suite.cli.CreateMigration("create_cars_table"))
	suite.assertMigrationPair("create_cars_table")
}

func (suite *migrationTestSuite) TestCreateMigrationMariaDB() {
	suite.setDBType("mariadb")

	suite.Require().NoError(suite.cli.CreateMigration("create_cars_table"))
	suite.assertMigrationPair("create_cars_table")
}

func (suite *migrationTestSuite) TestCreateAuthMigrations() {
	suite.setDBType("postgres")

	suite.Require().NoError(suite.cli.createAuthMigrations())
	suite.assertMigrationPair("auth_tables")
}

func (suite *migrationTestSuite) TestCreateMigrationUnsupportedDBType() {
	suite.setDBType("sqlite")

	suite.Error(suite.cli.CreateMigration("create_cars_table"))
}

func (suite *migrationTestSuite) TestGetMigrationDialect() {
	cases := map[string]string{
		"postgres": "postgres",
		"mysql":    "mysql",
		"mariadb":  "mysql",
	}

	for dbType, want := range cases {
		suite.setDBType(dbType)
		suite.Equal(want, suite.cli.getMigrationDialect(), dbType)
	}
}
