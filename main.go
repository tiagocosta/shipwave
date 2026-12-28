package main

import (
	"github.com/tiagocosta/shipwave/cli/app"
	"github.com/tiagocosta/shipwave/cli/cmd"
)

func main() {
	cli := app.NewShipwaveCli()
	rootCmd := cmd.NewRootCmd(cli)

	if err := rootCmd.Execute(); err != nil {
		cli.ExitGracefully(err)
	}
}
