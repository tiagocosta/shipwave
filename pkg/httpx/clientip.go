// Package httpx has helpers for the HTTP handlers of apps served by shipwave.
package httpx

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP returns the IP of the client that made the request.
//
// When the request comes through the server started by ListenAndServe, shipwave
// has already resolved r.RemoteAddr to the client: behind the reverse proxies
// listed in HTTP_SERVER_TRUSTED_PROXIES it is the address they forwarded, and
// otherwise the address of the peer that opened the connection. The
// X-Forwarded-For and X-Real-IP headers are removed by then, so a client
// cannot fake its IP with them.
func ClientIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr // an address without a port, such as one set by a test
	}
	return host
}
