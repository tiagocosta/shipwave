package httpmw

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/httpx"
)

type realIPTestSuite struct {
	suite.Suite
}

func TestRealIPTestSuite(t *testing.T) {
	suite.Run(t, new(realIPTestSuite))
}

// seen is what the next handler received.
type seen struct {
	ip, remoteAddr, forwardedFor, realIP string
}

// serve sends a request from remoteAddr with the given headers through realIP
// configured with trusted, and returns what the next handler saw.
func (suite *realIPTestSuite) serve(trusted []string, remoteAddr string, headers map[string][]string) seen {
	prefixes, err := parseTrustedProxies(trusted)
	suite.Require().NoError(err)

	var got seen
	h := realIP{trusted: prefixes}.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = seen{
			ip:           httpx.ClientIP(r),
			remoteAddr:   r.RemoteAddr,
			forwardedFor: r.Header.Get(headerForwardedFor),
			realIP:       r.Header.Get(headerRealIP),
		}
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = remoteAddr
	for k, values := range headers {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	return got
}

func xff(values ...string) map[string][]string {
	return map[string][]string{headerForwardedFor: values}
}

func (suite *realIPTestSuite) TestTrustedProxyHeaderIsUsed() {
	got := suite.serve([]string{"127.0.0.1", "::1"}, "127.0.0.1:1234", xff("203.0.113.7"))

	suite.Equal("203.0.113.7", got.ip)
	suite.Equal("203.0.113.7:0", got.remoteAddr, "host:port, as routers such as gin expect")
}

func (suite *realIPTestSuite) TestTrustedProxyIPv6Loopback() {
	got := suite.serve([]string{"127.0.0.1", "::1"}, "[::1]:1234", xff("203.0.113.7"))

	suite.Equal("203.0.113.7", got.ip)
}

func (suite *realIPTestSuite) TestTrustedProxyCIDR() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.20.30.40:1234", xff("203.0.113.7"))

	suite.Equal("203.0.113.7", got.ip)
}

func (suite *realIPTestSuite) TestForwardedIPv6Client() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", xff("2001:db8::7"))

	suite.Equal("2001:db8::7", got.ip)
	suite.Equal("[2001:db8::7]:0", got.remoteAddr)
}

func (suite *realIPTestSuite) TestIPv4MappedAddressesAreIPv4() {
	got := suite.serve([]string{"10.0.0.1"}, "[::ffff:10.0.0.1]:1234", xff("::ffff:203.0.113.7"))

	suite.Equal("203.0.113.7", got.ip, "the mapped peer is trusted and the mapped client is shown as IPv4")
}

// A client can send its own X-Forwarded-For: the proxy appends the peer it
// saw, so only the rightmost untrusted IP can be believed.
func (suite *realIPTestSuite) TestSpoofedEntriesBeforeTheProxyAreIgnored() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", xff("1.1.1.1, 203.0.113.7"))

	suite.Equal("203.0.113.7", got.ip)
}

func (suite *realIPTestSuite) TestChainOfTrustedProxies() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", xff("203.0.113.7, 10.0.0.2, 10.0.0.3"))

	suite.Equal("203.0.113.7", got.ip, "the trusted proxies at the right are skipped")
}

func (suite *realIPTestSuite) TestSeveralForwardedForHeaders() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", xff("1.1.1.1", "203.0.113.7, 10.0.0.2"))

	suite.Equal("203.0.113.7", got.ip, "the header lines are read as one list")
}

func (suite *realIPTestSuite) TestEveryForwardedIPTrustedGivesTheLeftmost() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", xff("10.0.0.9, 10.0.0.2"))

	suite.Equal("10.0.0.9", got.ip)
}

func (suite *realIPTestSuite) TestInvalidForwardedForFallsBackToRealIP() {
	headers := xff("203.0.113.7, not-an-ip")
	headers[headerRealIP] = []string{"203.0.113.8"}

	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", headers)

	suite.Equal("203.0.113.8", got.ip)
}

func (suite *realIPTestSuite) TestInvalidHeadersKeepThePeer() {
	headers := xff("not-an-ip")
	headers[headerRealIP] = []string{"also-not-an-ip"}

	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", headers)

	suite.Equal("10.0.0.1", got.ip)
	suite.Equal("10.0.0.1:1234", got.remoteAddr)
}

func (suite *realIPTestSuite) TestRealIPFromATrustedProxy() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", map[string][]string{headerRealIP: {"203.0.113.8"}})

	suite.Equal("203.0.113.8", got.ip)
}

func (suite *realIPTestSuite) TestTrustedProxyWithoutHeadersKeepsThePeer() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1:1234", nil)

	suite.Equal("10.0.0.1", got.ip)
	suite.Equal("10.0.0.1:1234", got.remoteAddr)
}

func (suite *realIPTestSuite) TestUntrustedPeerHeaderIsIgnored() {
	headers := xff("203.0.113.7")
	headers[headerRealIP] = []string{"203.0.113.8"}

	got := suite.serve([]string{"127.0.0.1"}, "10.0.0.5:1234", headers)

	suite.Equal("10.0.0.5", got.ip)
	suite.Equal("10.0.0.5:1234", got.remoteAddr)
}

func (suite *realIPTestSuite) TestNoTrustedProxiesIgnoresHeaders() {
	for name, proxies := range map[string][]string{"nil": nil, "empty": {}} {
		got := suite.serve(proxies, "127.0.0.1:1234", xff("203.0.113.7"))

		suite.Equal("127.0.0.1", got.ip, name)
	}
}

// The headers are removed even when they were ignored: a router that trusts
// every proxy (gin's default) must not read the client's fake IP from them.
func (suite *realIPTestSuite) TestForwardingHeadersAreRemoved() {
	for name, trusted := range map[string][]string{"trusted peer": {"10.0.0.0/8"}, "untrusted peer": nil} {
		headers := xff("203.0.113.7")
		headers[headerRealIP] = []string{"203.0.113.8"}

		got := suite.serve(trusted, "10.0.0.1:1234", headers)

		suite.Empty(got.forwardedFor, name)
		suite.Empty(got.realIP, name)
	}
}

func (suite *realIPTestSuite) TestTheCallersRequestIsNotChanged() {
	prefixes, err := parseTrustedProxies([]string{"10.0.0.0/8"})
	suite.Require().NoError(err)
	h := realIP{trusted: prefixes}.handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set(headerForwardedFor, "203.0.113.7")
	h.ServeHTTP(httptest.NewRecorder(), req)

	suite.Equal("10.0.0.1:1234", req.RemoteAddr)
	suite.Equal("203.0.113.7", req.Header.Get(headerForwardedFor))
}

func (suite *realIPTestSuite) TestPeerWithoutAPortIsNotTrusted() {
	got := suite.serve([]string{"10.0.0.0/8"}, "10.0.0.1", xff("203.0.113.7"))

	suite.Equal("10.0.0.1", got.ip)
}

func (suite *realIPTestSuite) TestParseTrustedProxies() {
	prefixes, err := parseTrustedProxies([]string{"127.0.0.1", " ::1 ", "10.1.2.3/8", "::ffff:192.0.2.1"})

	suite.Require().NoError(err)
	suite.Equal([]string{"127.0.0.1/32", "::1/128", "10.0.0.0/8", "192.0.2.1/32"}, func() []string {
		var s []string
		for _, p := range prefixes {
			s = append(s, p.String())
		}
		return s
	}())
}

func (suite *realIPTestSuite) TestInvalidTrustedProxies() {
	for _, value := range []string{"not-an-ip", "10.0.0.0/33", "10.0.0.0/x", ""} {
		_, err := parseTrustedProxies([]string{"127.0.0.1", value})

		suite.Require().Error(err, "value %q", value)
		suite.EqualError(err, `invalid trusted proxies: "`+value+`" is not an IP or CIDR`, "value %q", value)
	}
}
