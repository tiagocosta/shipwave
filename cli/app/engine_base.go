package app

import (
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

// createEngineFile creates the engine, which builds the app, and its test.
// The auth (full) replaces them.
func (cli *ShipwaveCli) createEngineFile(full bool) error {
	data := templates.TemplateData{
		AppName:   cli.GetAppName(),
		Full:      full,
		GRPC:      cli.usesGRPC(),
		Messaging: cli.usesMessaging(),
		Tracing:   cli.usesTracing(),
		Metrics:   cli.usesMetrics(),
	}

	return cli.createFilesIn("internal/framework/engine", data, fullFileOptions(full),
		"engine.go", "engine_test.go")
}

// createConfigFiles creates the app's configuration, read from .env, and its
// test, with the settings of the gRPC clients when the project uses gRPC. The
// auth (full) replaces them, with its own settings.
func (cli *ShipwaveCli) createConfigFiles(full bool) error {
	data := templates.TemplateData{
		AppName:   cli.GetAppName(),
		Full:      full,
		GRPC:      cli.usesGRPC(),
		Messaging: cli.usesMessaging(),
		Tracing:   cli.usesTracing(),
		Metrics:   cli.usesMetrics(),
	}

	files := []string{"config.go", "config_test.go", "http_clients.go", "http_clients_test.go"}
	if data.GRPC {
		files = append(files, "grpc_clients.go", "grpc_clients_test.go")
	}
	return cli.createFilesIn("internal/framework/config", data, fullFileOptions(full), files...)
}

// createServerFiles creates the app's HTTP server, and its gRPC server when
// the project uses gRPC, with their tests.
func (cli *ShipwaveCli) createServerFiles() error {
	data := templates.TemplateData{
		AppName: cli.GetAppName(),
		Tracing: cli.usesTracing(),
		Metrics: cli.usesMetrics(),
	}

	if err := cli.createFilesIn("internal/framework/server", data, nil, "http.go", "http_test.go"); err != nil {
		return err
	}
	return cli.createGrpcServerFiles(false)
}

// createGrpcServerFiles creates the gRPC server, its test and the mapping of
// the domain errors to status codes when the project uses gRPC. The auth (full) replaces them, with the auth policy of the
// services.
func (cli *ShipwaveCli) createGrpcServerFiles(full bool) error {
	if !cli.usesGRPC() {
		return nil
	}

	data := templates.TemplateData{
		AppName: cli.GetAppName(),
		Full:    full,
		Tracing: cli.usesTracing(),
		Metrics: cli.usesMetrics(),
	}
	if err := cli.createFilesIn("internal/framework/server", data, fullFileOptions(full), "grpc.go", "grpc_test.go"); err != nil {
		return err
	}

	// statusError, the answer of the services to the domain errors
	servers := "internal/framework/grpc/servers"
	if err := os.MkdirAll(filepath.Join(cli.RootPath, filepath.FromSlash(servers)), 0o755); err != nil {
		return err
	}
	skip := []templates.CreateOption{templates.SkipIfExists()}
	return cli.createFilesIn(servers, data, skip, "errors.go", "errors_test.go")
}

// createFilesIn creates each file in folder from its template, file + ".tmpl".
func (cli *ShipwaveCli) createFilesIn(folder string, data templates.TemplateData, opts []templates.CreateOption, files ...string) error {
	for _, file := range files {
		if err := templates.CreateFileFromTemplate(cli.RootPath, folder, file+".tmpl", file, data, opts...); err != nil {
			return err
		}
	}
	return nil
}
