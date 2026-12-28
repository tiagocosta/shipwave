package migrate

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func NewUpCmd(cli Runner) *cobra.Command {
	return &cobra.Command{
		Use:     "up",
		Short:   "Apply all pending migrations",
		Example: "  shipwave migrate up",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.ExecuteUpMigrations(); err != nil {
				return err
			}

			color.Green("up migrations executed")

			return nil
		},
	}
}
