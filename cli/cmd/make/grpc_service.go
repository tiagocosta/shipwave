package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

const grpcServiceLong = `Create a gRPC service, in a project created with --with-grpc:

  proto/<name>/v1/<name>.proto        the contract, with an example method
  internal/framework/grpc/servers     the server of the service, with a test

A compound name gives one package: OrderItem, order_item and order-item
create the orderitem.v1.OrderItemService service, whose Go code "make proto"
puts in internal/framework/grpc/orderitemv1. Run it from the project's root
folder. Existing files are never overwritten, and the engine is not changed:
the command prints the lines that register the service.`

const grpcServiceExample = `  shipwave make grpc-service billing

  # compound names: OrderItem, order_item and order-item create
  # orderitem.v1.OrderItemService
  shipwave make grpc-service OrderItem`

func NewGrpcServiceCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "grpc-service <name>",
		Short:   "Create a gRPC service: its .proto and its server",
		Long:    grpcServiceLong,
		Example: grpcServiceExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			service, err := cli.CreateGrpcService(args[0])
			if err != nil {
				return err
			}

			color.Green("%s gRPC service created:", service.Name)
			color.Green("\t%s", service.Proto)
			color.Green("\t%s", service.Server)
			color.Green("\t%s", service.ServerTest)

			color.Yellow("next steps:")
			color.Yellow("\t1. write the methods in %s and run: make proto", service.Proto)
			color.Yellow("\t2. implement them in %s", service.Server)
			color.Yellow("\t3. register the service in registerGrpcServices (internal/framework/engine/engine.go):")
			for _, line := range service.Register {
				color.Yellow("\t\t%s", line)
			}
			color.Yellow("\t   with the imports:")
			for _, imp := range service.Imports {
				color.Yellow("\t\t%q", imp)
			}

			return nil
		},
	}
}
