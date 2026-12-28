package httpmw

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Headers the reverse proxies use to forward the client IP.
const (
	headerForwardedFor = "X-Forwarded-For"
	headerRealIP       = "X-Real-IP"
)

// parseTrustedProxies parses the IPs and CIDRs of HTTP_SERVER_TRUSTED_PROXIES.
// An IP becomes a prefix with only itself.
func parseTrustedProxies(values []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if strings.Contains(value, "/") {
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxies: %q is not an IP or CIDR", value)
			}
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxies: %q is not an IP or CIDR", value)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

// realIP sets r.RemoteAddr to the client IP, so every router and handler
// reads the same IP (httpx.ClientIP, gin's c.ClientIP...).
//
// The forwarding headers are only used when the request comes from a trusted
// proxy: anyone else could write any IP in them. They are then removed, so no
// code down the chain reads them again, trusted or not.
type realIP struct {
	trusted []netip.Prefix
}

func (m realIP) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, ok := m.clientIP(r)
		if r.Header.Get(headerForwardedFor) != "" || r.Header.Get(headerRealIP) != "" || ok {
			r = r.WithContext(r.Context()) // a shallow copy: the caller's request is left as it was
			r.Header = r.Header.Clone()
			r.Header.Del(headerForwardedFor)
			r.Header.Del(headerRealIP)
		}
		if ok {
			// The port is the proxy's, not the client's: 0 keeps the
			// host:port format that routers expect.
			r.RemoteAddr = net.JoinHostPort(client.String(), "0")
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP returns the IP forwarded by a trusted proxy, and false when the
// peer is not a trusted proxy or forwarded no valid IP.
func (m realIP) clientIP(r *http.Request) (netip.Addr, bool) {
	if len(m.trusted) == 0 {
		return netip.Addr{}, false
	}
	peer, ok := parseRemoteAddr(r.RemoteAddr)
	if !ok || !m.isTrusted(peer) {
		return netip.Addr{}, false
	}
	if ip, ok := m.forwardedFor(r.Header.Values(headerForwardedFor)); ok {
		return ip, true
	}
	if ip, ok := parseIP(r.Header.Get(headerRealIP)); ok {
		return ip, true
	}
	return netip.Addr{}, false
}

// forwardedFor reads X-Forwarded-For from the right, where the nearest proxy
// appended its peer: the client is the first IP that is not a trusted proxy,
// or the leftmost IP when every one is trusted. An invalid IP makes the whole
// header untrusted.
func (m realIP) forwardedFor(values []string) (netip.Addr, bool) {
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	items := strings.Split(strings.Join(values, ","), ",")
	for i, item := range slices.Backward(items) {
		ip, ok := parseIP(item)
		if !ok {
			return netip.Addr{}, false
		}
		if i == 0 || !m.isTrusted(ip) {
			return ip, true
		}
	}
	return netip.Addr{}, false
}

func (m realIP) isTrusted(ip netip.Addr) bool {
	for _, prefix := range m.trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// parseRemoteAddr parses the host:port of the peer.
func parseRemoteAddr(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		return netip.Addr{}, false
	}
	return parseIP(host)
}

// parseIP parses an IP without its zone, with IPv4-mapped IPv6 addresses
// (::ffff:1.2.3.4) turned into IPv4.
func parseIP(value string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}
