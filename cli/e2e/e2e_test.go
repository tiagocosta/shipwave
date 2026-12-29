//go:build e2e

// Package e2e generates projects with the real shipwave binary and the real go
// tool, then builds, vets, tests and gofmt-checks them, so the templates are
// checked the way users get them.
//
// It is slow and needs the module dependencies in the Go module cache or
// network access. Run it with:
//
//	make test_e2e
package e2e

import (
	"bytes"
	"errors"
	"go/format"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

const shipwaveModule = "github.com/tiagocosta/shipwave"

// result is the outcome of a command run during the setup.
type result struct {
	out  string
	code int
}

type e2eTestSuite struct {
	suite.Suite
	shipwaveDir string
	realGo      string
	cli         string
	workDir     string

	basic    string // project created with "new shop"
	auth     string // project created with "new github.com/acme/store --with-auth"
	newBasic result
	newAuth  result

	grpcBasic    string // project created with "new gshop --with-grpc"
	grpcAuth     string // project created with "new github.com/acme/gstore --with-auth --with-grpc --router chi"
	newGrpcBasic result
	newGrpcAuth  result
	makeSteps    map[string]result

	// routerProjects are the projects created with "--router chi" and
	// "--router gin", basic and with auth, by folder
	routerProjects map[string]routerProject
}

type routerProject struct {
	router string
	auth   bool
	new    result
}

// otherRouters are the routers besides std, the default one the projects above use.
var otherRouters = map[string]string{
	"chi": "github.com/go-chi/chi/v5",
	"gin": "github.com/gin-gonic/gin",
}

func TestE2ETestSuite(t *testing.T) {
	suite.Run(t, new(e2eTestSuite))
}

// SetupSuite builds the CLI and generates the projects once: it is the slow part.
func (suite *e2eTestSuite) SetupSuite() {
	var err error
	suite.shipwaveDir, err = filepath.Abs(filepath.Join("..", ".."))
	suite.Require().NoError(err)
	suite.realGo, err = exec.LookPath("go")
	suite.Require().NoError(err)

	tmp := suite.T().TempDir()
	suite.workDir = filepath.Join(tmp, "work")
	suite.cli = filepath.Join(tmp, "shipwave")
	if runtime.GOOS == "windows" {
		suite.cli += ".exe"
	}
	suite.Require().NoError(os.Mkdir(suite.workDir, 0o755))

	build := exec.Command(suite.realGo, "build", "-o", suite.cli, ".")
	build.Dir = suite.shipwaveDir
	build.Env = append(os.Environ(), "GOWORK=off")
	out, err := build.CombinedOutput()
	suite.Require().NoError(err, "building shipwave: %s", out)

	suite.basic = filepath.Join(suite.workDir, "shop")
	// --shipwave-path makes the "go mod tidy" run by the CLI resolve the code under
	// test instead of a published version of the framework
	suite.newBasic = suite.shipwaveCli(suite.workDir, "new", "shop", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(suite.newBasic.code, suite.newBasic.out)

	suite.auth = filepath.Join(suite.workDir, "store")
	suite.newAuth = suite.shipwaveCli(suite.workDir, "new", "github.com/acme/store", "--with-auth", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(suite.auth, suite.newAuth.out)

	suite.grpcBasic = filepath.Join(suite.workDir, "gshop")
	suite.newGrpcBasic = suite.shipwaveCli(suite.workDir, "new", "gshop", "--with-grpc", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(suite.newGrpcBasic.code, suite.newGrpcBasic.out)

	suite.grpcAuth = filepath.Join(suite.workDir, "gstore")
	suite.newGrpcAuth = suite.shipwaveCli(suite.workDir, "new", "github.com/acme/gstore", "--with-auth", "--with-grpc",
		"--router", "chi", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(suite.grpcAuth, suite.newGrpcAuth.out)

	suite.routerProjects = map[string]routerProject{}
	for router := range otherRouters {
		for _, auth := range []bool{false, true} {
			name := "shop" + router
			args := []string{"new", name, "--router", router, "--shipwave-path", suite.shipwaveDir}
			if auth {
				name = "store" + router
				args = []string{"new", name, "--with-auth", "--router", router, "--shipwave-path", suite.shipwaveDir}
			}
			project := routerProject{router: router, auth: auth, new: suite.shipwaveCli(suite.workDir, args...)}
			suite.Require().DirExists(filepath.Join(suite.workDir, name), project.new.out)
			suite.routerProjects[name] = project
		}
	}

	suite.makeSteps = map[string]result{}
	for _, args := range [][]string{
		{"make", "entity", "car"},
		{"make", "entity", "OrderItem"},
		{"make", "handler", "ping"},
		{"make", "middleware", "audit"},
		{"make", "migration", "create_cars_table"},
	} {
		suite.makeSteps[strings.Join(args, " ")] = suite.shipwaveCli(suite.auth, args...)
	}
}

// env is the environment of every command: no workspace, and a database
// address where nothing listens, so the auth migrations fail fast and no real
// database is touched.
func (suite *e2eTestSuite) env() []string {
	return append(os.Environ(),
		"GOWORK=off",
		"GOFLAGS=",
		"DATABASE_HOST=127.0.0.1",
		"DATABASE_PORT=1",
	)
}

func (suite *e2eTestSuite) exec(dir, name string, args ...string) result {
	return suite.execEnv(dir, nil, name, args...)
}

// execEnv runs a command with env added to suite.env(): a variable set in
// both takes env's value.
func (suite *e2eTestSuite) execEnv(dir string, env []string, name string, args ...string) result {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(suite.env(), env...)
	out, err := cmd.CombinedOutput()

	code := 0
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exitErr.ExitCode()
	} else {
		suite.Require().NoError(err, "running %s %v", name, args)
	}
	return result{out: string(out), code: code}
}

func (suite *e2eTestSuite) shipwaveCli(dir string, args ...string) result {
	return suite.exec(dir, suite.cli, args...)
}

func (suite *e2eTestSuite) goTool(dir string, args ...string) result {
	return suite.exec(dir, suite.realGo, args...)
}

// assertProjectWorks builds, vets and tests a generated project and checks
// that its Go files are gofmt-formatted.
func (suite *e2eTestSuite) assertProjectWorks(dir string) {
	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	suite.Require().NoError(err)
	suite.Contains(string(goMod), "replace "+shipwaveModule+" => "+suite.shipwaveDir)

	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-count=1", "./..."},
	} {
		res := suite.goTool(dir, args...)
		suite.Zero(res.code, "go %s:\n%s", strings.Join(args, " "), res.out)
	}

	suite.Empty(suite.unformattedFiles(dir), "generated files must be gofmt-formatted")
	suite.Empty(suite.modernizeHints(dir), "generated files must have no modernize hints")
}

// modernize is the analyzer of "make lint": keep it in step with MODERNIZE in
// the Makefile.
const modernize = "golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@v0.53.0"

// modernizeHints runs modernize, the analyzer behind gopls's hints, on the
// project: the lines it reports, except those of the code protoc generates.
func (suite *e2eTestSuite) modernizeHints(dir string) []string {
	res := suite.goTool(dir, "run", modernize, "./...")
	var reports, hints []string
	for line := range strings.SplitSeq(res.out, "\n") {
		if !strings.Contains(line, ".go:") {
			continue
		}
		reports = append(reports, line)
		if !strings.Contains(line, ".pb.go:") {
			hints = append(hints, line)
		}
	}
	// it fails with reports to make; without any, it did not run
	if res.code != 0 {
		suite.Require().NotEmpty(reports, "modernize did not run:\n%s", res.out)
	}
	return hints
}

// unformattedFiles lists the .go files whose content differs from gofmt's.
func (suite *e2eTestSuite) unformattedFiles(dir string) []string {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		formatted, err := format.Source(src)
		if err != nil || !bytes.Equal(src, formatted) {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, rel)
		}
		return nil
	})
	suite.Require().NoError(err)
	return files
}

func (suite *e2eTestSuite) TestBasicProject() {
	suite.Contains(suite.newBasic.out, "Creating project 'shop'")
	suite.Contains(suite.newBasic.out, "Project 'shop' created in ./shop\n", "the run ends saying what it created")
	suite.Contains(suite.newBasic.out, "\nNext steps:\n  cd shop\n")
	suite.assertProjectWorks(suite.basic)
}

func (suite *e2eTestSuite) TestGrpcProjects() {
	suite.Contains(suite.newGrpcBasic.out, "Creating project 'gshop'")
	suite.Contains(suite.newGrpcAuth.out, "the auth migrations could not be applied", "nothing listens on the database port")

	for _, dir := range []string{suite.grpcBasic, suite.grpcAuth} {
		suite.FileExists(filepath.Join(dir, "internal/framework/server/grpc.go"))
		suite.FileExists(filepath.Join(dir, "internal/framework/config/grpc_clients.go"))
		suite.DirExists(filepath.Join(dir, "proto"))
		suite.assertProjectWorks(dir)
	}
	// with the auth, the gRPC server authenticates the access tokens
	suite.FileExists(filepath.Join(suite.grpcAuth, "internal/framework/grpc/interceptors/authenticator.go"))
	suite.NoFileExists(filepath.Join(suite.grpcBasic, "internal/framework/grpc/interceptors/authenticator.go"))
}

// A project created without --with-grpc has no gRPC code: not even the
// dependency.
func (suite *e2eTestSuite) TestProjectsWithoutGrpcDoNotDependOnIt() {
	dirs := []string{suite.basic, suite.auth}
	for name := range suite.routerProjects {
		dirs = append(dirs, filepath.Join(suite.workDir, name))
	}

	for _, dir := range dirs {
		res := suite.goTool(dir, "list", "-deps", "./...")
		suite.Require().Zero(res.code, res.out)
		suite.NotContains(res.out, "google.golang.org/grpc", dir)

		goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		suite.Require().NoError(err)
		suite.NotContains(string(goMod), "google.golang.org/grpc", dir)
		suite.NoFileExists(filepath.Join(dir, "internal/framework/server/grpc.go"), dir)
	}
}

// "make proto" generates the Go code of every .proto, in the package named
// after its folder, and the project builds with it. It needs protoc and its
// Go plugins: the test is skipped without them.
// requireProtoTools skips the test when the tools of "make proto" are not
// installed.
func (suite *e2eTestSuite) requireProtoTools() {
	for _, tool := range []string{"make", "protoc", "protoc-gen-go", "protoc-gen-go-grpc"} {
		if _, err := exec.LookPath(tool); err != nil {
			suite.T().Skipf("%s is not installed", tool)
		}
	}
}

func (suite *e2eTestSuite) TestMakeProto() {
	suite.requireProtoTools()
	protos := map[string]string{
		"users/v1/users.proto": `syntax = "proto3";

package users.v1;

service UserDirectory {
  rpc GetUser(GetUserRequest) returns (GetUserResponse);
}

message GetUserRequest {
  uint64 id = 1;
}

message GetUserResponse {
  uint64 id = 1;
  string email = 2;
}
`,
		// imports another contract: each file is mapped to its package
		"orders/v1/orders.proto": `syntax = "proto3";

package orders.v1;

import "users/v1/users.proto";

service Orders {
  rpc Customer(CustomerRequest) returns (users.v1.GetUserResponse);
}

message CustomerRequest {
  uint64 order_id = 1;
}
`,
	}
	for name, content := range protos {
		path := filepath.Join(suite.grpcAuth, "proto", name)
		suite.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		suite.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
	}
	defer func() {
		suite.NoError(os.RemoveAll(filepath.Join(suite.grpcAuth, "proto", "users")))
		suite.NoError(os.RemoveAll(filepath.Join(suite.grpcAuth, "proto", "orders")))
		suite.NoError(os.RemoveAll(filepath.Join(suite.grpcAuth, "internal/framework/grpc/usersv1")))
		suite.NoError(os.RemoveAll(filepath.Join(suite.grpcAuth, "internal/framework/grpc/ordersv1")))
	}()

	res := suite.exec(suite.grpcAuth, "make", "proto")
	suite.Require().Zero(res.code, res.out)

	for _, file := range []string{"usersv1/users.pb.go", "usersv1/users_grpc.pb.go", "ordersv1/orders.pb.go", "ordersv1/orders_grpc.pb.go"} {
		suite.FileExists(filepath.Join(suite.grpcAuth, "internal/framework/grpc", file))
	}
	build := suite.goTool(suite.grpcAuth, "build", "./...")
	suite.Zero(build.code, build.out)
}

// "make grpc-service" creates a service that works once "make proto" made
// its code and the engine registers it with the lines the command prints.
// In the auth project, the engine tests serve it, so its auth rule must be
// declared.
func (suite *e2eTestSuite) TestMakeGrpcService() {
	suite.requireProtoTools()

	for _, dir := range []string{suite.grpcBasic, suite.grpcAuth} {
		suite.Run(filepath.Base(dir), func() { suite.makeGrpcService(dir) })
	}
}

func (suite *e2eTestSuite) makeGrpcService(dir string) {
	enginePath := filepath.Join(dir, "internal/framework/engine/engine.go")
	engine, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)
	defer func() {
		suite.NoError(os.WriteFile(enginePath, engine, 0o644))
		for _, rel := range []string{
			"proto/billing",
			"internal/framework/grpc/billingv1",
			"internal/framework/grpc/servers/billing.go",
			"internal/framework/grpc/servers/billing_test.go",
		} {
			suite.NoError(os.RemoveAll(filepath.Join(dir, rel)))
		}
	}()

	res := suite.shipwaveCli(dir, "make", "grpc-service", "billing")
	suite.Require().Zero(res.code, res.out)
	register, imports := nextSteps(res.out)
	suite.Require().NotEmpty(register, res.out)
	suite.Require().NotEmpty(imports, res.out)

	res = suite.exec(dir, "make", "proto")
	suite.Require().Zero(res.code, res.out)

	patched := strings.Replace(string(engine), "import (\n", "import (\n\t"+strings.Join(imports, "\n\t")+"\n", 1)
	patched = strings.Replace(patched, "func (app *App) registerGrpcServices() {\n",
		"func (app *App) registerGrpcServices() {\n\t"+strings.Join(register, "\n\t")+"\n", 1)
	suite.Require().NoError(os.WriteFile(enginePath, []byte(patched), 0o644))

	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-count=1", "./internal/framework/..."},
	} {
		res := suite.goTool(dir, args...)
		suite.Zero(res.code, "go %s:\n%s", strings.Join(args, " "), res.out)
	}
}

// TestMakeHttpClient creates an HTTP client, wires it in the engine with
// the lines the command prints, and builds, vets, tests and gofmt-checks the
// project: the adapter's test runs against its own test server.
func (suite *e2eTestSuite) TestMakeHttpClient() {
	for _, dir := range []string{suite.basic, suite.auth} {
		suite.Run(filepath.Base(dir), func() { suite.makeHttpClient(dir) })
	}
}

func (suite *e2eTestSuite) makeHttpClient(dir string) {
	enginePath := filepath.Join(dir, "internal/framework/engine/engine.go")
	engine, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)
	engineTestPath := filepath.Join(dir, "internal/framework/engine/engine_test.go")
	engineTest, err := os.ReadFile(engineTestPath)
	suite.Require().NoError(err)
	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	suite.Require().NoError(err)
	goSum, err := os.ReadFile(filepath.Join(dir, "go.sum"))
	suite.Require().NoError(err)
	defer func() {
		suite.NoError(os.WriteFile(enginePath, engine, 0o644))
		suite.NoError(os.WriteFile(engineTestPath, engineTest, 0o644))
		suite.NoError(os.WriteFile(filepath.Join(dir, "go.mod"), goMod, 0o644))
		suite.NoError(os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o644))
		for _, rel := range []string{
			"internal/domain/payment_gateway_client.go",
			"internal/framework/clients",
			"internal/mocks/payment_gateway_client.go",
		} {
			suite.NoError(os.RemoveAll(filepath.Join(dir, rel)))
		}
	}()

	res := suite.shipwaveCli(dir, "make", "http-client", "PaymentGateway")
	suite.Require().Zero(res.code, res.out)
	field := printedLines(res.out, "add the client to Clients")
	init := printedLines(res.out, "create it in initHttpClients")
	imports := printedLines(res.out, "with the imports:")
	testConfig := printedLines(res.out, "configure it in testConfig")
	suite.Require().Len(field, 1, res.out)
	suite.Require().Len(init, 5, res.out)
	suite.Require().NotEmpty(imports, res.out)
	suite.Require().Len(testConfig, 1, res.out)

	patched := strings.Replace(string(engine), "import (\n", "import (\n\t"+strings.Join(imports, "\n\t")+"\n", 1)
	patched = strings.Replace(patched, "type Clients struct {\n", "type Clients struct {\n\t"+field[0]+"\n", 1)
	patched = strings.Replace(patched, "func (app *App) initHttpClients() error {\n",
		"func (app *App) initHttpClients() error {\n\t"+strings.Join(init, "\n\t")+"\n", 1)
	suite.Require().NotEqual(string(engine), patched)
	suite.Require().NoError(os.WriteFile(enginePath, []byte(patched), 0o644))
	patchedTest := strings.Replace(string(engineTest), "\treturn cfg\n}\n", "\t"+testConfig[0]+"\n\treturn cfg\n}\n", 1)
	suite.Require().NotEqual(string(engineTest), patchedTest)
	suite.Require().NoError(os.WriteFile(engineTestPath, []byte(patchedTest), 0o644))

	// the imports go in order, as an editor puts them: the printed lines
	// themselves are already formatted
	res = suite.exec(dir, "gofmt", "-w", enginePath, engineTestPath)
	suite.Require().Zero(res.code, res.out)
	formatted, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)
	suite.Contains(string(formatted), "\t"+field[0]+"\n")
	suite.Contains(string(formatted), "\t"+strings.Join(init, "\n\t")+"\n")
	formatted, err = os.ReadFile(engineTestPath)
	suite.Require().NoError(err)
	suite.Contains(string(formatted), "\t"+testConfig[0]+"\n")

	res = suite.goTool(dir, "mod", "tidy")
	suite.Require().Zero(res.code, res.out)

	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-count=1", "./internal/framework/..."},
	} {
		res := suite.goTool(dir, args...)
		suite.Zero(res.code, "go %s:\n%s", strings.Join(args, " "), res.out)
	}
	suite.Empty(suite.unformattedFiles(dir), "the client and the lines printed must be gofmt-formatted")
}

// printedLines reads, from the output of a make command, the lines printed
// under the step whose line contains header, without the indent of the
// output: the code, as it goes in the file, one tab per level.
func printedLines(out, header string) []string {
	var lines []string
	in := false
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.Contains(line, header):
			in = true
		case in && strings.HasPrefix(line, "\t\t"):
			lines = append(lines, strings.TrimPrefix(line, "\t\t"))
		default:
			in = false
		}
	}
	return lines
}

// nextSteps reads, from the output of "make grpc-service", the lines that
// register the service and the imports they need.
func nextSteps(out string) (register, imports []string) {
	var section *[]string
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.Contains(line, "register the service in registerGrpcServices"):
			section = &register
		case strings.Contains(line, "with the imports:"):
			section = &imports
		case section != nil && strings.HasPrefix(line, "\t\t"):
			*section = append(*section, strings.TrimSpace(line))
		default:
			section = nil
		}
	}
	return register, imports
}

// The commented example of a gRPC client in the generated .env must be valid:
// uncommented, the app's config test loads it.
func (suite *e2eTestSuite) TestDotEnvGrpcClientExampleLoadsInTheApp() {
	path := filepath.Join(suite.grpcBasic, ".env")
	original, err := os.ReadFile(path)
	suite.Require().NoError(err)
	defer func() { suite.Require().NoError(os.WriteFile(path, original, 0o644)) }()

	var lines []string
	examples := 0
	for line := range strings.SplitSeq(string(original), "\n") {
		if example, ok := strings.CutPrefix(line, "# GRPC_CLIENT_BILLING_"); ok {
			line = "GRPC_CLIENT_BILLING_" + example
			examples++
		}
		if line == "GRPC_CLIENT_SERVICES=" {
			line = "GRPC_CLIENT_SERVICES=billing"
		}
		lines = append(lines, line)
	}
	suite.Require().Equal(10, examples, "every setting of a service is in the example")
	suite.Require().NoError(os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644))

	res := suite.goTool(suite.grpcBasic, "test", "-count=1", "-v",
		"-run", "TestConfigTestSuite/Test_GivenTheProjectEnvFile_WhenFromEnv_ThenItLoads", "./internal/framework/config")

	suite.Zero(res.code, res.out)
	suite.Contains(res.out, "--- PASS: TestConfigTestSuite/Test_GivenTheProjectEnvFile_WhenFromEnv_ThenItLoads", "the test must run, not be skipped")
}

// The commented example of an HTTP client in the generated .env must be
// valid: uncommented, the app's config test loads it. Every project has it.
func (suite *e2eTestSuite) TestDotEnvHttpClientExampleLoadsInTheApp() {
	path := filepath.Join(suite.basic, ".env")
	original, err := os.ReadFile(path)
	suite.Require().NoError(err)
	defer func() { suite.Require().NoError(os.WriteFile(path, original, 0o644)) }()

	var lines []string
	examples := 0
	for line := range strings.SplitSeq(string(original), "\n") {
		if example, ok := strings.CutPrefix(line, "# HTTP_CLIENT_BILLING_"); ok {
			line = "HTTP_CLIENT_BILLING_" + example
			examples++
		}
		if line == "HTTP_CLIENT_SERVICES=" {
			line = "HTTP_CLIENT_SERVICES=billing"
		}
		lines = append(lines, line)
	}
	suite.Require().Equal(11, examples, "every setting of a service is in the example")
	suite.Require().NoError(os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644))

	res := suite.goTool(suite.basic, "test", "-count=1", "-v",
		"-run", "TestConfigTestSuite/Test_GivenTheProjectEnvFile_WhenFromEnv_ThenItLoads", "./internal/framework/config")

	suite.Zero(res.code, res.out)
	suite.Contains(res.out, "--- PASS: TestConfigTestSuite/Test_GivenTheProjectEnvFile_WhenFromEnv_ThenItLoads", "the test must run, not be skipped")
}

func (suite *e2eTestSuite) TestGitignore() {
	git, err := exec.LookPath("git")
	if err != nil {
		suite.T().Skip("git not found")
	}

	// a copy, so "git init" does not touch the project the other tests build
	repo := filepath.Join(suite.T().TempDir(), "shop")
	suite.Require().NoError(os.CopyFS(repo, os.DirFS(suite.basic)))
	res := suite.exec(repo, git, "init", "-q")
	suite.Require().Zero(res.code, res.out)

	isIgnored := func(path string) bool {
		res := suite.exec(repo, git, "check-ignore", "-q", path)
		suite.Require().Contains([]int{0, 1}, res.code, "git check-ignore %s: %s", path, res.out)
		return res.code == 0
	}

	for _, path := range []string{".env", "db-data/postgres/PG_VERSION", "tmp/shopApp", "logs/app.log", "coverage.out", ".DS_Store", "internal/.DS_Store"} {
		suite.True(isIgnored(path), "%s must be ignored", path)
	}
	for _, path := range []string{".gitignore", "go.mod", "go.sum", "Makefile", "docker-compose.yml", "cmd/main.go", "migrations/1_create_cars.up.sql"} {
		suite.False(isIgnored(path), "%s must be committed", path)
	}
}

func (suite *e2eTestSuite) TestAuthProject() {
	// no database is running: the files are generated and only the migrations fail
	suite.NotZero(suite.newAuth.code, suite.newAuth.out)
	suite.Contains(suite.newAuth.out, "the auth files were generated, but the auth migrations could not be applied")
	suite.Contains(suite.newAuth.out, "shipwave migrate up")
	suite.FileExists(filepath.Join(suite.auth, "internal/framework/http/handlers/auth.go"))

	// built after the generators below ran on it
	suite.assertProjectWorks(suite.auth)
}

// The projects of the other routers are built, vetted and tested like the
// std ones: their routes tests check the same API surface, and their router
// tests the JSON 404/405 answers and the path parameters.
func (suite *e2eTestSuite) TestRouters() {
	suite.Len(suite.routerProjects, 4)

	for name, project := range suite.routerProjects {
		suite.Run(name, func() {
			dir := filepath.Join(suite.workDir, name)
			if project.auth {
				// no database is running: only the migrations fail
				suite.NotZero(project.new.code, project.new.out)
				suite.Contains(project.new.out, "the auth migrations could not be applied")
				suite.FileExists(filepath.Join(dir, "internal/framework/http/routes/routes_test.go"))
			} else {
				suite.Zero(project.new.code, project.new.out)
			}

			goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			suite.Require().NoError(err)
			for router, module := range otherRouters {
				if router == project.router {
					suite.Contains(string(goMod), module+" v", "the project requires its router")
				} else {
					suite.NotContains(string(goMod), module, "the project must not require another router")
				}
			}

			suite.assertProjectWorks(dir)
		})
	}
}

// The std projects need no router module.
func (suite *e2eTestSuite) TestStdProjectsRequireNoRouter() {
	for _, dir := range []string{suite.basic, suite.auth} {
		goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		suite.Require().NoError(err)
		for _, module := range otherRouters {
			suite.NotContains(string(goMod), module, dir)
		}
	}
}

func (suite *e2eTestSuite) TestGenerators() {
	for step, res := range suite.makeSteps {
		suite.Zero(res.code, "%s:\n%s", step, res.out)
	}

	for _, rel := range []string{
		"internal/domain/car.go",
		"internal/domain/order_item.go",
		"internal/usecase/order_item.go",
		"internal/usecase/order_item_test.go",
		"internal/framework/http/handlers/order_item.go",
		"internal/framework/http/handlers/order_item_test.go",
		"internal/framework/http/handlers/ping.go",
		"internal/framework/http/middlewares/audit.go",
	} {
		suite.FileExists(filepath.Join(suite.auth, rel))
	}

	// the auth has a RateLimitMiddleware: a second one would not compile
	taken := suite.shipwaveCli(suite.auth, "make", "middleware", "rate_limit")
	suite.NotZero(taken.code, taken.out)
	suite.Contains(taken.out, "RateLimitMiddleware is declared in")
	suite.NoFileExists(filepath.Join(suite.auth, "internal/framework/http/middlewares/rate_limit.go"))

	migrations, err := filepath.Glob(filepath.Join(suite.auth, "migrations", "*_create_cars_table.*.sql"))
	suite.Require().NoError(err)
	suite.Len(migrations, 2)
}

func (suite *e2eTestSuite) TestGeneratorsDoNotOverwrite() {
	path := filepath.Join(suite.auth, "internal/domain/car.go")
	before, err := os.ReadFile(path)
	suite.Require().NoError(err)

	res := suite.shipwaveCli(suite.auth, "make", "entity", "car")

	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "file already exists")
	after, err := os.ReadFile(path)
	suite.Require().NoError(err)
	suite.Equal(before, after)
}

func (suite *e2eTestSuite) TestCommandsOutsideAProject() {
	empty := suite.T().TempDir()

	for _, args := range [][]string{{"make", "entity", "car"}, {"migrate", "up"}} {
		res := suite.shipwaveCli(empty, args...)

		suite.Equal(1, res.code, "%v:\n%s", args, res.out)
		suite.Contains(res.out, "failed to load the project configuration", args)
		suite.NotContains(res.out, "panic", args)
	}
}

func (suite *e2eTestSuite) TestVersion() {
	res := suite.shipwaveCli(suite.workDir, "version")

	suite.Require().Zero(res.code, res.out)
	// built from the repository: Go stamps the version from its tags
	suite.Regexp(`^shipwave v\d+\.\d+\.\d+\S*\n$`, res.out)
}
