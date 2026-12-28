package app

import (
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

// tracingFile is the tracing of the engine of a project created with
// --with-tracing.
const tracingFile = "internal/framework/engine/tracing.go"

// WithTracing makes the new project trace its requests with OpenTelemetry:
// each request runs in a span named after its route, exported to the OTLP
// collector of OTEL_EXPORTER_OTLP_ENDPOINT, and its logs carry trace_id and
// span_id. It gets the OTEL_* settings in .env and Jaeger in
// docker-compose.yml. Without it, the project has no tracing code or
// dependency.
func WithTracing() NewAppOption {
	return func(o *newAppOptions) { o.tracing = true }
}

// usesTracing tells whether the project uses tracing: as given to NewApp,
// or, for a project created by an earlier command, whether its engine has the
// tracing.
func (cli *ShipwaveCli) usesTracing() bool {
	if cli.tracing != nil {
		return *cli.tracing
	}

	_, err := os.Stat(filepath.Join(cli.RootPath, tracingFile))
	uses := err == nil
	cli.tracing = &uses
	return uses
}

// createTracingFiles creates, when the project uses tracing, the tracing of
// the engine (the provider, the logger with the trace ids and their
// shutdown) and its test, which builds the app as the engine's test does.
// The auth (full) replaces the test.
func (cli *ShipwaveCli) createTracingFiles(full bool) error {
	if !cli.usesTracing() {
		return nil
	}

	data := templates.TemplateData{
		AppName:   cli.GetAppName(),
		Full:      full,
		GRPC:      cli.usesGRPC(),
		Messaging: cli.usesMessaging(),
		Tracing:   true,
	}
	folder := "internal/framework/engine"
	if err := cli.createFilesIn(folder, data, []templates.CreateOption{templates.SkipIfExists()}, "tracing.go"); err != nil {
		return err
	}
	return cli.createFilesIn(folder, data, fullFileOptions(full), "tracing_test.go")
}
