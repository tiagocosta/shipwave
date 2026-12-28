package app

import (
	"os"
	"path"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

// messagingRelayFile is the outbox relay of a project created with
// --with-messaging.
const messagingRelayFile = "internal/framework/messaging/relay.go"

// MessagingFolders are the folders of a project created with
// --with-messaging: the app's messaging code (topology, outbox relay and
// consumers).
var MessagingFolders = ProjectFolders{
	"internal/framework/messaging",
}

// WithMessaging makes the new project publish and consume events through
// RabbitMQ: the use cases publish them with domain.EventPublisher, which
// stores them in the outbox table in the use case's transaction, and a relay
// publishes them to the broker; the consumers run a handler once per message,
// with the inbox table. It gets the RabbitMQ settings in .env and the broker
// in docker-compose.yml. Without it, the project has no messaging code or
// dependency.
func WithMessaging() NewAppOption {
	return func(o *newAppOptions) { o.messaging = true }
}

// usesMessaging tells whether the project uses messaging: as given to
// NewApp, or, for a project created by an earlier command, whether it has the
// outbox relay.
func (cli *ShipwaveCli) usesMessaging() bool {
	if cli.messaging != nil {
		return *cli.messaging
	}

	_, err := os.Stat(filepath.Join(cli.RootPath, messagingRelayFile))
	uses := err == nil
	cli.messaging = &uses
	return uses
}

// createMessagingFiles creates, when the project uses messaging, the events
// (domain.EventPublisher), the outbox and the inbox (their tables, models and
// repositories), the relay, the consumers and the topology, with the GORM
// database and transactor they need. The migration of the tables is created,
// not applied: run "shipwave migrate up".
func (cli *ShipwaveCli) createMessagingFiles() error {
	if !cli.usesMessaging() {
		return nil
	}

	data := templates.TemplateData{
		AppName:     cli.GetAppName(),
		ProjectName: path.Base(cli.GetAppName()),
		// messages.go has the messages of the account events of the auth
		Full:    cli.usesAuth(),
		Tracing: cli.usesTracing(),
		Metrics: cli.usesMetrics(),
		// database_test.go starts the database of the project for the tests
		// of the cleanups of the outbox and the inbox
		Database: cli.GetDBType(),
	}
	skip := []templates.CreateOption{templates.SkipIfExists()}

	if err := cli.createTransactorFiles(); err != nil {
		return err
	}
	if err := cli.createDatabaseFrameworkFiles(); err != nil {
		return err
	}
	files := []struct {
		folder string
		names  []string
	}{
		{"internal/domain", []string{"event.go"}},
		{"internal/framework/models", []string{"outbox.go", "inbox.go"}},
		{"internal/framework/repository/gorm", []string{"outbox_repository.go", "outbox_repository_test.go",
			"inbox_repository.go", "inbox_repository_test.go", "dryrun_test.go", "database_test.go"}},
		{"internal/framework/messaging", []string{"relay.go", "relay_test.go", "consumers.go", "consumers_test.go",
			"messages.go", "messages_test.go", "topology.go"}},
	}
	if data.Metrics {
		files = append(files, struct {
			folder string
			names  []string
		}{"internal/framework/messaging", []string{"metrics.go", "metrics_test.go"}})
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(f.folder)), 0o755); err != nil {
			return err
		}
		if err := cli.createFilesIn(f.folder, data, skip, f.names...); err != nil {
			return err
		}
	}

	return cli.createMigrationFiles("messaging_tables", "create_messaging_tables", struct{ Tracing bool }{cli.usesTracing()})
}
