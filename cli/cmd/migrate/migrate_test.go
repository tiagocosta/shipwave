package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/app"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
	"github.com/tiagocosta/shipwave/cli/migrations"
)

var _ Runner = (*app.ShipwaveCli)(nil)

// fakeRunner records the calls made by the migrate commands.
type fakeRunner struct {
	calls       []string
	initErr     error
	execErr     error
	forceResult migrations.ForceResult
	forceVer    migrations.ForceVersionResult
}

func (f *fakeRunner) record(call string) error {
	f.calls = append(f.calls, call)
	return f.execErr
}

func (f *fakeRunner) InitMigrator() error {
	f.calls = append(f.calls, "init")
	return f.initErr
}

func (f *fakeRunner) ExecuteUpMigrations() error      { return f.record("up") }
func (f *fakeRunner) ExecuteDownMigrations() error    { return f.record("down") }
func (f *fakeRunner) ExecuteDownAllMigrations() error { return f.record("down all") }
func (f *fakeRunner) ResetMigrations() error          { return f.record("reset") }

func (f *fakeRunner) ExecuteRollbackMigrations(steps int) error {
	return f.record(fmt.Sprintf("rollback %d", steps))
}

func (f *fakeRunner) ExecuteForceMigrations() (migrations.ForceResult, error) {
	return f.forceResult, f.record("force")
}

func (f *fakeRunner) ExecuteForceVersionMigrations(version uint) (migrations.ForceVersionResult, error) {
	return f.forceVer, f.record(fmt.Sprintf("force %d", version))
}

type migrateCmdTestSuite struct {
	suite.Suite
	runner *fakeRunner
	output *bytes.Buffer
}

func TestMigrateCmdTestSuite(t *testing.T) {
	suite.Run(t, new(migrateCmdTestSuite))
}

func (suite *migrateCmdTestSuite) SetupTest() {
	suite.runner = &fakeRunner{}
	suite.output = testutil.CaptureOutput(suite.T())
}

// run executes "shipwave migrate <args>" and returns its error.
func (suite *migrateCmdTestSuite) run(args ...string) error {
	cmd := NewMigrateCmd(suite.runner)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	return cmd.Execute()
}

func (suite *migrateCmdTestSuite) TestSubcommands() {
	cases := []struct {
		args      []string
		wantCalls []string
		wantMsg   string
	}{
		{[]string{"up"}, []string{"init", "up"}, "up migrations executed"},
		{[]string{"down"}, []string{"init", "down"}, "1 down migration executed"},
		{[]string{"down", "3"}, []string{"init", "rollback 3"}, "3 down migration(s) executed"},
		{[]string{"down", "all"}, []string{"init", "down all"}, "all down migrations executed"},
		{[]string{"down", "ALL"}, []string{"init", "down all"}, "all down migrations executed"},
		{[]string{"reset"}, []string{"init", "reset"}, "migrations reset"},
	}

	for _, tc := range cases {
		suite.SetupTest()

		suite.Require().NoError(suite.run(tc.args...), tc.args)
		suite.Equal(tc.wantCalls, suite.runner.calls, tc.args)
		suite.Contains(suite.output.String(), tc.wantMsg, tc.args)
	}
}

func (suite *migrateCmdTestSuite) TestDownWithInvalidArgument() {
	for _, arg := range []string{"abc", "0", "1.5"} {
		suite.SetupTest()

		err := suite.run("down", arg)

		suite.Require().Error(err, arg)
		suite.Contains(err.Error(), "must be a positive integer or 'all'", arg)
		suite.Equal([]string{"init"}, suite.runner.calls, "no migration must run for %q", arg)
	}
}

func (suite *migrateCmdTestSuite) TestArgumentsAreValidated() {
	for _, args := range [][]string{
		{"down", "1", "2"},
		{"up", "extra"},
		{"reset", "extra"},
		{"force", "extra"},
		{"down", "-1"},
	} {
		suite.SetupTest()

		suite.Error(suite.run(args...), args)
		suite.NotContains(suite.runner.calls, "up", args)
	}
}

func (suite *migrateCmdTestSuite) TestWithoutSubcommand() {
	err := suite.run()

	suite.Require().Error(err)
	suite.Contains(err.Error(), "subcommand required")
	suite.Empty(suite.runner.calls, "the migrator is only needed by the subcommands")
}

func (suite *migrateCmdTestSuite) TestUnknownSubcommand() {
	suite.Error(suite.run("sideways"))
	suite.Empty(suite.runner.calls)
}

func (suite *migrateCmdTestSuite) TestInitMigratorErrorStopsTheSubcommand() {
	suite.runner.initErr = app.ErrConfigNotLoaded

	suite.ErrorIs(suite.run("up"), app.ErrConfigNotLoaded)
	suite.Equal([]string{"init"}, suite.runner.calls)
}

func (suite *migrateCmdTestSuite) TestExecutionErrorsAreReturned() {
	boom := errors.New("boom")

	for _, args := range [][]string{{"up"}, {"down"}, {"down", "2"}, {"down", "all"}, {"reset"}, {"force"}} {
		suite.SetupTest()
		suite.runner.execErr = boom

		suite.ErrorIs(suite.run(args...), boom, args)
		suite.NotContains(suite.output.String(), "executed", args)
	}
}

func (suite *migrateCmdTestSuite) TestForceOnCleanDatabase() {
	suite.Require().NoError(suite.run("force"))

	suite.Equal([]string{"init", "force"}, suite.runner.calls)
	suite.Contains(suite.output.String(), "database is not dirty: nothing to fix")
}

func (suite *migrateCmdTestSuite) TestForceBackToPreviousVersion() {
	suite.runner.forceResult = migrations.ForceResult{Forced: true, DirtyVersion: 4, Version: 3}

	suite.Require().NoError(suite.run("force"))

	out := suite.output.String()
	suite.Contains(out, "failed migration 4 cleared: database forced back to version 3")
	suite.Contains(out, "fix it and run 'shipwave migrate up'")
}

func (suite *migrateCmdTestSuite) TestForceWhenTheFirstMigrationFailed() {
	suite.runner.forceResult = migrations.ForceResult{Forced: true, DirtyVersion: 1, Version: migrations.NilVersion}

	suite.Require().NoError(suite.run("force"))

	suite.Contains(suite.output.String(), "failed migration 1 cleared: no migration is applied now")
}

func (suite *migrateCmdTestSuite) Test_GivenAVersion_WhenForce_ThenForceTheDatabaseToIt() {
	cases := []struct {
		from    migrations.ForceVersionResult
		wantMsg string
	}{
		{migrations.ForceVersionResult{From: migrations.NilVersion, Version: 5}, "database forced to version 5 (it had no version)"},
		{migrations.ForceVersionResult{From: 5, FromDirty: true, Version: 5}, "database forced to version 5 (it was dirty at version 5)"},
		{migrations.ForceVersionResult{From: 3, Version: 5}, "database forced to version 5 (it was at version 3)"},
	}

	for _, tc := range cases {
		suite.SetupTest()
		suite.runner.forceVer = tc.from

		suite.Require().NoError(suite.run("force", "5"))

		suite.Equal([]string{"init", "force 5"}, suite.runner.calls)
		out := suite.output.String()
		suite.Contains(out, tc.wantMsg)
		suite.Contains(out, "no migration ran: the migrations up to 5 count as applied")
	}
}

func (suite *migrateCmdTestSuite) Test_GivenAnInvalidVersion_WhenForce_ThenFailWithoutForcing() {
	for _, arg := range []string{"abc", "0", "1.5", "99999999999999999999"} {
		suite.SetupTest()

		err := suite.run("force", arg)

		suite.ErrorContains(err, `invalid version "`+arg+`"`, arg)
		suite.Equal([]string{"init"}, suite.runner.calls, "%s: only the migrator was initialized", arg)
	}
}

func (suite *migrateCmdTestSuite) Test_GivenTwoVersions_WhenForce_ThenFail() {
	suite.Error(suite.run("force", "4", "5"))

	suite.Empty(suite.runner.calls)
}

func (suite *migrateCmdTestSuite) Test_GivenTheForceFails_WhenForceAVersion_ThenReturnTheError() {
	suite.runner.execErr = errors.New("no migration has this version")

	err := suite.run("force", "7")

	suite.ErrorIs(err, suite.runner.execErr)
	suite.NotContains(suite.output.String(), "database forced")
}
