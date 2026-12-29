// Package httperr names the kinds of failure of an HTTP request the app
// sends, for the error.type of its span (tracex) and its measure (metricx).
package httperr

import (
	"context"
	"errors"
	"io"
	"net"
	"time"
)

// The kinds of failure: a few, never the message, which may quote the URL.
const (
	Timeout  = "timeout"
	Canceled = "canceled"
	Network  = "network"
	Other    = "other"
)

// Kind returns the kind of err, the failure a transport returned for a
// request of ctx. It needs ctx, as the Timeout of an http.Client often
// reaches the transport as a "request canceled" that is no
// context.DeadlineExceeded, even before ctx itself ends.
func Kind(ctx context.Context, err error) string {
	var netErr net.Error
	isNet := errors.As(err, &netErr)
	deadline, hasDeadline := ctx.Deadline()
	switch {
	case ctx.Err() == context.Canceled:
		return Canceled
	case errors.Is(err, context.DeadlineExceeded), isNet && netErr.Timeout(), hasDeadline && !time.Now().Before(deadline):
		return Timeout
	case errors.Is(err, context.Canceled):
		return Canceled
	case isNet, errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return Network
	}
	return Other
}
