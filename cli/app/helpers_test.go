package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gertd/go-pluralize"
	"github.com/stretchr/testify/require"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
	"github.com/tiagocosta/shipwave/pkg/database"
)

// isolateEnv, fakeGo and goCalls delegate to the helpers shared by the CLI packages.
func isolateEnv(t *testing.T)                       { testutil.IsolateEnv(t) }
func fakeGo(t *testing.T) string                    { return testutil.FakeGo(t) }
func goCalls(t *testing.T, logPath string) []string { return testutil.GoCalls(t, logPath) }

// newTestCli returns a CLI rooted at a fresh temp dir with the whole project structure created.
func newTestCli(t *testing.T, appName, dbType string) *ShipwaveCli {
	t.Helper()
	cli := &ShipwaveCli{
		RootPath: t.TempDir(),
		Version:  DevelVersion,
		config:   &projectConfig{AppName: appName, Database: database.Settings{Type: dbType}},
		plur:     pluralize.NewClient(),
	}
	require.NoError(t, cli.createProjectStructure(Folders))
	return cli
}

// projectFiles returns every file under root, as slash-separated paths relative to root.
func projectFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	require.NoError(t, err)
	return files
}

// readFile returns the content of a file relative to root.
func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	require.NoError(t, err)
	return string(b)
}

// assertGoFilesParse checks that every generated .go file is syntactically valid
// and has no "<no value>" left by a missing template field.
func assertGoFilesParse(t *testing.T, root string) {
	t.Helper()
	fset := token.NewFileSet()
	for _, rel := range projectFiles(t, root) {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		content := readFile(t, root, rel)
		require.NotContains(t, content, "<no value>", rel)
		_, err := parser.ParseFile(fset, rel, content, parser.AllErrors)
		require.NoError(t, err, rel)
	}
}

// assertNoGrpcImports checks that no generated .go file imports gRPC, as in a
// project created without --with-grpc.
// assertNoMessagingImports checks that no Go file of the project imports the
// RabbitMQ client or amqpx: a project without --with-messaging does not
// depend on them.
func assertNoMessagingImports(t *testing.T, root string) {
	t.Helper()
	fset := token.NewFileSet()
	for _, rel := range projectFiles(t, root) {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, readFile(t, root, rel), parser.ImportsOnly)
		require.NoError(t, err, rel)
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			require.False(t, path == "github.com/rabbitmq/amqp091-go" || path == ShipwaveModule+"/pkg/amqpx",
				"%s imports %s", rel, path)
		}
	}
}

func assertNoGrpcImports(t *testing.T, root string) {
	t.Helper()
	fset := token.NewFileSet()
	for _, rel := range projectFiles(t, root) {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, readFile(t, root, rel), parser.ImportsOnly)
		require.NoError(t, err, rel)
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			require.False(t, strings.HasPrefix(path, "google.golang.org/grpc") || path == ShipwaveModule+"/pkg/grpcx",
				"%s imports %s", rel, path)
		}
	}
}

func assertNoTelemetryImports(t *testing.T, root string) {
	t.Helper()
	fset := token.NewFileSet()
	for _, rel := range projectFiles(t, root) {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, rel, readFile(t, root, rel), parser.ImportsOnly)
		require.NoError(t, err, rel)
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			require.False(t, strings.HasPrefix(path, "go.opentelemetry.io/") || path == ShipwaveModule+"/pkg/tracex" ||
				strings.HasPrefix(path, ShipwaveModule+"/pkg/metricx"),
				"%s imports %s", rel, path)
		}
	}
}
