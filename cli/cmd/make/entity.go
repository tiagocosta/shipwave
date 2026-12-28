package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

const entityLong = `Create an entity and the files around it:

  internal/domain                     entity and repository interface
  internal/framework/models           model
  internal/framework/repository/gorm  GORM repository
  internal/framework/repository/sql   database/sql repository
  internal/mocks                      repository mock
  internal/usecase                    <entity>.go: the create, get, list,
                                      update and delete usecases, with tests
  internal/framework/http/handlers    <entity>.go: the handler of the CRUD
                                      routes, with tests

A plural name is turned into a singular one: cars creates a car entity.
Run it from the project's root folder. Existing files are never
overwritten. The migration, the engine and the routes are not changed: the
command prints the lines to paste, for the router of the project.`

const entityExample = `  shipwave make entity car

  # compound names: OrderItem, order_item and order_items create order_item
  shipwave make entity OrderItem`

func NewEntityCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "entity <name>",
		Short:   "Create an entity with its model, repositories, mocks, usecases and handlers",
		Long:    entityLong,
		Example: entityExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cli.NewEntity(args[0]); err != nil {
				return err
			}

			steps, err := cli.EntitySteps(args[0])
			if err != nil {
				return err
			}

			color.Yellow("next steps:")
			color.Yellow("\t1. create the table: %s, write it, and run: shipwave migrate up", steps.Migration)
			color.Yellow("\t2. create the handler in initHandlers (internal/framework/engine/engine.go):")
			for _, line := range steps.Wire {
				color.Yellow("\t\t%s", line)
			}
			color.Yellow("\t   with the imports:")
			for _, imp := range steps.Imports {
				color.Yellow("\t\t%s", imp)
			}
			color.Yellow("\t3. add its field to Handlers (internal/framework/http/routes/routes.go):")
			color.Yellow("\t\t%s", steps.Field)
			color.Yellow("\t4. register the routes in RegisterRoutes:")
			for _, line := range steps.Routes {
				color.Yellow("\t\t%s", line)
			}
			if steps.Protected {
				color.Yellow("\t5. pin them in routes_test.go (internal/framework/http/routes), in protectedRoutes:")
				for _, line := range steps.RoutesTest {
					color.Yellow("\t\t%s", line)
				}
				color.Yellow("\t   and in resourcePrefixes, since any signed-in user reaches them (check the")
				color.Yellow("\t   user's roles in the usecases where it matters):")
				color.Yellow("\t\t%s", steps.Prefix)
			}

			return nil
		},
	}
}
