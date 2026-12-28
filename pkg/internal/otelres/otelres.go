// Package otelres has the OpenTelemetry resource of the apps, the same in
// their metrics (metricx) and their traces (tracex).
package otelres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// hostname is os.Hostname, replaced in the tests.
var hostname = os.Hostname

// Service returns the resource of an app: the one of the SDK and of the
// OTEL_RESOURCE_ATTRIBUTES variable with its name and, when given,
// its version. service.instance.id tells its instances apart: without it,
// the replicas of an app write the same series of metrics, each export
// overwriting the others. It is the host name, the pod name in Kubernetes
// and the container id in Docker, unless OTEL_RESOURCE_ATTRIBUTES sets it.
func Service(name, version string) (*resource.Resource, error) {
	// resource.Default would do, but it reads the environment only once
	fromEnv, err := resource.New(context.Background(), resource.WithTelemetrySDK(), resource.WithFromEnv())
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, err
	}
	res, err := resource.Merge(
		resource.NewSchemaless(attribute.String("service.instance.id", instanceID())),
		fromEnv,
	)
	if err != nil {
		return nil, err
	}
	attrs := []attribute.KeyValue{attribute.String("service.name", name)}
	if version != "" {
		attrs = append(attrs, attribute.String("service.version", version))
	}
	return resource.Merge(res, resource.NewSchemaless(attrs...))
}

// instanceID is the host name or, without one, a random id.
func instanceID() string {
	if h, err := hostname(); err == nil && h != "" {
		return h
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
