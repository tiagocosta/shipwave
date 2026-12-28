package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/database"
)

type configBaseTestSuite struct {
	suite.Suite
	cli *ShipwaveCli
}

func TestConfigBaseTestSuite(t *testing.T) {
	suite.Run(t, new(configBaseTestSuite))
}

func (suite *configBaseTestSuite) SetupTest() {
	isolateEnv(suite.T())
	suite.Require().NoError(os.Unsetenv("APP_NAME"))
	suite.Require().NoError(os.Unsetenv("DATABASE_TYPE"))

	suite.cli = &ShipwaveCli{RootPath: suite.T().TempDir()}
}

func (suite *configBaseTestSuite) writeDotEnv(content string) {
	path := filepath.Join(suite.cli.RootPath, ".env")
	suite.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
}

func (suite *configBaseTestSuite) TestLoadConfigReadsDotEnv() {
	suite.writeDotEnv(`APP_NAME=github.com/acme/shop
DATABASE_TYPE=MySQL
DATABASE_HOST=db.internal
DATABASE_PORT=3306
DATABASE_USER=shop
DATABASE_PASS="p@ss word"
DATABASE_NAME=shop_dev
DATABASE_SSL_MODE=require
`)

	suite.Require().NoError(suite.cli.LoadConfig())

	suite.Equal("github.com/acme/shop", suite.cli.GetAppName())
	suite.Equal("mysql", suite.cli.GetDBType(), "the type is lowercased")
	suite.Equal(database.Settings{
		Type: "mysql", Host: "db.internal", Port: "3306", User: "shop",
		Password: "p@ss word", Name: "shop_dev", SSLMode: "require",
	}, suite.cli.config.Database)
}

func (suite *configBaseTestSuite) TestLoadConfigWithoutDotEnv() {
	suite.Error(suite.cli.LoadConfig())
	suite.Nil(suite.cli.config, "config must not be set when the .env file is missing")
}

func (suite *configBaseTestSuite) TestLoadConfigKeepsExistingEnvVars() {
	suite.T().Setenv("APP_NAME", "from-env")
	suite.writeDotEnv("APP_NAME=from-file\n")

	suite.Require().NoError(suite.cli.LoadConfig())
	suite.Equal("from-env", suite.cli.GetAppName())
}

// The CLI reads only the variables it uses: a mistake in a setting of the
// app is reported by the app, at startup, and does not stop the CLI.
func (suite *configBaseTestSuite) TestLoadConfigIgnoresTheSettingsOfTheApp() {
	for _, key := range []string{"ACCESS_TOKEN_TTL", "REDIS_POOL_SIZE", "COOKIE_SECURE", "GRPC_CLIENT_SERVICES"} {
		suite.Require().NoError(os.Unsetenv(key))
	}
	suite.writeDotEnv("APP_NAME=github.com/acme/shop\nACCESS_TOKEN_TTL=15\nREDIS_POOL_SIZE=many\nCOOKIE_SECURE=yes\nGRPC_CLIENT_SERVICES=billing\n")

	suite.Require().NoError(suite.cli.LoadConfig())
	suite.Equal("github.com/acme/shop", suite.cli.GetAppName())
}

func (suite *configBaseTestSuite) TestLoadConfigRequiresTheAppName() {
	for _, content := range []string{"DATABASE_TYPE=postgres\n", "APP_NAME=\n", "APP_NAME=  \n"} {
		suite.Require().NoError(os.Unsetenv("APP_NAME"))
		suite.writeDotEnv(content)

		suite.ErrorIs(suite.cli.LoadConfig(), ErrAppNameNotSet, "%q", content)
		suite.Nil(suite.cli.config, "%q", content)
	}
}

// APP_NAME is the module path in the imports of the generated code.
func (suite *configBaseTestSuite) TestLoadConfigRejectsAnAppNameThatIsNotAModulePath() {
	for _, name := range []string{"my shop", "acme/", "../shop"} {
		suite.Require().NoError(os.Unsetenv("APP_NAME"))
		suite.writeDotEnv("APP_NAME=" + name + "\n")

		err := suite.cli.LoadConfig()

		suite.Require().Error(err, name)
		suite.Contains(err.Error(), "APP_NAME in .env is not a valid module path", name)
		suite.Nil(suite.cli.config, name)
	}
}

// The .env of a new project must load as it is in the CLI. The app's own
// config test loads it too, in the generated project (see the e2e tests).
func (suite *configBaseTestSuite) TestGeneratedDotEnvLoads() {
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.unsetVarsOf(".env")

	suite.Require().NoError(suite.cli.LoadConfig())
	suite.Equal("github.com/acme/shop", suite.cli.GetAppName())
	suite.Equal(database.Postgres, suite.cli.GetDBType())
	suite.NotEmpty(suite.cli.config.Database.MigrateURL())
}

// unsetVarsOf unsets the variables a .env file sets, so the values come from
// the file (LoadEnvVars keeps variables that are already set).
func (suite *configBaseTestSuite) unsetVarsOf(name string) {
	data, err := os.ReadFile(filepath.Join(suite.cli.RootPath, name))
	suite.Require().NoError(err)

	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, _ := strings.Cut(line, "=")
		suite.Require().NoError(os.Unsetenv(key))
	}
}
