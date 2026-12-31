package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iancoleman/strcase"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/templates"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
)

type generatorsTestSuite struct {
	suite.Suite
	cli *ShipwaveCli
}

func TestGeneratorsTestSuite(t *testing.T) {
	suite.Run(t, new(generatorsTestSuite))
}

func (suite *generatorsTestSuite) SetupTest() {
	suite.cli = newTestCli(suite.T(), "github.com/acme/shop", "postgres")
}

func (suite *generatorsTestSuite) read(rel string) string {
	return readFile(suite.T(), suite.cli.RootPath, rel)
}

func (suite *generatorsTestSuite) TestCreateProjectStructure() {
	for _, folder := range Folders {
		suite.DirExists(filepath.Join(suite.cli.RootPath, folder))
	}

	// running it again on an existing project is harmless
	suite.NoError(suite.cli.createProjectStructure(Folders))
}

func (suite *generatorsTestSuite) TestCreateProjectStructureFailsOnFile() {
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.cli.RootPath, "blocker"), nil, 0o644))

	suite.Error(suite.cli.createProjectStructure(ProjectFolders{"blocker/sub"}))
}

func (suite *generatorsTestSuite) TestRootFiles() {
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createDockerComposeFile("shop"))
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))

	env := suite.read(".env")
	for _, line := range []string{
		"APP_NAME=github.com/acme/shop",
		"DATABASE_NAME=shop",
		`REDIS_HOST="localhost:6379"`,
		"REDIS_PREFIX=shop",
		"COOKIE_NAME=shop_refresh_token",
		"SMTP_FROM_EMAIL=me@shop.com",
		"SMTP_FROM_NAME=shop",
		"SMTP_FRONTEND_URL=https://shop.com",
		"REFRESH_TOKEN_TRANSPORT=cookie",
		"COOKIE_SAMESITE=strict",
		"HTTP_SERVER_CORS_ORIGINS=http://localhost:5173",
		"HTTP_CLIENT_SERVICES=",
	} {
		suite.Contains(env, "\n"+line+"\n")
	}
	suite.Contains(env, "HTTP_SERVER_CORS_ORIGINS=http://localhost:5173\n\n# http clients", "the blocks keep their blank lines")
	suite.Contains(env, "HTTP_CLIENT_SERVICES=\n\n# database config", "without gRPC, the database comes next")
	for _, removed := range []string{"SESSION_TYPE", "COOKIE_LIFETIME"} {
		suite.NotContains(env, removed)
	}

	compose := suite.read("docker-compose.yml")
	suite.Contains(compose, "POSTGRES_DB: shop", "the database must match DATABASE_NAME")
	suite.Contains(compose, "MYSQL_DATABASE: shop", "the database must match DATABASE_NAME")
	suite.Contains(compose, `"6379:6379"`, "the redis port must match REDIS_HOST")

	suite.Contains(suite.read("Makefile"), "BINARY_NAME=shopApp")
	suite.NotContains(env, "GRPC_", "a project without gRPC reads no GRPC_* variable")
	suite.NotContains(suite.read("Makefile"), "proto", "a project without gRPC has no .proto")
	suite.NotContains(suite.read("Makefile"), "roles", "a project without auth has no roles")

	suite.Require().NoError(suite.cli.createGitignoreFile())
	ignored := strings.Split(suite.read(".gitignore"), "\n")
	for _, pattern := range []string{".env", "db-data/", "tmp/", "logs/", "coverage.out", ".DS_Store"} {
		suite.Contains(ignored, pattern)
	}

	for _, file := range []string{".env", ".gitignore", "docker-compose.yml", "Makefile"} {
		content := suite.read(file)
		suite.NotContains(content, "<no value>", file)
		suite.NotRegexp(`\bmyapp\b|\bshipwave\b`, strings.ReplaceAll(content, "github.com/tiagocosta/myapp", ""), file)
	}
}

// The image of the app is static and runs as nonroot, with the version of
// the build; the image of the migrations has the CLI of the golang-migrate
// this module uses, so both migrate the same way.
func (suite *generatorsTestSuite) TestDockerFiles() {
	suite.Require().NoError(suite.cli.createDockerFiles("shop"))

	dockerfile := suite.read("Dockerfile")
	for _, part := range []string{
		"CGO_ENABLED=0 go build -trimpath",
		`-X main.version=${VERSION}`,
		"FROM gcr.io/distroless/static-debian13:nonroot",
		"USER nonroot:nonroot",
		"EXPOSE 4000",
		`ENTRYPOINT ["/app"]`,
	} {
		suite.Contains(dockerfile, part)
	}
	suite.NotContains(dockerfile, "GRPC_SERVER_PORT", "a project without gRPC")

	goMod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	suite.Require().NoError(err)
	file, err := modfile.Parse("go.mod", goMod, nil)
	suite.Require().NoError(err)
	var migrateVersion string
	for _, req := range file.Require {
		if req.Mod.Path == "github.com/golang-migrate/migrate/v4" {
			migrateVersion = req.Mod.Version
		}
	}
	suite.Require().NotEmpty(migrateVersion)
	suite.Contains(dockerfile, "ARG GO_VERSION="+goMinorVersion(suite.T())+"\n", "the Go of this module")

	migrate := suite.read("Dockerfile.migrate")
	suite.Contains(migrate, "FROM migrate/migrate:"+migrateVersion+"\n", "the golang-migrate of this module")
	suite.Contains(migrate, "COPY migrations /migrations")
	suite.Contains(migrate, `"${DATABASE_MIGRATE_URL:?`, "fails without the database")
	suite.Contains(migrate, `ENTRYPOINT ["migrate-app"]`)
	suite.Contains(migrate, `CMD ["up"]`)
	suite.Contains(migrate, "shop-migrate:v1.2.0")

	ignored := strings.Split(suite.read(".dockerignore"), "\n")
	for _, pattern := range []string{".env", "db-data/", "tmp/", "logs/", ".git/"} {
		suite.Contains(ignored, pattern, "out of the images")
	}
	suite.NotContains(ignored, "vendor/", "the vendored dependencies of a local module")

	suite.Require().NoError(os.Remove(filepath.Join(suite.cli.RootPath, "Dockerfile")))
	suite.Require().NoError(os.Remove(filepath.Join(suite.cli.RootPath, "Dockerfile.migrate")))
	suite.Require().NoError(os.Remove(filepath.Join(suite.cli.RootPath, ".dockerignore")))
	suite.cli.grpc = new(true)
	suite.Require().NoError(suite.cli.createDockerFiles("shop"))
	suite.Contains(suite.read("Dockerfile"), "GRPC_SERVER_PORT is published too")

	for _, file := range []string{"Dockerfile", "Dockerfile.migrate", ".dockerignore"} {
		suite.NotContains(suite.read(file), "<no value>", file)
	}
}

// The app profile of docker-compose.yml runs the images: the migrations on
// the postgres service once it is healthy, then the app, with the hosts of
// the services instead of localhost.
func (suite *generatorsTestSuite) TestDockerComposeAppProfile() {
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createDockerComposeFile("shop"))
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))

	suite.Contains(suite.read(".env"), "\nDATABASE_MIGRATE_URL=postgres://postgres:password@postgres:5432/shop?sslmode=disable\n",
		"the postgres service of docker-compose.yml")
	compose := suite.read("docker-compose.yml")
	for _, part := range []string{
		"pg_isready -U postgres -d shop",
		"  migrate:\n    profiles: [app]\n    image: '${IMAGE:-shop}-migrate:${VERSION:-dev}'",
		"DATABASE_MIGRATE_URL: ${DATABASE_MIGRATE_URL}",
		"  app:\n    profiles: [app]\n    image: '${IMAGE:-shop}:${VERSION:-dev}'",
		"env_file: .env",
		"DATABASE_HOST: postgres",
		"REDIS_HOST: redis:6379",
		"condition: service_completed_successfully",
	} {
		suite.Contains(compose, part)
	}
	for _, absent := range []string{"RABBITMQ_URL", "OTEL_"} {
		suite.NotContains(compose, absent, "the services the project does not use")
	}
	makefile := suite.read("Makefile")
	suite.Contains(makefile, "IMAGE ?= shop\n")
	suite.Contains(makefile, "docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .")
	suite.Contains(makefile, "docker build -f Dockerfile.migrate -t $(IMAGE)-migrate:$(VERSION) .")
	suite.Contains(makefile, "start_compose_app: docker-build\n")

	suite.Require().NoError(os.Remove(filepath.Join(suite.cli.RootPath, "docker-compose.yml")))
	suite.cli.messaging, suite.cli.tracing, suite.cli.metrics = new(true), new(true), new(true)
	suite.Require().NoError(suite.cli.createDockerComposeFile("shop"))
	compose = suite.read("docker-compose.yml")
	for _, part := range []string{
		"RABBITMQ_URL: amqp://guest:guest@rabbitmq:5672/",
		"OTEL_EXPORTER_OTLP_ENDPOINT: http://jaeger:4317",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT: http://prometheus:9090/api/v1/otlp/v1/metrics",
		"rabbitmq-diagnostics",
		"      rabbitmq:\n        condition: service_healthy",
	} {
		suite.Contains(compose, part)
	}
}

// goMinorVersion returns the major.minor Go version of the go.mod of this
// module, such as 1.26: the one of the images and of the CI.
func goMinorVersion(t *testing.T) string {
	t.Helper()
	goMod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := modfile.Parse("go.mod", goMod, nil)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Split(file.Go.Version, ".")[:2], ".")
}

// ciWorkflow is the part of .github/workflows/ci.yml the tests read.
type ciWorkflow struct {
	// On has the events of the workflow, pull_request with no setting.
	On map[string]*struct {
		Branches []string
		Tags     []string
	}
	Permissions map[string]string
	Jobs        map[string]struct {
		Needs       string
		Permissions map[string]string
		Steps       []struct {
			Name string
			Uses string
			If   string
			Run  string
			Env  map[string]string
			With map[string]string
		}
	}
}

// The workflow runs make ci, then make docker-build, and pushes the images
// only for a tag, with the token of the run; the job that pushes is the only
// one that may write packages.
func (suite *generatorsTestSuite) Test_GivenANewProject_WhenTheCIIsCreated_ThenTheWorkflowChecksBuildsAndPushesOnATag() {
	suite.Require().NoError(suite.cli.createCIFile("shop"))

	content := suite.read(".github/workflows/ci.yml")
	suite.NotContains(content, "<no value>")
	suite.Contains(content, "# The CI of shop, on GitHub Actions.")

	var wf ciWorkflow
	suite.Require().NoError(yaml.Unmarshal([]byte(content), &wf))
	suite.Require().NotNil(wf.On["push"])
	suite.Equal([]string{"main"}, wf.On["push"].Branches)
	suite.Equal([]string{"v*"}, wf.On["push"].Tags)
	suite.Contains(wf.On, "pull_request")
	suite.Len(wf.On, 2)
	suite.Equal(map[string]string{"contents": "read"}, wf.Permissions)

	ci := wf.Jobs["ci"]
	suite.Require().Len(ci.Steps, 3)
	suite.Equal("actions/checkout@v7", ci.Steps[0].Uses)
	suite.Equal("actions/setup-go@v7", ci.Steps[1].Uses)
	suite.Equal(goMinorVersion(suite.T()), ci.Steps[1].With["go-version"], "the Go of the Dockerfile")
	suite.Equal("true", ci.Steps[1].With["check-latest"], "at its last patch")
	suite.Equal("make ci", ci.Steps[2].Run)
	suite.Empty(ci.Permissions)

	images := wf.Jobs["images"]
	suite.Equal("ci", images.Needs, "the images of a commit that passes")
	suite.Equal(map[string]string{"contents": "read", "packages": "write"}, images.Permissions)
	var build, push bool
	for _, step := range images.Steps {
		if step.Run == `make docker-build IMAGE="$IMAGE" VERSION="$VERSION"` {
			build = true
			suite.Empty(step.If, "on each push and pull request")
		}
		if strings.Contains(step.Run, "docker push") {
			push = true
			suite.Equal("github.ref_type == 'tag'", step.If)
			suite.Equal("${{ secrets.GITHUB_TOKEN }}", step.Env["TOKEN"])
			suite.Contains(step.Run, `docker push "$IMAGE:$VERSION"`)
			suite.Contains(step.Run, `docker push "$IMAGE-migrate:$VERSION"`)
		}
	}
	suite.True(build, "make docker-build")
	suite.True(push, "docker push")
	suite.Contains(content, `echo "IMAGE=ghcr.io/$(echo "$GITHUB_REPOSITORY" | tr '[:upper:]' '[:lower:]')" >> "$GITHUB_ENV"`,
		"lowercase, as the registry takes them")
}

// make ci runs the checks of the workflow, with the modernize of this module.
func (suite *generatorsTestSuite) Test_GivenANewProject_WhenTheMakefileIsCreated_ThenItHasTheTargetsOfTheCI() {
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))

	makefile := suite.read("Makefile")
	suite.Contains(makefile, "\n.PHONY: lint vuln ci\n")
	suite.Contains(makefile, "\nci: lint vuln\n\tgo test -race -count=1 ./...\n")
	suite.Contains(makefile, `@test -z "$$(gofmt -l .)"`)
	suite.Contains(makefile, "\t@go vet ./...\n")
	suite.Contains(makefile, `grep -v '\.pb\.go:'`, "not the code protoc generates")
	suite.Contains(makefile, "\nGOVULNCHECK = golang.org/x/vuln/cmd/govulncheck@v")

	own, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	suite.Require().NoError(err)
	var modernize string
	for line := range strings.SplitSeq(string(own), "\n") {
		if v, ok := strings.CutPrefix(line, "MODERNIZE := "); ok {
			modernize = v
		}
	}
	suite.Require().NotEmpty(modernize)
	suite.Contains(makefile, "\nMODERNIZE = "+modernize+"\n", "the modernize of make lint of this module")
}

func (suite *generatorsTestSuite) TestRootFilesWithGRPC() {
	suite.cli.grpc = new(true)
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))

	env := suite.read(".env")
	suite.Contains(env, "\nGRPC_SERVER_PORT=\n")
	suite.Contains(env, "\nGRPC_SERVER_TLS_ENABLED=false\n")
	suite.Contains(env, "\nGRPC_CLIENT_SERVICES=\n")
	suite.Contains(env, "\n\n# database config", "the blocks keep their blank lines")
	suite.Contains(env, "HTTP_CLIENT_SERVICES=\n\n# grpc server")

	makefile := suite.read("Makefile")
	suite.Contains(makefile, "\nMODULE=github.com/acme/shop\n")
	suite.Contains(makefile, "\n.PHONY: proto\nproto:\n", "proto is also the name of a folder")
	suite.NotContains(makefile, "<no value>")
}

// With auth, the Makefile replaces the basic one, with the targets of the
// roles command of the app.
func (suite *generatorsTestSuite) TestTheFullMakefileHasTheRolesTargets() {
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", true))

	makefile := suite.read("Makefile")
	suite.Contains(makefile, "BINARY_NAME=shopApp")
	suite.Contains(makefile, "\n.PHONY: grant revoke roles\n")
	suite.Contains(makefile, "\ngrant:\n\t@go run ./cmd roles grant \"$(EMAIL)\" \"$(ROLE)\"\n")
	suite.Contains(makefile, "\nrevoke:\n\t@go run ./cmd roles revoke \"$(EMAIL)\" \"$(ROLE)\"\n")
	suite.Contains(makefile, "\nroles:\n\t@go run ./cmd roles list \"$(EMAIL)\"\n")
	suite.NotContains(makefile, "<no value>")
}

// A project created by an earlier command uses gRPC when it has the gRPC server.
func (suite *generatorsTestSuite) TestUsesGRPCDetectsTheGrpcServer() {
	suite.False(suite.cli.usesGRPC())

	suite.cli.grpc = nil
	suite.Require().NoError(os.MkdirAll(filepath.Join(suite.cli.RootPath, "internal/framework/server"), 0o755))
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.cli.RootPath, grpcServerFile), []byte("package server\n"), 0o644))

	suite.True(suite.cli.usesGRPC())
	suite.Require().NoError(os.Remove(filepath.Join(suite.cli.RootPath, grpcServerFile)))
	suite.True(suite.cli.usesGRPC(), "the answer is kept")
}

func (suite *generatorsTestSuite) TestCreateMainFile() {
	suite.Require().NoError(suite.cli.createMainFile(false))
	basic := suite.read("cmd/main.go")

	suite.Require().NoError(suite.cli.createMainFile(true))
	full := suite.read("cmd/main.go")

	suite.Contains(basic, `"github.com/acme/shop/internal/framework/engine"`)
	suite.NotEqual(basic, full, "the full main file must differ from the basic one")
	assertGoFilesParse(suite.T(), suite.cli.RootPath)
}

func (suite *generatorsTestSuite) TestBasicEngineAndRoutesOnlyImportBasicPackages() {
	suite.Require().NoError(suite.cli.createEngineFile(false))
	suite.Require().NoError(suite.cli.createConfigFiles(false))
	suite.Require().NoError(suite.cli.createHttpRoutesFile(false))

	// the auth packages only exist in a project created with --with-auth
	for _, file := range []string{"engine/engine.go", "engine/engine_test.go", "config/config.go", "config/config_test.go"} {
		content := suite.read("internal/framework/" + file)
		for _, pkg := range []string{"domain", "framework/auth", "framework/crypto", "framework/database", "framework/http/middlewares", "framework/mail", "framework/repository/gorm", "mocks", "usecase"} {
			suite.NotContains(content, `"github.com/acme/shop/internal/`+pkg+`"`, file, pkg)
		}
		suite.NotContains(content, "authcookie", file)
	}
	suite.NotContains(suite.read("internal/framework/http/routes/routes.go"), `"github.com/acme/shop/internal/framework/http/middlewares"`)
}

func (suite *generatorsTestSuite) TestCreateEngineAndRoutesFiles() {
	for _, grpc := range []bool{false, true} {
		suite.cli.RootPath = suite.T().TempDir()
		suite.cli.grpc = &grpc
		suite.Require().NoError(suite.cli.createProjectStructure(Folders))
		suite.Require().NoError(suite.cli.createServerFiles())
		for _, full := range []bool{false, true} {
			suite.Require().NoError(suite.cli.createMainFile(full))
			suite.Require().NoError(suite.cli.createConfigFiles(full))
			suite.Require().NoError(suite.cli.createEngineFile(full))
			suite.Require().NoError(suite.cli.createHttpRoutesFile(full))
			assertGoFilesParse(suite.T(), suite.cli.RootPath)
		}

		files := projectFiles(suite.T(), suite.cli.RootPath)
		for _, file := range []string{"internal/framework/server/grpc.go", "internal/framework/server/grpc_test.go",
			"internal/framework/config/grpc_clients.go", "internal/framework/config/grpc_clients_test.go",
			"internal/framework/grpc/servers/errors.go", "internal/framework/grpc/servers/errors_test.go"} {
			suite.Equal(grpc, slices.Contains(files, file), "grpc=%v %s", grpc, file)
		}
		if !grpc {
			assertNoGrpcImports(suite.T(), suite.cli.RootPath)
		}
	}
}

// routerMarks are what the routes package of each router must have: its
// import, and the parameter syntax of the session route.
var routerMarks = map[string]struct {
	imports, routes, sessionRoute, listRoutes, probes string
}{
	RouterStd: {imports: "", routes: "func RegisterRoutes(r *Router,", sessionRoute: `sessions.DELETE("/{session_id}"`, listRoutes: "h.(*Router)", probes: `probes.GET("/readyz", handlers.Health.Readiness)`},
	RouterChi: {imports: `"github.com/go-chi/chi/v5"`, routes: "func RegisterRoutes(r chi.Router,", sessionRoute: `protected.Delete("/sessions/{session_id}"`, listRoutes: "chi.Walk(router,", probes: `r.Get("/readyz", handlers.Health.Readiness)`},
	RouterGin: {imports: `"github.com/gin-gonic/gin"`, routes: "func RegisterRoutes(r *gin.Engine,", sessionRoute: `sessions.DELETE("/:session_id"`, listRoutes: "engine.Routes()", probes: `r.GET("/readyz", std(handlers.Health.Readiness))`},
}

func (suite *generatorsTestSuite) TestCreateRoutesFilesForEachRouter() {
	for _, router := range Routers {
		suite.Run(router, func() {
			cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")
			cli.router = router
			marks := routerMarks[router]
			read := func(rel string) string { return readFile(suite.T(), cli.RootPath, rel) }

			suite.Require().NoError(cli.createHttpRoutesFile(false))
			basicRouter := read("internal/framework/http/routes/router.go")
			suite.Contains(read("internal/framework/http/routes/routes.go"), marks.routes)
			suite.Contains(read("internal/framework/http/routes/routes.go"), "/welcome")
			suite.NoFileExists(filepath.Join(cli.RootPath, "internal/framework/http/routes/routes_test.go"))

			suite.Require().NoError(cli.createHttpRoutesFile(true))
			routes := read("internal/framework/http/routes/routes.go")
			suite.Contains(routes, marks.routes)
			suite.Contains(routes, marks.sessionRoute)
			suite.NotContains(routes, "/welcome")
			suite.Equal(basicRouter, read("internal/framework/http/routes/router.go"), "--with-auth keeps the router")

			for _, file := range []string{"router.go", "routes.go", "router_test.go", "routes_test.go"} {
				content := read("internal/framework/http/routes/" + file)
				for other, otherMarks := range routerMarks {
					if other == router || otherMarks.imports == "" {
						continue
					}
					suite.NotContains(content, otherMarks.imports, "%s of %s", file, router)
				}
			}
			if marks.imports != "" {
				suite.Contains(basicRouter, marks.imports)
			} else {
				suite.Contains(basicRouter, "http.NewServeMux()")
			}
			routerTest := read("internal/framework/http/routes/router_test.go")
			suite.Contains(routerTest, "func listRoutes(t *testing.T, h http.Handler) []Route")
			suite.Contains(routerTest, marks.listRoutes)
			assertGoFilesParse(suite.T(), cli.RootPath)
		})
	}
}

// The routes test pins the session route in the path syntax of the router.
func (suite *generatorsTestSuite) TestRoutesTestUsesThePathSyntaxOfTheRouter() {
	for router, param := range map[string]string{RouterStd: "{session_id}", RouterChi: "{session_id}", RouterGin: ":session_id"} {
		cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")
		cli.router = router

		suite.Require().NoError(cli.createHttpRoutesFile(true))

		routesTest := readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes_test.go")
		suite.Contains(routesTest, `sessionIDParam = "`+param+`"`, router)
		suite.Contains(routesTest, `paramStart     = "`+param[:1]+`"`, router)
	}
}

// --with-auth runs in the same command as "new", but the routes of a project
// made by an earlier command must follow its router too.
func (suite *generatorsTestSuite) TestFullRoutesFollowTheRouterOfTheProject() {
	suite.cli.router = RouterChi
	suite.Require().NoError(suite.cli.createHttpRoutesFile(false))

	later := &ShipwaveCli{RootPath: suite.cli.RootPath, config: suite.cli.config}
	suite.Require().NoError(later.createHttpRoutesFile(true))

	suite.Contains(suite.read("internal/framework/http/routes/routes.go"), routerMarks[RouterChi].sessionRoute)
}

func (suite *generatorsTestSuite) TestCreateErrFiles() {
	suite.Require().NoError(suite.cli.createDomainErrFile())
	suite.Require().NoError(suite.cli.createMiddlewareErrFile())

	suite.ElementsMatch([]string{
		"internal/domain/err.go",
		"internal/domain/err_test.go",
		"internal/framework/http/middlewares/err.go",
	}, projectFiles(suite.T(), suite.cli.RootPath))
	assertGoFilesParse(suite.T(), suite.cli.RootPath)
}

func (suite *generatorsTestSuite) TestCreateHandlerFile() {
	// a standalone handler needs no config: it is not bound to a usecase
	suite.cli.config = nil

	suite.Require().NoError(suite.cli.CreateHandlerFile("ResetPassword"))

	suite.Equal(
		[]string{"internal/framework/http/handlers/reset_password.go"},
		projectFiles(suite.T(), suite.cli.RootPath),
	)
	handler := suite.read("internal/framework/http/handlers/reset_password.go")
	suite.Contains(handler, "type ResetPasswordHandler struct")
	suite.Contains(handler, "func NewResetPasswordHandler() *ResetPasswordHandler")
	suite.Contains(handler, "func (h *ResetPasswordHandler) ResetPassword(w http.ResponseWriter, r *http.Request)")
	suite.NotContains(handler, "/internal/usecase\"", "the handler must not import a usecase that does not exist")
	suite.NotContains(handler, "usecase.", "the handler must not reference a usecase that does not exist")
	assertGoFilesParse(suite.T(), suite.cli.RootPath)
}

func (suite *generatorsTestSuite) TestCreateMiddleware() {
	suite.Require().NoError(suite.cli.CreateMiddleware("RateLimit"))

	suite.Equal(
		[]string{"internal/framework/http/middlewares/rate_limit.go"},
		projectFiles(suite.T(), suite.cli.RootPath),
	)
	suite.Contains(suite.read("internal/framework/http/middlewares/rate_limit.go"), "RateLimitMiddleware")
	assertGoFilesParse(suite.T(), suite.cli.RootPath)
}

// A middleware whose type the project declares, such as those of the auth,
// would not compile: it is refused, whatever its file is named.
func (suite *generatorsTestSuite) TestCreateMiddlewareRefusesATypeThatExists() {
	suite.Require().NoError(suite.cli.createHttpAuthMiddlewareFrameworkFiles())

	for _, name := range []string{"rate_limit", "RateLimit", "auth"} {
		err := suite.cli.CreateMiddleware(name)

		suite.ErrorIs(err, ErrMiddlewareExists, name)
		suite.ErrorContains(err, "pick another name", name)
		suite.NoFileExists(filepath.Join(suite.cli.RootPath, "internal/framework/http/middlewares", strcase.ToSnake(name)+".go"), name)
	}
	suite.ErrorContains(suite.cli.CreateMiddleware("rate_limit"),
		"RateLimitMiddleware is declared in internal/framework/http/middlewares/rate_limit_middleware.go")

	suite.NoError(suite.cli.CreateMiddleware("audit"), "a new name")
	suite.ErrorIs(suite.cli.CreateMiddleware("audit"), ErrMiddlewareExists, "the second time")
}

func (suite *generatorsTestSuite) TestGeneratorsDoNotOverwriteUserFiles() {
	handler := filepath.Join(suite.cli.RootPath, "internal/framework/http/handlers/login.go")
	middleware := filepath.Join(suite.cli.RootPath, "internal/framework/http/middlewares/auth.go")
	suite.Require().NoError(os.WriteFile(handler, []byte("// user code\n"), 0o644))
	suite.Require().NoError(os.WriteFile(middleware, []byte("// user code\n"), 0o644))

	suite.ErrorIs(suite.cli.CreateHandlerFile("login"), templates.ErrFileExists)
	suite.ErrorIs(suite.cli.CreateMiddleware("auth"), templates.ErrFileExists)

	suite.Equal("// user code\n", suite.read("internal/framework/http/handlers/login.go"))
	suite.Equal("// user code\n", suite.read("internal/framework/http/middlewares/auth.go"))
}

func (suite *generatorsTestSuite) TestFullFilesReplaceTheBasicOnes() {
	suite.Require().NoError(suite.cli.createMainFile(false))
	suite.Require().NoError(suite.cli.createConfigFiles(false))
	suite.Require().NoError(suite.cli.createEngineFile(false))
	suite.Require().NoError(suite.cli.createHttpRoutesFile(false))

	// the basic files exist: creating them again is refused
	suite.ErrorIs(suite.cli.createMainFile(false), templates.ErrFileExists)
	suite.ErrorIs(suite.cli.createConfigFiles(false), templates.ErrFileExists)
	suite.ErrorIs(suite.cli.createEngineFile(false), templates.ErrFileExists)

	suite.Require().NoError(suite.cli.createMainFile(true))
	suite.Require().NoError(suite.cli.createConfigFiles(true))
	suite.Require().NoError(suite.cli.createEngineFile(true))
	suite.Require().NoError(suite.cli.createHttpRoutesFile(true))

	suite.Contains(suite.read("cmd/main.go"), "go app.TokenCleanup.Start(ctx)")
	suite.Contains(suite.read("internal/framework/engine/engine.go"), "type AuthUsecases struct")
	suite.Contains(suite.read("internal/framework/engine/engine_test.go"), "WhenInitServices_ThenWiresEverything")
	suite.Contains(suite.read("internal/framework/config/config.go"), "RefreshCookie authcookie.RefreshToken")
	suite.Contains(suite.read("internal/framework/config/config_test.go"), "Test_GivenNoDatabase_WhenFromEnv_ThenFails")
}

func (suite *generatorsTestSuite) TestSharedFilesAreKept() {
	response := filepath.Join(suite.cli.RootPath, "internal/framework/http/handlers/response.go")
	pagination := filepath.Join(suite.cli.RootPath, "internal/domain/pagination.go")
	suite.Require().NoError(os.WriteFile(response, []byte("// customized\n"), 0o644))
	suite.Require().NoError(os.WriteFile(pagination, []byte("// customized\n"), 0o644))

	suite.Require().NoError(suite.cli.createHttpHandlerResponseFile())
	suite.Require().NoError(suite.cli.createPaginationDomainFiles())

	suite.Equal("// customized\n", suite.read("internal/framework/http/handlers/response.go"))
	suite.Equal("// customized\n", suite.read("internal/domain/pagination.go"))

	// the transactor is shared by the auth repositories and every entity
	for _, rel := range []string{"internal/domain/transactor.go", "internal/framework/repository/gorm/transactor.go"} {
		suite.Require().NoError(os.WriteFile(filepath.Join(suite.cli.RootPath, rel), []byte("// customized\n"), 0o644))
	}
	suite.Require().NoError(suite.cli.createTransactorFiles())
	suite.Equal("// customized\n", suite.read("internal/domain/transactor.go"))
	suite.Equal("// customized\n", suite.read("internal/framework/repository/gorm/transactor.go"))
}

func (suite *generatorsTestSuite) TestGeneratorsFailWithoutProjectStructure() {
	suite.cli.RootPath = suite.T().TempDir()

	suite.Error(suite.cli.CreateHandlerFile("login"))
	suite.Error(suite.cli.CreateMiddleware("auth"))
	suite.Error(suite.cli.createMainFile(false))
	suite.Error(suite.cli.createEngineFile(false))
}

// TestAuthFiles generates everything WithAuth creates, except running the
// migrations, which needs a database.
func (suite *generatorsTestSuite) TestAuthFiles() {
	suite.Require().NoError(suite.cli.createAuthMigrations())
	suite.Require().NoError(suite.cli.createMainFile(true))
	suite.Require().NoError(suite.cli.createAuthDomainFiles())
	suite.Require().NoError(suite.cli.createAuthFrameworkFiles())
	suite.Require().NoError(suite.cli.createAuthUsecaseFiles())
	suite.Require().NoError(suite.cli.createAuthMocksFiles())

	files := projectFiles(suite.T(), suite.cli.RootPath)
	for _, want := range []string{
		"cmd/main.go",
		"internal/domain/user.go",
		"internal/domain/user_test.go",
		"internal/domain/token.go",
		"internal/domain/cache.go",
		"internal/domain/mailer.go",
		"internal/framework/auth/opaque_token_manager.go",
		"internal/framework/auth/token_cleanup.go",
		"internal/framework/auth/token_cleanup_test.go",
		"internal/framework/crypto/bcrypt.go",
		"internal/framework/crypto/bcrypt_test.go",
		"internal/framework/database/db.go",
		"internal/framework/database/db_test.go",
		"internal/framework/engine/engine.go",
		"internal/framework/http/routes/routes.go",
		"internal/framework/http/middlewares/auth_middleware.go",
		"internal/framework/http/handlers/auth.go",
		"internal/framework/http/handlers/account.go",
		"internal/framework/http/handlers/sessions.go",
		"internal/framework/mail/console_mailer.go",
		"internal/framework/mail/console_mailer_test.go",
		"internal/framework/mail/async_mailer.go",
		"internal/framework/mail/async_mailer_test.go",
		"internal/framework/mail/smtp_mailer.go",
		"internal/framework/mail/email_templates.go",
		"internal/framework/models/user.go",
		"internal/framework/repository/gorm/user_repository.go",
		"internal/framework/repository/sql/user_repository.go",
		"internal/usecase/auth.go",
		"internal/usecase/registration_test.go",
		"internal/usecase/auth_test.go",
		"internal/usecase/account_test.go",
		"internal/usecase/email_lookup_test.go",
		"internal/usecase/registration.go",
		"internal/usecase/users_test.go",
		"internal/usecase/account.go",
		"internal/usecase/users.go",
		"internal/framework/http/handlers/registration.go",
		"internal/framework/http/handlers/account_test.go",
		"internal/framework/http/routes/routes_test.go",
		"internal/usecase/sessions_test.go",
		"internal/domain/transactor.go",
		"internal/framework/repository/gorm/transactor.go",
		"internal/framework/repository/gorm/transactor_test.go",
		"internal/framework/auth/opaque_token_manager_test.go",
		"internal/mocks/transactor.go",
		"internal/usecase/sessions.go",
		"internal/mocks/user_repository.go",
		"internal/mocks/opaque_token_manager.go",
		"internal/mocks/cache.go",
		"internal/framework/http/handlers/auth_refresh_cookie_test.go",
		"internal/framework/http/handlers/request_validation_test.go",
		"internal/framework/http/handlers/authentication_required_test.go",
		"internal/framework/http/handlers/error_responses_test.go",
		"internal/framework/http/middlewares/auth_middleware_test.go",
	} {
		suite.Contains(files, want)
	}

	assertGoFilesParse(suite.T(), suite.cli.RootPath)
	suite.Contains(suite.read("internal/framework/engine/engine.go"), `"github.com/acme/shop/internal/usecase"`)
	suite.Contains(suite.read("internal/framework/engine/engine.go"), `{Name: "rate_limit", Service: app.RateLimiter}`,
		"the readiness reports the rate limit")
	suite.Contains(suite.read("internal/framework/engine/engine.go"), "refreshCookie.Path = routes.AuthBasePath")
}

// TestConstructorsAreNamedAfterTheirType checks the convention of the
// generated handlers, usecases and middlewares: the constructor of X is NewX.
// Domain factories, such as NewAccessToken returning *Token, are not checked.
func (suite *generatorsTestSuite) TestConstructorsAreNamedAfterTheirType() {
	suite.Require().NoError(suite.cli.createAuthDomainFiles())
	suite.Require().NoError(suite.cli.createAuthFrameworkFiles())
	suite.Require().NoError(suite.cli.createAuthUsecaseFiles())
	suite.Require().NoError(suite.cli.createAuthMocksFiles())

	checked := 0
	fset := token.NewFileSet()
	for _, rel := range projectFiles(suite.T(), suite.cli.RootPath) {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, readFile(suite.T(), suite.cli.RootPath, rel), 0)
		suite.Require().NoError(err, rel)

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "New") ||
				fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
				continue
			}

			result := fn.Type.Results.List[0].Type
			if star, ok := result.(*ast.StarExpr); ok {
				result = star.X
			}
			ident, ok := result.(*ast.Ident)
			if !ok || !hasAnySuffix(ident.Name, "Handler", "Usecase", "Middleware") {
				continue
			}

			checked++
			suite.Equal("New"+ident.Name, fn.Name.Name, "%s: constructor of %s", rel, ident.Name)
		}
	}
	suite.Greater(checked, 30, "the constructors of the generated code must be checked")
}

func hasAnySuffix(s string, suffixes ...string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}

// TestEveryErrorHasACategory checks the errors of the generated code (each
// package-level ErrX), so none is answered with 500 or Internal:
//   - the categories (domain/err.go, errors.New) are mapped to an HTTP status
//     in response.go and to a gRPC code in grpc/servers/errors.go;
//   - a business error is a NewError of a category, or a fmt.Errorf wrapping
//     another error, such as ErrCarNotFound wrapping ErrNotFound;
//   - the errors of the transport (those of the handlers package) are mapped
//     one by one in response.go.
func (suite *generatorsTestSuite) TestEveryErrorHasACategory() {
	grpc := true
	suite.cli.grpc = &grpc
	for _, folder := range GrpcFolders {
		suite.Require().NoError(os.MkdirAll(filepath.Join(suite.cli.RootPath, folder), 0o755))
	}
	suite.Require().NoError(suite.cli.createDomainErrFile())
	suite.Require().NoError(suite.cli.createMiddlewareErrFile())
	suite.Require().NoError(suite.cli.createGrpcServerFiles(false))
	suite.Require().NoError(suite.cli.createAuthDomainFiles())
	suite.Require().NoError(suite.cli.createAuthFrameworkFiles())
	suite.Require().NoError(suite.cli.createAuthUsecaseFiles())
	suite.Require().NoError(suite.cli.createEntityDomain("cars"))

	httpMapping := suite.read("internal/framework/http/handlers/response.go")
	grpcMapping := suite.read("internal/framework/grpc/servers/errors.go")

	categories := []string{"ErrInvalid", "ErrUnauthorized", "ErrForbidden", "ErrNotFound", "ErrConflict", "ErrTooManyRequests", "ErrUnavailable"}
	var kinds, business, transport []string
	fset := token.NewFileSet()
	for _, rel := range projectFiles(suite.T(), suite.cli.RootPath) {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, readFile(suite.T(), suite.cli.RootPath, rel), 0)
		suite.Require().NoError(err, rel)

		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if !strings.HasPrefix(name.Name, "Err") || i >= len(vs.Values) {
						continue
					}
					where := rel + ": " + name.Name
					value := vs.Values[i]
					switch {
					case isErrorsNew(value) && rel == "internal/domain/err.go":
						kinds = append(kinds, name.Name)
					case file.Name.Name == "commands" || file.Name.Name == "engine":
						// errors of the process (the commands, the startup), which
						// no client gets: they are printed or end the app
						continue
					case file.Name.Name == "handlers":
						transport = append(transport, name.Name)
						suite.Contains(httpMapping, "errors.Is(err, "+name.Name+")", "%s is not mapped in response.go", where)
					case isCall(value, "NewError"), isCall(value, "WithRetryAfter") && isCall(value.(*ast.CallExpr).Args[0], "NewError"):
						// an error of a category, or one with its wait
						business = append(business, name.Name)
						call := value.(*ast.CallExpr)
						if isCall(call, "WithRetryAfter") {
							call = call.Args[0].(*ast.CallExpr)
						}
						suite.Contains(categories, errorIdent(call.Args[0]), "%s: NewError of an unknown category", where)
					case isCall(value, "Errorf"):
						business = append(business, name.Name)
						suite.NotEmpty(errorIdents(value.(*ast.CallExpr).Args), "%s wraps no error", where)
					default:
						suite.Fail("error without a category", "%s: use NewError of a category of domain/err.go", where)
					}
				}
			}
		}
	}

	suite.ElementsMatch(categories, kinds)
	for _, kind := range kinds {
		suite.Contains(httpMapping, "{domain."+kind+", http.Status", "%s has no HTTP status", kind)
		suite.Contains(grpcMapping, "{domain."+kind+", codes.", "%s has no gRPC code", kind)
	}
	suite.Greater(len(business), 15, "the business errors of the generated code must be checked")
	suite.Greater(len(transport), 5, "the transport errors of the handlers must be checked")
}

// isCall tells whether expr calls fn, as fn(...) or pkg.fn(...).
func isCall(expr ast.Expr, fn string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name == fn
	case *ast.SelectorExpr:
		return f.Sel.Name == fn
	}
	return false
}

// errorIdent is the name of an error given as ErrX or pkg.ErrX.
func errorIdent(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func errorIdents(exprs []ast.Expr) []string {
	var names []string
	for _, expr := range exprs {
		if name := errorIdent(expr); strings.HasPrefix(name, "Err") {
			names = append(names, name)
		}
	}
	return names
}

func isErrorsNew(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "errors" && sel.Sel.Name == "New"
}

// TestGormRepositoriesTakePartInTransactions checks that every GORM query
// starts from conn(ctx, r.db): a query from r.db directly would run outside
// the transaction of the use case, which could not roll it back.
func (suite *generatorsTestSuite) TestGormRepositoriesTakePartInTransactions() {
	suite.Require().NoError(suite.cli.createGormRepositoriesFrameworkFiles())
	suite.Require().NoError(suite.cli.createEntityGormRepo("cars"))

	checked := 0
	for _, rel := range projectFiles(suite.T(), suite.cli.RootPath) {
		if !strings.HasPrefix(rel, "internal/framework/repository/gorm/") || !strings.HasSuffix(rel, "_repository.go") {
			continue
		}
		code := suite.read(rel)
		checked++
		suite.NotContains(code, "r.db.", "%s: a query does not start from conn(ctx, r.db)", rel)
		suite.Contains(code, "conn(ctx, r.db)", rel)
	}
	suite.Equal(4, checked, "user, token, admin action and car repositories")
}

// TestGormRepositoriesAreTestedOnTheDatabaseOfTheProject checks that the
// repository tests run on a container of the database of .env, with its
// driver for the migrations.
func (suite *generatorsTestSuite) TestGormRepositoriesAreTestedOnTheDatabaseOfTheProject() {
	cases := map[string]struct{ module, image, settings string }{
		"postgres": {"modules/postgres", `"postgres:18-alpine"`, "shipwavedb.Postgres"},
		"mysql":    {"modules/mysql", `"mysql:8.4"`, "shipwavedb.Mysql"},
		"mariadb":  {"modules/mariadb", `"mariadb:10.6"`, "shipwavedb.MariaDB"},
	}

	for dbType, tc := range cases {
		cli := newTestCli(suite.T(), "github.com/acme/shop", dbType)
		suite.Require().NoError(cli.createGormRepositoriesFrameworkFiles(), dbType)

		code := readFile(suite.T(), cli.RootPath, "internal/framework/repository/gorm/database_test.go")
		suite.Contains(code, `"github.com/testcontainers/testcontainers-go/`+tc.module+`"`, dbType)
		suite.Contains(code, tc.image, dbType)
		suite.Contains(code, "Type:     "+tc.settings+",", dbType)
		suite.Equal(dbType == "postgres", strings.Contains(code, `SSLMode:  "disable"`), dbType)
		suite.Equal(dbType != "postgres", strings.Contains(code, "cfg.MultiStatements = true"), dbType)
		for _, name := range []string{"user_repository_test.go", "token_repository_test.go"} {
			suite.FileExists(filepath.Join(cli.RootPath, "internal/framework/repository/gorm", name), dbType)
		}
	}
}

// TestMessagingAndAuthShareTheDatabaseTests checks that the messaging and
// the auth, in either order, create database_test.go once, which starts the
// database of the project for the tests of both.
func (suite *generatorsTestSuite) TestMessagingAndAuthShareTheDatabaseTests() {
	for _, messagingFirst := range []bool{true, false} {
		cli := newTestCli(suite.T(), "github.com/acme/shop", "mysql")
		uses := true
		cli.messaging = &uses
		steps := []func() error{cli.createMessagingFiles, cli.createGormRepositoriesFrameworkFiles}
		if !messagingFirst {
			steps[0], steps[1] = steps[1], steps[0]
		}

		for _, step := range steps {
			suite.Require().NoError(step(), "messaging first: %v", messagingFirst)
		}

		code := readFile(suite.T(), cli.RootPath, "internal/framework/repository/gorm/database_test.go")
		suite.Contains(code, `"mysql:8.4"`, "messaging first: %v", messagingFirst)
	}
}

func (suite *generatorsTestSuite) TestGormRepositoriesNeedASupportedDatabase() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "sqlite")

	err := cli.createGormRepositoriesFrameworkFiles()

	suite.ErrorIs(err, ErrUnsupportedDatabase)
	suite.NoFileExists(filepath.Join(cli.RootPath, "internal/framework/repository/gorm/database_test.go"))
}

// TestSuccessMessagesHaveOneFormat checks that no handler sends a bare string
// or an ad hoc map as data: messages go through RespondMessage, so every one
// is {"data": {"message": "..."}}.
func (suite *generatorsTestSuite) TestSuccessMessagesHaveOneFormat() {
	suite.Require().NoError(suite.cli.createWelcomeHandlerFile())
	suite.Require().NoError(suite.cli.createAuthFrameworkFiles())

	checked := 0
	fset := token.NewFileSet()
	for _, rel := range projectFiles(suite.T(), suite.cli.RootPath) {
		if !strings.HasPrefix(rel, "internal/framework/http/handlers/") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, suite.read(rel), 0)
		suite.Require().NoError(err, rel)

		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok || (fn.Name != "RespondSuccess" && fn.Name != "RespondCreated") {
				return true
			}
			checked++
			switch arg := call.Args[1].(type) {
			case *ast.BasicLit:
				suite.Fail("bare string as data", "%s: %s(w, %s): use RespondMessage", rel, fn.Name, arg.Value)
			case *ast.CompositeLit:
				if _, ok := arg.Type.(*ast.MapType); ok {
					suite.Fail("ad hoc map as data", "%s: %s(w, map[...]{...}): use RespondMessage or a response type", rel, fn.Name)
				}
			}
			return true
		})
	}
	suite.Greater(checked, 5, "the handlers must be checked")
}
