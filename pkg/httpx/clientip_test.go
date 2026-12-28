package httpx

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

type clientIPTestSuite struct {
	suite.Suite
}

func TestClientIPTestSuite(t *testing.T) {
	suite.Run(t, new(clientIPTestSuite))
}

func (suite *clientIPTestSuite) TestClientIP() {
	cases := map[string]string{
		"203.0.113.7:1234":   "203.0.113.7",
		"[2001:db8::1]:1234": "2001:db8::1",
		"203.0.113.7:0":      "203.0.113.7",
		"203.0.113.7":        "203.0.113.7",
		" 203.0.113.7 ":      "203.0.113.7",
		"":                   "",
	}

	for remoteAddr, want := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = remoteAddr

		suite.Equal(want, ClientIP(req), "RemoteAddr %q", remoteAddr)
	}
}

func (suite *clientIPTestSuite) TestClientIPIgnoresForwardingHeaders() {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.5:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	req.Header.Set("X-Real-IP", "203.0.113.8")

	suite.Equal("10.0.0.5", ClientIP(req), "the headers are resolved by shipwave's middleware, never here")
}
