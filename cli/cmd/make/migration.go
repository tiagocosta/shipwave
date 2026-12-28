package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewMigrationCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "migration <name>",
		Short:   "Create the up and down files of a new migration",
		Example: "  shipwave make migration create_users_table",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.CreateMigration(args[0]); err != nil {
				return err
			}

			color.Green("%s migration created", args[0])

			return nil
		},
	}
}
