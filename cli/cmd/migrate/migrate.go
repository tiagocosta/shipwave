package migrate

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/migrations"
)

// Runner is the part of the Shipwave CLI the migrate commands use.
// *app.ShipwaveCli implements it.
type Runner interface {
	InitMigrator() error
	ExecuteUpMigrations() error
	ExecuteDownMigrations() error
	ExecuteDownAllMigrations() error
	ExecuteRollbackMigrations(steps int) error
	ExecuteForceMigrations() (migrations.ForceResult, error)
	ExecuteForceVersionMigrations(version uint) (migrations.ForceVersionResult, error)
	ResetMigrations() error
}

func NewMigrateCmd(cli Runner) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Run database migrations (up, down, reset, force)",
		Args:  cobra.NoArgs, // blocks invalid args like: shipwave migrate foo
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// only the subcommands need the migrator: "migrate" alone just shows the help
			if cmd.HasSubCommands() {
				return nil
			}
			return cli.InitMigrator()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = cmd.Help()
			return errors.New("subcommand required (e.g., up)")
		},
	}

	cmd.AddCommand(NewUpCmd(cli))
	cmd.AddCommand(NewDownCmd(cli))
	cmd.AddCommand(NewResetCmd(cli))
	cmd.AddCommand(NewForceCmd(cli))

	return cmd
}
