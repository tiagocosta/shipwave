package domake

import (
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/tiagocosta/shipwave/cli/app"
)

const consumerLong = `Create a consumer of an event, in a project created with --with-messaging:

  internal/framework/messaging/consumers   the consumer, with a test

A consumer is the messaging adapter of a use case: it decodes the message and
calls the use case. --event is the event it takes, the routing key its queue
is bound to, or a pattern such as users.* (one word) or orders.# (any words).

--from names the app that publishes the event, when it is not this one: the
queue is bound to that app's exchange (<from>.events), which this app declares
too, so either app can start first. The consumer decodes its own copy of the
event's contract, with only the fields it needs.

A compound name gives one type: SendWelcomeEmail, send_welcome_email and
send-welcome-email create SendWelcomeEmail, with the queue
<project>.send-welcome-email. Run it from the project's root folder. Existing
files are never overwritten, and the topology and the engine are not
changed: the command prints the queue to declare and the line that registers
the consumer.`

const consumerExample = `  shipwave make consumer SendWelcomeEmail --event users.activated

  # every event of the orders
  shipwave make consumer audit_orders --event 'orders.*'

  # an event of the shop app
  shipwave make consumer ChargeOrder --event orders.paid --from shop`

func NewConsumerCmd(cli *app.ShipwaveCli) *cobra.Command {
	var event, from string
	cmd := &cobra.Command{
		Use:     "consumer <name> --event <event> [--from <app>]",
		Short:   "Create a consumer of an event, for a use case",
		Long:    consumerLong,
		Example: consumerExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			consumer, err := cli.CreateConsumer(args[0], event, from)
			if err != nil {
				return err
			}

			color.Green("%s consumer created:", consumer.Name)
			color.Green("\t%s", consumer.Handler)
			color.Green("\t%s", consumer.HandlerTest)

			step := 0
			next := func() int { step++; return step }
			color.Yellow("next steps:")
			if consumer.Exchange != "" {
				color.Yellow("\t%d. declare the exchange of the event in internal/framework/messaging/topology.go, unless it is there, and add %s to exchanges:", next(), consumer.ExchangeName)
				color.Yellow("\t\t%s", consumer.Exchange)
			}
			color.Yellow("\t%d. declare its queue in internal/framework/messaging/topology.go (with the import \"time\"), and add it to queues:", next())
			for _, line := range consumer.Queue {
				color.Yellow("\t\t%s", line)
			}
			color.Yellow("\t%d. decode the event and call its use case in %s", next(), consumer.Handler)
			color.Yellow("\t%d. register the consumer in registerConsumers (internal/framework/engine/engine.go):", next())
			color.Yellow("\t\t%s", consumer.Register)
			color.Yellow("\t   with the import:")
			for _, imp := range consumer.Imports {
				color.Yellow("\t\t%q", imp)
			}

			return nil
		},
	}
	cmd.Flags().StringVar(&event, "event", "", "the event the consumer takes, or a pattern of events, such as users.activated (required)")
	cmd.Flags().StringVar(&from, "from", "", "the app that publishes the event, when it is not this one, such as shop")
	_ = cmd.MarkFlagRequired("event")
	return cmd
}
