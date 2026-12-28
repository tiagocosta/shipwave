package app

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/tiagocosta/shipwave/cli/templates"
)

var (
	// ErrNoMessaging is returned by the messaging generators in a project
	// created without --with-messaging.
	ErrNoMessaging = errors.New("the project does not use messaging: create it with 'shipwave new --with-messaging'")
	// ErrInvalidConsumerName is returned for a consumer name that does not
	// start with a letter.
	ErrInvalidConsumerName = errors.New("invalid consumer name: use letters and digits, starting with a letter, such as SendWelcomeEmail or send_welcome_email")
	// ErrInvalidEvent is returned for an event that is not a routing key or
	// a pattern of one.
	ErrInvalidEvent = errors.New("invalid event: use the name of an event, or a pattern of names, such as users.activated, users.* or orders.#")
	// ErrInvalidSource is returned for a --from that is not the name of an
	// app, the last element of its module path.
	ErrInvalidSource = errors.New("invalid app: use the name of the app that publishes the event, the last element of its module path, such as shop")
)

// consumersFolder holds the consumers, the messaging adapters of the use cases.
const consumersFolder = "internal/framework/messaging/consumers"

var (
	consumerNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	// the words of a routing key, or the * and # wildcards of a topic exchange
	eventPattern = regexp.MustCompile(`^([A-Za-z0-9_-]+|\*|#)(\.([A-Za-z0-9_-]+|\*|#))*$`)
	// the name of an app, which names its exchange and a Go constant
	sourcePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
)

// Consumer is a consumer created by CreateConsumer.
type Consumer struct {
	// Name is the type of the consumer, such as SendWelcomeEmail.
	Name string
	// Handler and HandlerTest are the consumer and its test.
	Handler     string
	HandlerTest string
	// Exchange is the declaration of the exchange of the app that publishes
	// the event, for messaging/topology.go: empty for an event of this app.
	Exchange string
	// ExchangeName is the constant of that exchange, to add to exchanges.
	ExchangeName string
	// Queue is the declaration of its queue, for messaging/topology.go.
	Queue []string
	// Imports are the packages the engine needs to register the consumer,
	// besides those it imports.
	Imports []string
	// Register is the line that registers the consumer in the engine's
	// registerConsumers.
	Register string
}

// CreateConsumer creates a consumer of the event (a routing key, or a pattern
// such as users.*) in internal/framework/messaging/consumers, with a test. The
// event is one of this app, or of the app named from: the queue is then bound
// to from's exchange (<from>.events), and the consumer decodes its own copy of
// the event's contract. A
// compound name gives one type: SendWelcomeEmail, send_welcome_email and
// send-welcome-email create SendWelcomeEmail, whose queue is
// <project>.send-welcome-email; a trailing "Consumer" word is dropped. As
// make grpc-service, it changes nothing existing: the queue is declared in
// the topology, and the consumer registered in the engine, by hand.
func (cli *ShipwaveCli) CreateConsumer(name, event, from string) (Consumer, error) {
	if err := cli.ensureConfig(); err != nil {
		return Consumer{}, err
	}
	if !cli.usesMessaging() {
		return Consumer{}, ErrNoMessaging
	}

	snake := strings.TrimSuffix(strcase.ToSnake(name), "_consumer")
	if snake == "consumer" {
		snake = ""
	}
	if !consumerNamePattern.MatchString(snake) {
		return Consumer{}, fmt.Errorf("%w: %q", ErrInvalidConsumerName, name)
	}
	if !eventPattern.MatchString(event) {
		return Consumer{}, fmt.Errorf("%w: %q", ErrInvalidEvent, event)
	}
	project := path.Base(cli.GetAppName())
	if from == project {
		from = ""
	}
	if from != "" && !sourcePattern.MatchString(from) {
		return Consumer{}, fmt.Errorf("%w: %q", ErrInvalidSource, from)
	}
	camel := strcase.ToCamel(snake)
	queue := project + "." + strings.ReplaceAll(snake, "_", "-")
	exchange := "EventsExchange"

	var exchangeDecl string
	if from != "" {
		exchange = strcase.ToCamel(from) + "Events"
		exchangeDecl = fmt.Sprintf("const %s = %q", exchange, from+".events")
	}

	consumer := Consumer{
		Name:         camel,
		Handler:      path.Join(consumersFolder, snake+".go"),
		HandlerTest:  path.Join(consumersFolder, snake+"_test.go"),
		Exchange:     exchangeDecl,
		ExchangeName: exchange,
		Queue: []string{
			fmt.Sprintf("var %sQueue = amqpx.Queue{", camel),
			fmt.Sprintf("\tName:     %q,", queue),
			fmt.Sprintf("\tBindings: []amqpx.Binding{{Exchange: %s, Key: %q}},", exchange, event),
			"\tRetry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},",
			"}",
		},
		// the engine imports messaging already
		Imports: []string{
			cli.GetAppName() + "/internal/framework/messaging/consumers",
		},
		Register: fmt.Sprintf("app.Consumers.Handle(messaging.%sQueue, consumers.New%s())", camel, camel),
	}

	// a consumer is created whole or not at all
	for _, file := range []string{consumer.Handler, consumer.HandlerTest} {
		if _, err := os.Stat(filepath.Join(cli.RootPath, filepath.FromSlash(file))); err == nil {
			return Consumer{}, fmt.Errorf("%w: %s", templates.ErrFileExists, file)
		}
	}
	if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(consumersFolder)), 0o755); err != nil {
		return Consumer{}, err
	}

	data := templates.TemplateData{
		AppName:    cli.GetAppName(),
		EntityName: camel,
		Event:      event,
		From:       from,
	}
	for template, file := range map[string]string{
		"internal/framework/messaging/consumers/consumer.go.tmpl":      consumer.Handler,
		"internal/framework/messaging/consumers/consumer_test.go.tmpl": consumer.HandlerTest,
	} {
		if err := templates.CreateFileAt(cli.RootPath, template, file, data); err != nil {
			return Consumer{}, err
		}
	}

	return consumer, nil
}
