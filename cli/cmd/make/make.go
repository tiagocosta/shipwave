package domake

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

func NewMakeCmd(cli *app.ShipwaveCli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "make",
		Short: "Generate project files (entities, handlers, migrations, consumers, gRPC...)",
		Args:  cobra.NoArgs, // blocks invalid args like: shipwave make foo
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = cmd.Help()
			return errors.New("subcommand required (e.g., migration, handler, middleware)")
		},
	}

	cmd.AddCommand(NewMigrationCmd(cli))
	cmd.AddCommand(NewHandlerCmd(cli))
	cmd.AddCommand(NewMiddlewareCmd(cli))
	cmd.AddCommand(NewEntityCmd(cli))
	cmd.AddCommand(NewConsumerCmd(cli))
	cmd.AddCommand(NewGrpcServiceCmd(cli))
	cmd.AddCommand(NewHttpClientCmd(cli))
	// cmd.AddCommand(NewSessionCmd(cli))

	return cmd
}
