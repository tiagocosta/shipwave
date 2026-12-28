package newapp

import (
	"fmt"
	"io"
	"strings"

	"github.com/fatih/color"
)

// summary is what "shipwave new" created, for the message that ends it.
type summary struct {
	folder    string
	module    string
	router    string
	auth      bool
	grpc      bool
	messaging bool
	tracing   bool
	metrics   bool
}

// features lists the optional features of the project, in the order of the flags.
func (s summary) features() []string {
	var features []string
	for _, f := range []struct {
		on   bool
		name string
	}{
		{s.auth, "auth"},
		{s.grpc, "gRPC"},
		{s.messaging, "messaging"},
		{s.tracing, "tracing"},
		{s.metrics, "metrics"},
	} {
		if f.on {
			features = append(features, f.name)
		}
	}
	return features
}

// services lists what docker compose starts for the project.
func (s summary) services() string {
	services := []string{"the database", "Redis"}
	if s.messaging {
		services = append(services, "RabbitMQ")
	}
	if s.tracing {
		services = append(services, "Jaeger")
	}
	if s.metrics {
		services = append(services, "Prometheus")
	}
	if len(services) == 2 {
		return services[0] + " and " + services[1]
	}
	return strings.Join(services[:len(services)-1], ", ") + " and " + services[len(services)-1]
}

// steps are the commands to start the project, each with what it does.
func (s summary) steps() [][2]string {
	steps := [][2]string{
		{"cd " + s.folder, ""},
		{"docker compose up -d", "starts " + s.services()},
	}
	// with --with-auth the migrations were applied, the outbox's too; the
	// outbox's alone is only created
	if s.messaging && !s.auth {
		steps = append(steps, [2]string{"shipwave migrate up", "creates the outbox tables"})
	}
	return append(steps,
		[2]string{"go run ./cmd", "starts the app"},
		[2]string{"make test", "runs the tests"},
	)
}

// printSummary ends "shipwave new": what was created and how to start it.
func printSummary(w io.Writer, s summary) {
	_, _ = color.New(color.FgGreen, color.Bold).Fprintf(w, "\nProject '%s' created in ./%s\n", s.folder, s.folder)
	_, _ = fmt.Fprintf(w, "  module    %s\n", s.module)
	_, _ = fmt.Fprintf(w, "  router    %s\n", s.router)
	if features := s.features(); len(features) > 0 {
		_, _ = fmt.Fprintf(w, "  features  %s\n", strings.Join(features, ", "))
	}

	steps := s.steps()
	width := 0
	for _, step := range steps {
		width = max(width, len(step[0]))
	}
	_, _ = fmt.Fprintln(w, "\nNext steps:")
	for _, step := range steps {
		if step[1] == "" {
			_, _ = fmt.Fprintf(w, "  %s\n", step[0])
			continue
		}
		_, _ = fmt.Fprintf(w, "  %-*s  # %s\n", width, step[0], step[1])
	}
}
