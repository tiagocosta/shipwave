package migrate

import (
	"fmt"
	"strconv"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/migrations"
)

const forceLong = `Recover a dirty database after a failed migration, or set its version.

A migration that fails halfway leaves the database dirty, and no
migration runs again until it is fixed.

Without a version, force moves the database back to the version before the
failed migration, or to no version when it was the first one, keeping the
migrations that succeeded. It does not undo what the failed migration
applied before failing: undo it by hand, fix the migration and run
"shipwave migrate up". A clean database is left untouched.

With a version, force records it as the version of the database, clean,
dirty or not, without running any migration: the migrations up to it count
as applied, and "shipwave migrate up" applies the later ones. Use it when
what those migrations do is already in the database, such as tables created
before the migrations were, or a failed migration finished by hand. The
version must be one of the migrations folder.`

func NewForceCmd(cli Runner) *cobra.Command {
	return &cobra.Command{
		Use:     "force [version]",
		Short:   "Recover a dirty database after a failed migration, or set its version",
		Long:    forceLong,
		Example: "  shipwave migrate force\n  shipwave migrate force 1796830017500021",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return forceVersion(cli, args[0])
			}

			res, err := cli.ExecuteForceMigrations()
			if err != nil {
				return err
			}

			if !res.Forced {
				color.Green("database is not dirty: nothing to fix")
				return nil
			}

			if res.Version == migrations.NilVersion {
				color.Green("failed migration %d cleared: no migration is applied now", res.DirtyVersion)
			} else {
				color.Green("failed migration %d cleared: database forced back to version %d", res.DirtyVersion, res.Version)
			}
			color.Yellow("undo any partial change of migration %d by hand, fix it and run 'shipwave migrate up'", res.DirtyVersion)

			return nil
		},
	}
}

// forceVersion runs "migrate force <version>".
func forceVersion(cli Runner, arg string) error {
	version, err := strconv.ParseUint(arg, 10, 64)
	if err != nil || version == 0 {
		return fmt.Errorf("invalid version %q: it must be the version of a migration, such as 1796830017500021", arg)
	}

	res, err := cli.ExecuteForceVersionMigrations(uint(version))
	if err != nil {
		return err
	}

	switch {
	case res.From == migrations.NilVersion:
		color.Green("database forced to version %d (it had no version)", res.Version)
	case res.FromDirty:
		color.Green("database forced to version %d (it was dirty at version %d)", res.Version, res.From)
	default:
		color.Green("database forced to version %d (it was at version %d)", res.Version, res.From)
	}
	color.Yellow("no migration ran: the migrations up to %d count as applied, and 'shipwave migrate up' applies the later ones", res.Version)

	return nil
}
