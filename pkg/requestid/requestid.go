// Package requestid is the id of a request, which ties together its logs,
// and those of the calls and the messages it makes: the client or a proxy
// sends it in the X-Request-ID header, or the app makes one.
//
//	id, ok := requestid.Parse(r.Header.Get(requestid.Header))
//	if !ok {
//		id = requestid.New()
//	}
//	ctx := requestid.With(r.Context(), id)
//	// later, anywhere down the call: requestid.From(ctx)
package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
)

// Header is the HTTP header of the request id, in the request and in the
// response.
const Header = "X-Request-ID"

// MetadataKey is the key of the request id in the gRPC metadata (see
// grpcx.RequestIDUnary and grpcx.SendRequestIDUnary) and in the headers of
// the AMQP messages.
const MetadataKey = "x-request-id"

// MaxLength is the longest id Parse accepts.
const MaxLength = 128

// New returns a new id: 32 hexadecimal digits, from 128 random bits.
func New() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails: see crypto/rand.Read
	return hex.EncodeToString(b)
}

// Parse returns id when it can be used as a request id: 1 to MaxLength
// letters, digits, '-', '_', '.' or ':', which covers UUIDs and the ids of
// the usual proxies. Anything else, such as a value with spaces or quotes
// sent to fill the logs, is refused.
func Parse(id string) (string, bool) {
	if id == "" || len(id) > MaxLength {
		return "", false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == ':':
		default:
			return "", false
		}
	}
	return id, true
}

type contextKey struct{}

// With returns a context with the request id.
func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// From returns the request id of ctx, set by With.
func From(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(contextKey{}).(string)
	return id, ok && id != ""
}
