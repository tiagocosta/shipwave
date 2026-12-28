package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/bcrypt"
)

// composeServices are the services of the compose file at rel, by name, as
// YAML nodes: the tags of compose (!reset, !override) stay on them.
func (suite *generatorsTestSuite) composeServices(rel string) map[string]*yaml.Node {
	var doc yaml.Node
	suite.Require().NoError(yaml.Unmarshal([]byte(suite.read(rel)), &doc), rel)
	services := mapValue(doc.Content[0], "services")
	suite.Require().NotNil(services, "%s has services", rel)
	byName := map[string]*yaml.Node{}
	for i := 0; i+1 < len(services.Content); i += 2 {
		byName[services.Content[i].Value] = services.Content[i+1]
	}
	return byName
}

// mapValue is the value of key in the mapping node m, or nil.
func mapValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// The stack of make load changes only the services of docker-compose.yml,
// as a service it named alone would be created half; and it publishes no
// port and uses no folder of the machine, so it runs beside docker compose
// up and never touches its data, whatever the flags.
func (suite *generatorsTestSuite) TestLoadtestStackIsApartFromTheDevelopment() {
	// messaging, tracing, metrics and the auth
	for _, flags := range [][4]bool{{false, false, false, false}, {true, false, false, true}, {true, true, true, true}} {
		suite.SetupTest()
		suite.cli.messaging, suite.cli.tracing, suite.cli.metrics = new(flags[0]), new(flags[1]), new(flags[2])
		full := flags[3]
		suite.Require().NoError(suite.cli.createDockerComposeFile("shop"))
		suite.Require().NoError(suite.cli.createLoadtestFiles("shop", false))
		if full {
			// --with-auth, after NewApp: the files of the stack are replaced
			suite.Require().NoError(suite.cli.createLoadtestFiles("shop", true))
		}
		for file := range loadtestFiles {
			suite.NotContains(suite.read("loadtest/"+file), "<no value>", file)
		}

		base := suite.composeServices("docker-compose.yml")
		load := suite.composeServices("loadtest/compose.yaml")
		for name, service := range load {
			if _, ok := base[name]; ok {
				continue
			}
			// a service of the stack alone is whole, and out of docker compose up
			suite.Contains([]string{"k6", "seed"}, name, "%v: loadtest/compose.yaml changes %s, which docker-compose.yml lacks", flags, name)
			suite.NotNil(mapValue(service, "image"), "%v: %s has its image", flags, name)
			suite.NotNil(mapValue(service, "profiles"), "%v: %s has a profile", flags, name)
		}
		if full {
			seed := load["seed"]
			suite.Require().NotNil(seed, "%v: the users are seeded", flags)
			suite.Equal(mapValue(base["postgres"], "image").Value, mapValue(seed, "image").Value, "psql of the postgres service")
			suite.Equal("[app]", suite.flow(mapValue(seed, "profiles")))
			suite.Equal("service_completed_successfully", mapValue(mapValue(mapValue(seed, "depends_on"), "migrate"), "condition").Value,
				"after the migrations")
			suite.Equal("service_completed_successfully", mapValue(mapValue(mapValue(load["app"], "depends_on"), "seed"), "condition").Value,
				"before the app")
			suite.Contains(suite.read("loadtest/compose.yaml"), "-d, shop, -v, ON_ERROR_STOP=1")
		} else {
			suite.Nil(load["seed"], "%v: no users without the auth", flags)
		}
		for name, service := range base {
			if ports := mapValue(service, "ports"); ports != nil && len(ports.Content) > 0 {
				changed := mapValue(load[name], "ports")
				suite.Require().NotNil(changed, "%v: %s publishes ports", flags, name)
				suite.Equal("!reset", changed.Tag, "%v: %s publishes ports", flags, name)
			}
			if volumes := mapValue(service, "volumes"); volumes != nil {
				changed := mapValue(load[name], "volumes")
				suite.Require().NotNil(changed, "%v: %s uses a folder of the machine", flags, name)
				suite.Contains([]string{"!reset", "!override"}, changed.Tag, flags)
				for _, volume := range changed.Content {
					suite.NotRegexp(`^\.`, volume.Value, "%v: %s, a named volume of the stack", flags, name)
				}
			}
		}

		app := load["app"]
		envFile := mapValue(app, "env_file")
		suite.Equal("!override", envFile.Tag, "never the .env of the machine")
		var files []string
		for _, f := range envFile.Content {
			files = append(files, f.Value)
		}
		suite.Equal([]string{"deploy/k8s/config.env", "loadtest/load.env"}, files)
		suite.Equal("[load]", suite.flow(mapValue(load["k6"], "profiles")), "k6 runs only under make load")
		suite.Contains(suite.read("loadtest/compose.yaml"),
			"DATABASE_MIGRATE_URL: postgres://postgres:password@postgres:5432/shop?sslmode=disable")
	}
}

// flow is the node n written in YAML's flow style, such as [load].
func (suite *generatorsTestSuite) flow(n *yaml.Node) string {
	suite.Require().NotNil(n)
	var values []string
	for _, c := range n.Content {
		values = append(values, c.Value)
	}
	return "[" + strings.Join(values, ", ") + "]"
}

// load.env has the settings that differ from those of production: its
// variables are all of config.env or of secrets.env, so a typo shows.
func (suite *generatorsTestSuite) TestLoadEnvSetsOnlyKnownVariables() {
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createK8sFiles("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createLoadtestFiles("shop", false))

	config := envFile(suite.read("deploy/k8s/config.env"))
	secrets := envFile(suite.read("deploy/k8s/secrets.env.example"))
	for name := range envFile(suite.read("loadtest/load.env")) {
		_, inConfig := config[name]
		_, inSecrets := secrets[name]
		suite.True(inConfig || inSecrets, "%s of load.env is not a setting of the app", name)
	}
	suite.Contains(suite.read("loadtest/load.env"), "DATABASE_SSL_MODE=disable")
	suite.Contains(suite.read("loadtest/compose.yaml"), "BASE: http://app:"+config["HTTP_SERVER_PORT"]+"\n",
		"k6 calls the port of config.env, the one the app listens on")
}

// make load runs a script of loadtest/k6 on the stack of loadtest/compose.yaml,
// in a compose project of its own; the results are out of git.
func (suite *generatorsTestSuite) TestMakeLoad() {
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))
	suite.Require().NoError(suite.cli.createGitignoreFile())

	makefile := suite.read("Makefile")
	for _, part := range []string{
		"docker compose -p shop-load -f docker-compose.yml -f loadtest/compose.yaml",
		"load: docker-build\n",
		"$(LOAD) --profile app up -d --wait app",
		"$(LOAD) --profile app --profile load run --rm k6 run --quiet /scripts/$(SCENARIO).js",
		"load-down:\n\t$(LOAD) --profile app --profile load down -v --remove-orphans",
		"SCENARIO ?= smoke\n",
	} {
		suite.Contains(makefile, part)
	}
	suite.Contains(suite.read(".gitignore"), "\nloadtest/results/\n")
	_, err := os.Stat(filepath.Join(suite.cli.RootPath, "loadtest"))
	suite.True(os.IsNotExist(err), "the Makefile alone creates no loadtest folder")
}

// With the auth, loadtest has the seeded users and the scenarios that log
// them in: the same users and password on both sides, the password hashed for
// the project at the cost of the app, and the refresh tokens in the body.
func (suite *generatorsTestSuite) TestLoadtestAuth() {
	suite.Require().NoError(suite.cli.createLoadtestFiles("shop", false))
	for file := range loadtestAuthFiles {
		suite.NoFileExists(filepath.Join(suite.cli.RootPath, "loadtest", file), "%s without the auth", file)
	}
	suite.NotContains(suite.read("loadtest/load.env"), "REFRESH_TOKEN_TRANSPORT")

	suite.Require().NoError(suite.cli.createLoadtestFiles("shop", true))
	for file := range loadtestAuthFiles {
		suite.NotContains(suite.read("loadtest/"+file), "<no value>", file)
	}
	seed := suite.read("loadtest/seed/users.sql")
	hash := regexp.MustCompile(`'(\$2a\$\d\d\$[./A-Za-z0-9]{53})'`).FindStringSubmatch(seed)
	suite.Require().NotNil(hash, seed)
	suite.NoError(bcrypt.CompareHashAndPassword([]byte(hash[1]), []byte(loadtestPassword)))
	cost, err := bcrypt.Cost([]byte(hash[1]))
	suite.Require().NoError(err)
	engine, err := os.ReadFile(filepath.Join("..", "templates", "internal", "framework", "engine", "engine.go.tmpl"))
	suite.Require().NoError(err)
	suite.Contains(string(engine), fmt.Sprintf("crypto.NewBcryptHasher(%d,", cost), "the cost of the hasher of the engine")
	suite.Contains(seed, fmt.Sprintf("WHERE n <= %d\n", loadtestUsers))

	auth := suite.read("loadtest/k6/auth.js")
	suite.Contains(auth, fmt.Sprintf("export const USERS = %d;", loadtestUsers))
	suite.Contains(auth, fmt.Sprintf("export const PASSWORD = '%s';", loadtestPassword))
	suite.Contains(suite.read("loadtest/load.env"), "\nREFRESH_TOKEN_TRANSPORT=both\n")

	// a second project gets a hash of its own
	suite.Require().NoError(suite.cli.createLoadtestFiles("shop", true))
	suite.NotEqual(seed, suite.read("loadtest/seed/users.sql"), "a salt per generation")
}
