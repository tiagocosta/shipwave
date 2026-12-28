// Package httpmw has net/http middlewares that work with any router
// (http.ServeMux, chi, gin...): the client IP behind trusted proxies, the
// request id, a request log, panic recovery and CORS.
//
// Chain them from the outside in: the client IP first, so the log has the
// client's IP; the request id before the log and the recovery, so their
// records carry it; the log outside the recovery, so it logs the 500 of a
// panic:
//
//	realIP, err := httpmw.RealIP(trustedProxies)
//	cors, err := httpmw.CORS(corsOrigins)
//	handler := httpmw.Chain(realIP, httpmw.RequestID(), httpmw.Logger(log, logx.Requests{}), httpmw.Recovery(log), cors)(router)
package httpmw

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/tiagocosta/shipwave/pkg/authcookie"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

// Middleware wraps a handler, such as the app's router.
type Middleware = func(http.Handler) http.Handler

// RealIP returns the middleware that sets r.RemoteAddr to the client IP sent
// by a trusted reverse proxy, in X-Forwarded-For or X-Real-IP, and removes
// those headers, so every handler reads the same IP with httpx.ClientIP.
// trustedProxies are IPs or CIDRs, such as "10.0.0.0/8"; empty trusts no
// proxy, and the headers are only removed.
func RealIP(trustedProxies []string) (Middleware, error) {
	trusted, err := parseTrustedProxies(trustedProxies)
	if err != nil {
		return nil, err
	}
	return realIP{trusted: trusted}.handler, nil
}

// RequestID returns the middleware that gives each request an id: the one
// sent in X-Request-ID, when it is 1 to 128 letters, digits, '-', '_', '.' or
// ':', or a new one otherwise. The response has it in X-Request-ID, the
// handlers read it with requestid.From(r.Context()), and every record logged
// with the request's context carries it as request_id (see logx.NewScope), as
// do the attributes the next handlers add with logx.Add, such as the user.
func RequestID() Middleware {
	return requestID{}.handler
}

// Logger returns the middleware that logs one record per request to log, at
// info: "http request", with method, path, status, duration_ms and ip (the
// client's). which says which requests: all of them, or only those with a
// status of 500 or more and the slow ones (logx.FailedRequests), or none. The
// query string is left out, as it may carry tokens.
func Logger(log *slog.Logger, which logx.Requests) Middleware {
	return logger{log: log, which: which}.handler
}

// Recovery returns the middleware that turns a panic in the next handlers
// into a 500 response with no body, logged to log at error ("http panic",
// with method, path, panic and stack), so it does not close the client's
// connection. A panic with http.ErrAbortHandler, which aborts a response on
// purpose, goes on to net/http.
func Recovery(log *slog.Logger) Middleware {
	return recovery{log: log}.handler
}

// CORS returns the middleware that lets the browser pages of origins, such
// as "https://app.example.com", call the API with credentials, and answers
// their preflights before the next handlers. With no origins, it adds no CORS
// header and passes every request on.
func CORS(origins []string) (Middleware, error) {
	normalized, err := authcookie.ParseOrigins(origins)
	if err != nil {
		return nil, fmt.Errorf("invalid CORS origins: %w", err)
	}
	if len(normalized) == 0 {
		return func(next http.Handler) http.Handler { return next }, nil
	}
	return cors{origins: normalized}.handler, nil
}

// Chain returns the middleware that runs middlewares in order, the first one
// outermost: Chain(a, b)(h) is a(b(h)).
func Chain(middlewares ...Middleware) Middleware {
	return func(h http.Handler) http.Handler {
		for _, mw := range slices.Backward(middlewares) {
			h = mw(h)
		}
		return h
	}
}
