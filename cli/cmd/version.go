package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewVersionCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the Shipwave CLI version",
		Long: `Print the version of the shipwave CLI: the tag it was installed from,
such as v0.1.1, a pseudo-version for a build from a clone of the repository,
or "devel" for one with no module version, such as "go run".`,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "shipwave %s\n", cli.Version)
		},
	}
}
