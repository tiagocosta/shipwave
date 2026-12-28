package newapp

import (
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

const newLong = `Create a new Shipwave project in a folder named after the last element
of <name>.

<name> must be a valid Go module path, such as shop or github.com/acme/shop.
It is lowercased and used as the module path in go.mod and as APP_NAME in
.env. The folder must not exist yet, or be empty: an existing project is
never overwritten.

With --with-auth, the authentication structure (users, sessions, tokens and
mail) is generated too and its migrations are applied, so the database set
in .env must be running. If it is not, the files are still generated and the
migrations can be applied later with "shipwave migrate up".

With --with-grpc, the project also serves and calls gRPC: it gets the gRPC
server (started when GRPC_SERVER_PORT is set), the clients of the services
it calls (GRPC_CLIENT_*), the proto folder and a "make proto" target. Without
it, the project has no gRPC code or dependency.

With --with-messaging, the use cases can publish events to RabbitMQ: an
event is stored in the outbox table in the use case's transaction, and a
relay publishes it to the broker (RABBITMQ_URL). The outbox needs the
database; its migration is created, to apply with "shipwave migrate up".
Without it, the project has no messaging code or dependency.

With --with-tracing, each request is traced with OpenTelemetry: it runs in a
span named after its route, the spans go to the OTLP collector of
OTEL_EXPORTER_OTLP_ENDPOINT (empty turns tracing off), and the logs carry
trace_id and span_id. docker-compose.yml gets Jaeger to see the traces.
Without it, the project has no tracing code or dependency.

With --with-metrics, each HTTP request and gRPC call is measured with
OpenTelemetry (duration by route or method and status), with the Go runtime,
and the metrics go with OTLP over HTTP to OTEL_EXPORTER_OTLP_METRICS_ENDPOINT
(empty turns them off). docker-compose.yml gets Prometheus to query them.
Without it, the project has no metrics code or dependency.

With --router, the routes are written for another HTTP router: std, the
default, is http.ServeMux from the standard library; chi is go-chi/chi and
gin is gin-gonic/gin. Only the routes package depends on the router: the
handlers and middlewares are net/http ones for every router.

With --shipwave-path, the project uses the shipwave packages from a local
folder, through a replace directive added to go.mod before "go mod tidy"
runs. Use it to work on shipwave or the templates.`

const newExample = `  # module path shop, in the shop folder
  shipwave new shop

  # module path github.com/acme/shop, in the shop folder
  shipwave new github.com/acme/shop

  # with the authentication structure
  shipwave new github.com/acme/shop --with-auth

  # with gRPC
  shipwave new github.com/acme/shop --with-auth --with-grpc

  # publishing events to RabbitMQ
  shipwave new github.com/acme/shop --with-auth --with-messaging

  # traced with OpenTelemetry
  shipwave new github.com/acme/shop --with-auth --with-tracing

  # measured with OpenTelemetry
  shipwave new github.com/acme/shop --with-auth --with-metrics

  # with the chi router
  shipwave new github.com/acme/shop --with-auth --router chi

  # with the shipwave packages from a local clone
  shipwave new shop --with-auth --shipwave-path ../shipwave`

func NewAppCmd(cli *app.ShipwaveCli) *cobra.Command {
	var withAuth bool
	var withGRPC bool
	var withMessaging bool
	var withTracing bool
	var withMetrics bool
	var shipwavePath string
	var router string

	cmd := &cobra.Command{
		Use:     "new <name>",
		Short:   "Create a new Shipwave project",
		Long:    newLong,
		Example: newExample,
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) == 0 {
				return cobra.AppendActiveHelp(nil, "Type the name of the new project"), cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fullName, lastName, err := app.ParseAppName(args[0])
			if err != nil {
				return err
			}
			routerName, err := app.ParseRouter(router)
			if err != nil {
				return err
			}

			color.Yellow("Creating project '%s'", lastName)

			opts := []app.NewAppOption{app.WithRouter(router)}
			if shipwavePath != "" {
				opts = append(opts, app.WithShipwavePath(shipwavePath))
			}
			if withGRPC {
				opts = append(opts, app.WithGRPC())
			}
			if withMessaging {
				opts = append(opts, app.WithMessaging())
			}
			if withTracing {
				opts = append(opts, app.WithTracing())
			}
			if withMetrics {
				opts = append(opts, app.WithMetrics())
			}

			if err := cli.NewApp(fullName, lastName, opts...); err != nil {
				return err
			}

			if withAuth {
				color.Yellow("creating the auth structure and applying its migrations")
				if err := cli.WithAuth(); err != nil {
					return err
				}
				color.Green("done!")
			}

			printSummary(color.Output, summary{
				folder:    lastName,
				module:    fullName,
				router:    routerName,
				auth:      withAuth,
				grpc:      withGRPC,
				messaging: withMessaging,
				tracing:   withTracing,
				metrics:   withMetrics,
			})

			return nil
		},
	}

	cmd.Flags().BoolVar(&withAuth, "with-auth", false, "Includes the authentication structure in the project")
	cmd.Flags().BoolVar(&withGRPC, "with-grpc", false, "Includes the gRPC server and clients in the project")
	cmd.Flags().BoolVar(&withMessaging, "with-messaging", false, "Includes event publishing to RabbitMQ, through an outbox")
	cmd.Flags().BoolVar(&withTracing, "with-tracing", false, "Includes OpenTelemetry tracing of the requests, exported to an OTLP collector")
	cmd.Flags().BoolVar(&withMetrics, "with-metrics", false, "Includes OpenTelemetry metrics of the requests and the runtime, exported with OTLP")
	cmd.Flags().StringVar(&shipwavePath, "shipwave-path", "", "Uses a local clone of the shipwave module (to work on shipwave)")
	cmd.Flags().StringVar(&router, "router", app.Routers[0], "HTTP router of the project: "+strings.Join(app.Routers, ", "))
	_ = cmd.RegisterFlagCompletionFunc("router", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return app.Routers, cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}
