package httpx

import "net/http"

// The paths of the probes of the apps, the liveness and the readiness: a load
// balancer or Kubernetes calls them every few seconds, so they are not
// traced (tracex.HTTP) nor measured (metricx.HTTP).
const (
	LivenessPath  = "/livez"
	ReadinessPath = "/readyz"
)

// IsProbe tells whether r is a call of a probe.
func IsProbe(r *http.Request) bool {
	return r.URL.Path == LivenessPath || r.URL.Path == ReadinessPath
}
