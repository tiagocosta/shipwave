package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewMiddlewareCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "middleware <name>",
		Short:   "Create a middleware skeleton",
		Example: "  shipwave make middleware auth",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.CreateMiddleware(args[0]); err != nil {
				return err
			}

			color.Green("%s middleware created", args[0])

			return nil
		},
	}
}
