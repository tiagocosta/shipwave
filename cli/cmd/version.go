package cmd

import (
	"fmt"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewVersionCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the Shipwave CLI version",
		Run: func(cmd *cobra.Command, args []string) {
			color.Yellow(fmt.Sprintf("ShipwaveCli application version: %s", cli.Version))
		},
	}
}
