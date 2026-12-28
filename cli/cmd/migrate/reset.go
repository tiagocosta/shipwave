package migrate

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func NewResetCmd(cli Runner) *cobra.Command {
	return &cobra.Command{
		Use:     "reset",
		Short:   "Roll back all migrations, then apply them again",
		Example: "  shipwave migrate reset",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.ResetMigrations(); err != nil {
				return err
			}

			color.Green("migrations reset")

			return nil
		},
	}
}
