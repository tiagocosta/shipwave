package logx

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// RequestMode says which requests the request logs record (httpmw.Logger,
// grpcx.LoggerUnary and grpcx.LoggerStream): AllRequests, FailedRequests or
// NoRequests.
type RequestMode string

const (
	// AllRequests logs every request, the default (also the empty mode).
	AllRequests RequestMode = "all"
	// FailedRequests logs the requests that failed on the server's side (an
	// HTTP status of 500 or more, a gRPC code such as Internal or
	// Unavailable) and the slow ones (see Requests.Slow). A busy API logs
	// thousands of requests a second; their metrics count them instead.
	FailedRequests RequestMode = "failed"
	// NoRequests logs none.
	NoRequests RequestMode = "none"
)

var ErrInvalidRequestMode = errors.New("invalid request log mode: it must be all, failed or none")

// ParseRequestMode reads a mode, whatever its case: all, failed or none.
func ParseRequestMode(s string) (RequestMode, error) {
	switch mode := RequestMode(strings.ToLower(strings.TrimSpace(s))); mode {
	case AllRequests, FailedRequests, NoRequests:
		return mode, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidRequestMode, s)
}

// Requests says which requests the request logs record. The zero value logs
// them all.
type Requests struct {
	Mode RequestMode
	// Slow, with FailedRequests, also logs the requests that took Slow or
	// more; zero logs only the failed ones.
	Slow time.Duration
}

// Logs reports whether a request that took took, and failed on the server's
// side or not, is logged.
func (r Requests) Logs(failed bool, took time.Duration) bool {
	switch r.Mode {
	case NoRequests:
		return false
	case FailedRequests:
		return failed || (r.Slow > 0 && took >= r.Slow)
	}
	return true
}
