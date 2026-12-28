package cmd

import (
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
	domake "github.com/tiagocosta/shipwave/cli/cmd/make"
	"github.com/tiagocosta/shipwave/cli/cmd/migrate"
	"github.com/tiagocosta/shipwave/cli/cmd/newapp"
)

func NewRootCmd(cli *app.ShipwaveCli) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "shipwave",
		Short:         "Create and manage Shipwave web projects",
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	cmd.AddCommand(NewVersionCmd(cli))
	cmd.AddCommand(newapp.NewAppCmd(cli))
	cmd.AddCommand(domake.NewMakeCmd(cli))
	cmd.AddCommand(migrate.NewMigrateCmd(cli))

	return cmd

}
