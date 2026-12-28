package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewHandlerCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "handler <name>",
		Short:   "Create a handler skeleton",
		Example: "  shipwave make handler login",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.CreateHandlerFile(args[0]); err != nil {
				return err
			}

			color.Green("%s handler created", args[0])

			return nil
		},
	}
}
