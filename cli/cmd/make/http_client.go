package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

const httpClientLong = `Create the client of an HTTP service the app calls:

  internal/domain/<name>_client.go      the port the usecases depend on
  internal/framework/clients/<package>  the adapter that calls it, with a test
  internal/mocks/<name>_client.go       the mock of the port

The adapter calls the service with pkg/httpclient, configured by the
HTTP_CLIENT_<NAME>_* variables, and turns its errors into the domain's: the
service unavailable is a 503 the app's clients may retry. A compound name
gives one package: PaymentGateway, payment_gateway and payment-gateway create
the payment-gateway service, in the paymentgateway package. Run it from the
project's root folder. Existing files are never overwritten, and the engine
and .env are not changed: the command prints the lines to add.`

const httpClientExample = `  shipwave make http-client billing

  # compound names: PaymentGateway, payment_gateway and payment-gateway create
  # the payment-gateway service, in the paymentgateway package
  shipwave make http-client PaymentGateway`

func NewHttpClientCmd(cli *app.ShipwaveCli) *cobra.Command {
	return &cobra.Command{
		Use:     "http-client <name>",
		Short:   "Create the client of an HTTP service: its port, adapter and mock",
		Long:    httpClientLong,
		Example: httpClientExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := cli.CreateHttpClient(args[0])
			if err != nil {
				return err
			}

			color.Green("%s HTTP client created:", client.Name)
			for _, file := range []string{client.Port, client.Adapter, client.AdapterTest, client.Mock} {
				color.Green("\t%s", file)
			}

			color.Yellow("next steps:")
			color.Yellow("\t1. write the calls of the service in %s, and their port in %s", client.Adapter, client.Port)
			color.Yellow("\t2. add the client to Clients (internal/framework/engine/engine.go):")
			color.Yellow("\t\t%s", client.Field)
			color.Yellow("\t3. create it in initHttpClients:")
			for _, line := range client.Init {
				color.Yellow("\t\t%s", line)
			}
			if len(client.Imports) > 0 {
				color.Yellow("\t   with the imports:")
				for _, imp := range client.Imports {
					color.Yellow("\t\t%q", imp)
				}
			}
			color.Yellow("\t   and configure it in testConfig (internal/framework/engine/engine_test.go), before its return:")
			color.Yellow("\t\t%s", client.TestConfig)
			color.Yellow("\t4. configure the service in .env (on Kubernetes, in deploy/k8s/config.env, the token in secrets.env):")
			color.Yellow("\t\tHTTP_CLIENT_SERVICES=%s", client.Name)
			color.Yellow("\t\t%sBASE_URL=https://...", client.Prefix)
			color.Yellow("\t\t%sTOKEN=", client.Prefix)
			color.Yellow("\t5. give %s to the usecases that call it, and test them with mocks.%sMock", client.Accessor, client.Interface)
			color.Yellow("\t6. run: go mod tidy (the mock may need a dependency the project does not have yet)")

			return nil
		},
	}
}
