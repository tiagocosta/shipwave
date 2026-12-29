package cmd

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/app"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
)

type rootCmdTestSuite struct {
	suite.Suite
	cli    *app.ShipwaveCli
	output *bytes.Buffer
}

func TestRootCmdTestSuite(t *testing.T) {
	suite.Run(t, new(rootCmdTestSuite))
}

func (suite *rootCmdTestSuite) SetupTest() {
	testutil.IsolateEnv(suite.T())
	suite.output = testutil.CaptureOutput(suite.T())

	// run from an empty folder, outside any project
	suite.cli = app.NewShipwaveCli()
	suite.cli.RootPath = suite.T().TempDir()
}

// run executes "shipwave <args>" and returns its error and the cobra output.
func (suite *rootCmdTestSuite) run(args ...string) (string, error) {
	cmd := NewRootCmd(suite.cli)
	out := &bytes.Buffer{}
	cmd.SetArgs(args)
	cmd.SetOut(out)
	cmd.SetErr(out)
	err := cmd.Execute()
	return out.String(), err
}

func (suite *rootCmdTestSuite) TestSubcommandsAreRegistered() {
	var names []string
	for _, c := range NewRootCmd(suite.cli).Commands() {
		names = append(names, c.Name())
	}

	suite.Subset(names, []string{"version", "new", "make", "migrate"})
}

func (suite *rootCmdTestSuite) TestVersion() {
	suite.cli.Version = "v0.1.1"

	out, err := suite.run("version")

	suite.Require().NoError(err)
	suite.Equal("shipwave v0.1.1\n", out, "on the output of the command, for scripts")
	suite.Empty(suite.output.String())
}

func (suite *rootCmdTestSuite) TestErrorsAreLeftToTheCaller() {
	// main prints the error with ExitGracefully: cobra must print neither the
	// error nor the usage
	out, err := suite.run("unknown")

	suite.Require().Error(err)
	suite.Contains(err.Error(), `unknown command "unknown"`)
	suite.NotContains(out, "Error:")
	suite.NotContains(out, "Usage:")
}

func (suite *rootCmdTestSuite) TestHelp() {
	out, err := suite.run("--help")

	suite.Require().NoError(err)
	for _, name := range []string{"version", "new", "make", "migrate"} {
		suite.Contains(out, name)
	}
}

func (suite *rootCmdTestSuite) TestMigrateOutsideAProject() {
	_, err := suite.run("migrate", "up")

	suite.ErrorIs(err, app.ErrConfigNotLoaded)
}

func (suite *rootCmdTestSuite) TestMigrateWithoutSubcommandOutsideAProject() {
	_, err := suite.run("migrate")

	suite.Require().Error(err)
	suite.Contains(err.Error(), "subcommand required", "the help must not need a project")
}

func (suite *rootCmdTestSuite) TestMakeOutsideAProject() {
	_, err := suite.run("make", "entity", "cars")

	suite.ErrorIs(err, app.ErrConfigNotLoaded)
}

// commands returns every command of the tree, keyed by its path without the
// root name (e.g. "make entity"), the root itself under "".
func (suite *rootCmdTestSuite) commands() map[string]*cobra.Command {
	root := NewRootCmd(suite.cli)
	all := map[string]*cobra.Command{}

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		all[strings.TrimSpace(strings.TrimPrefix(c.CommandPath(), root.Name()))] = c
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)

	return all
}

func (suite *rootCmdTestSuite) TestUseAndShort() {
	want := map[string][2]string{
		"":                  {"shipwave", "Create and manage Shipwave web projects"},
		"version":           {"version", "Print the Shipwave CLI version"},
		"new":               {"new <name>", "Create a new Shipwave project"},
		"make":              {"make", "Generate project files (entities, handlers, migrations, consumers, gRPC...)"},
		"make consumer":     {"consumer <name> --event <event> [--from <app>]", "Create a consumer of an event, for a use case"},
		"make entity":       {"entity <name>", "Create an entity with its model, repositories, mocks, usecases and handlers"},
		"make grpc-service": {"grpc-service <name>", "Create a gRPC service: its .proto and its server"},
		"make http-client":  {"http-client <name>", "Create the client of an HTTP service: its port, adapter and mock"},
		"make handler":      {"handler <name>", "Create a handler skeleton"},
		"make middleware":   {"middleware <name>", "Create a middleware skeleton"},
		"make migration":    {"migration <name>", "Create the up and down files of a new migration"},
		"migrate":           {"migrate", "Run database migrations (up, down, reset, force)"},
		"migrate up":        {"up", "Apply all pending migrations"},
		"migrate down":      {"down [steps|all]", "Roll back migrations (one step by default)"},
		"migrate reset":     {"reset", "Roll back all migrations, then apply them again"},
		"migrate force":     {"force [version]", "Recover a dirty database after a failed migration, or set its version"},
	}

	got := map[string][2]string{}
	for path, c := range suite.commands() {
		got[path] = [2]string{c.Use, c.Short}
	}

	suite.Equal(want, got)
}

// TestShortConventions checks the conventions of the cobra built-in commands
// ("Help about any command"), so all commands read alike in the help.
func (suite *rootCmdTestSuite) TestShortConventions() {
	for path, c := range suite.commands() {
		short := c.Short
		suite.Require().NotEmpty(short, path)

		first := []rune(short)[0]
		suite.True(unicode.IsUpper(first), "%q: Short must start with an uppercase letter", path)
		suite.False(strings.HasSuffix(short, "."), "%q: Short must not end with a period", path)
		suite.LessOrEqual(len(short), 80, "%q: Short must fit in one help line", path)

		verb := strings.Fields(short)[0]
		suite.False(strings.HasSuffix(verb, "s"), "%q: Short must start with an imperative verb, not %q", path, verb)
	}
}

// TestUseMatchesArgs checks that <arg> marks a required argument and [arg] an
// optional one, as the help shows them.
func (suite *rootCmdTestSuite) TestUseMatchesArgs() {
	for path, c := range suite.commands() {
		if c.Args == nil || c.HasSubCommands() {
			continue
		}

		noArgsErr := c.Args(c, nil)
		switch {
		case strings.Contains(c.Use, "<"):
			suite.Error(noArgsErr, "%q: %q marks a required argument", path, c.Use)
		case strings.Contains(c.Use, "["):
			suite.NoError(noArgsErr, "%q: %q marks an optional argument", path, c.Use)
		default:
			suite.NoError(noArgsErr, "%q takes no argument", path)
			suite.Error(c.Args(c, []string{"extra"}), "%q takes no argument", path)
		}
	}
}

func (suite *rootCmdTestSuite) TestParentCommandsUsage() {
	for _, parent := range []string{"make", "migrate"} {
		out, err := suite.run(parent, "--help")

		suite.Require().NoError(err, parent)
		suite.Contains(out, "shipwave "+parent+" [command]", parent)
		suite.NotContains(out, "<subcommand>", parent)
	}
}

func (suite *rootCmdTestSuite) TestLongAndExample() {
	withLong := []string{"version", "new", "make consumer", "make entity", "make grpc-service", "make http-client", "migrate down", "migrate force"}
	withoutExample := []string{"", "version", "make", "migrate"}

	for path, c := range suite.commands() {
		if slices.Contains(withLong, path) {
			suite.NotEmpty(c.Long, "%q must explain its details in Long", path)
		} else {
			suite.Empty(c.Long, "%q: Short is enough, or add it to withLong", path)
		}

		if slices.Contains(withoutExample, path) {
			suite.Empty(c.Example, path)
		} else {
			suite.NotEmpty(c.Example, "%q must have an Example", path)
		}
	}
}

// TestHelpTextFormatting checks the Long and Example texts as the help prints them.
func (suite *rootCmdTestSuite) TestHelpTextFormatting() {
	for path, c := range suite.commands() {
		for field, text := range map[string]string{"Long": c.Long, "Example": c.Example} {
			if text == "" {
				continue
			}
			suite.Equal(strings.TrimSpace(text), strings.TrimLeft(strings.TrimSpace(text), " "), "%q %s", path, field)
			suite.False(strings.HasSuffix(text, "\n"), "%q %s must not end with a new line", path, field)

			for line := range strings.SplitSeq(text, "\n") {
				suite.NotContains(line, "\t", "%q %s: use spaces, not tabs: %q", path, field, line)
				suite.LessOrEqual(len(line), 80, "%q %s: line too long: %q", path, field, line)
				suite.Equal(strings.TrimRight(line, " "), line, "%q %s: trailing spaces: %q", path, field, line)
			}
		}

		for line := range strings.SplitSeq(c.Example, "\n") {
			if line == "" {
				continue
			}
			suite.True(strings.HasPrefix(line, "  "), "%q Example lines must be indented with two spaces: %q", path, line)

			cmdLine := strings.TrimSpace(line)
			if strings.HasPrefix(cmdLine, "#") {
				continue
			}
			suite.True(strings.HasPrefix(cmdLine+" ", c.CommandPath()+" "), "%q Example must run %q: %q", path, c.CommandPath(), line)
		}
	}
}

func (suite *rootCmdTestSuite) TestLongStartsWithTheSummary() {
	// the help prints Long instead of Short: it must start with a summary line
	for path, c := range suite.commands() {
		if c.Long == "" {
			continue
		}
		first, _, _ := strings.Cut(c.Long, "\n\n")
		suite.True(strings.HasSuffix(first, ".") || strings.HasSuffix(first, ":"), "%q: the first paragraph of Long must be a sentence: %q", path, first)
	}
}
