package app

import (
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

// metricsFile is the metrics of the engine of a project created with
// --with-metrics.
const metricsFile = "internal/framework/engine/metrics.go"

// WithMetrics makes the new project measure its requests with OpenTelemetry:
// the duration of each HTTP request and gRPC call, by route or method and
// status, and the Go runtime, exported with OTLP over HTTP to
// OTEL_EXPORTER_OTLP_METRICS_ENDPOINT. It gets the OTEL_* settings in .env
// and Prometheus in docker-compose.yml. Without it, the project has no
// metrics code or dependency.
func WithMetrics() NewAppOption {
	return func(o *newAppOptions) { o.metrics = true }
}

// usesMetrics tells whether the project uses the metrics: as given to
// NewApp, or, for a project created by an earlier command, whether its engine
// has the metrics.
func (cli *ShipwaveCli) usesMetrics() bool {
	if cli.metrics != nil {
		return *cli.metrics
	}

	_, err := os.Stat(filepath.Join(cli.RootPath, metricsFile))
	uses := err == nil
	cli.metrics = &uses
	return uses
}

// createMetricsFiles creates, when the project uses the metrics, the
// metrics of the engine (the provider and its shutdown) and its test, which
// builds the app as the engine's test does. The auth (full) replaces the
// test.
func (cli *ShipwaveCli) createMetricsFiles(full bool) error {
	if !cli.usesMetrics() {
		return nil
	}

	data := templates.TemplateData{
		AppName:   cli.GetAppName(),
		Full:      full,
		GRPC:      cli.usesGRPC(),
		Messaging: cli.usesMessaging(),
		Tracing:   cli.usesTracing(),
		Metrics:   true,
	}
	folder := "internal/framework/engine"
	if err := cli.createFilesIn(folder, data, []templates.CreateOption{templates.SkipIfExists()}, "metrics.go"); err != nil {
		return err
	}
	return cli.createFilesIn(folder, data, fullFileOptions(full), "metrics_test.go")
}
