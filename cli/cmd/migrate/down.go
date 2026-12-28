package migrate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const downLong = `Roll back migrations: the last one by default, the given number of
steps, or all of them.`

const downExample = `  # roll back the last migration
  shipwave migrate down

  # roll back the last 3 migrations
  shipwave migrate down 3

  # roll back all migrations
  shipwave migrate down all`

func NewDownCmd(cli Runner) *cobra.Command {
	return &cobra.Command{
		Use:     "down [steps|all]",
		Short:   "Roll back migrations (one step by default)",
		Long:    downLong,
		Example: downExample,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Case 1: No arguments -> rollback 1 step (default)
			if len(args) == 0 {
				if err := cli.ExecuteDownMigrations(); err != nil {
					return err
				}
				color.Green("1 down migration executed")
				return nil
			}

			arg := strings.ToLower(strings.TrimSpace(args[0]))

			// Case 2: "all" argument -> rollback all migrations
			if arg == "all" {
				if err := cli.ExecuteDownAllMigrations(); err != nil {
					return err
				}
				color.Green("all down migrations executed")
				return nil
			}

			// Case 3: Numeric argument -> rollback N steps
			steps, err := strconv.Atoi(arg)
			if err != nil || steps <= 0 {
				return fmt.Errorf("invalid argument %q: must be a positive integer or 'all'", args[0])
			}

			if err := cli.ExecuteRollbackMigrations(steps); err != nil {
				return err
			}

			color.Green("%d down migration(s) executed", steps)
			return nil
		},
	}
}
