// Package httpclient calls the HTTP API of another service: one Client per
// service, at its base URL, with a timeout, TLS, the token of the service
// and the request id of the caller, and with its errors by category.
//
//	client, err := httpclient.New(httpclient.Settings{
//		BaseURL: "https://billing.example.com/v1",
//		Timeout: 10 * time.Second,
//		Token:   token,
//	})
//	...
//	var invoice Invoice
//	err = client.Do(ctx, http.MethodGet, "/invoices/"+url.PathEscape(id), nil, &invoice)
//	switch {
//	case httpclient.StatusCode(err) == http.StatusNotFound:
//		// no such invoice
//	case errors.Is(err, httpclient.ErrUnavailable):
//		// the network, a 5xx, a 429 or the timeout: the service may answer later
//	}
package httpclient

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tiagocosta/shipwave/pkg/breaker"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

const (
	// DefaultMaxResponseSize is the largest response body Do reads, in
	// bytes, when Settings.MaxResponseSize is 0.
	DefaultMaxResponseSize = 4 << 20
	// MaxIdleConnsPerHost is how many idle connections the Client keeps to
	// the service, ready for the next requests: the 2 of net/http make
	// most requests under load open a new connection.
	MaxIdleConnsPerHost = 32
	// MaxErrorBodySize is how much of the body of an answer that is not 2xx
	// a StatusError keeps.
	MaxErrorBodySize = 4 << 10
)

// ErrUnavailable is the error of a request the service did not answer, or
// answered that it cannot serve now: a network failure, a 5xx, a 429 or the
// timeout (ErrTimeout). The same request may work later.
var ErrUnavailable = errors.New("service unavailable")

// ErrTimeout is the error of a request that took longer than the timeout of
// the Client or the deadline of its context. It is also an ErrUnavailable.
var ErrTimeout error = timeoutError{}

// ErrResponseTooLarge is the error of Do when the response body is larger
// than the MaxResponseSize of the Client.
var ErrResponseTooLarge = errors.New("response too large")

type timeoutError struct{}

func (timeoutError) Error() string { return "timeout" }

func (timeoutError) Is(target error) bool { return target == ErrUnavailable }

// StatusError is the error of a request the service answered with a status
// that is not 2xx. A 5xx and a 429 are also an ErrUnavailable; a 4xx is the
// service refusing the request, which would fail again as it is.
type StatusError struct {
	// Method and URL are the request's; the URL without its query, which
	// may carry a secret.
	Method, URL string
	// StatusCode and Header are the answer's.
	StatusCode int
	Header     http.Header
	// Body is the start of the answer's body, up to MaxErrorBodySize bytes:
	// usually the service's message.
	Body []byte
}

func (e *StatusError) Error() string {
	msg := fmt.Sprintf("%s %s: %d %s", e.Method, e.URL, e.StatusCode, http.StatusText(e.StatusCode))
	body := strings.ToValidUTF8(string(bytes.TrimSpace(e.Body)), "")
	if len(body) > 200 {
		body = strings.ToValidUTF8(body[:200], "") + "..."
	}
	if body != "" {
		msg += fmt.Sprintf(": %q", body) // quoted: the service's text, in the app's logs
	}
	return msg
}

// Is makes a 5xx and a 429 an ErrUnavailable.
func (e *StatusError) Is(target error) bool {
	return target == ErrUnavailable && (e.StatusCode >= 500 || e.StatusCode == http.StatusTooManyRequests)
}

// StatusCode returns the status of the StatusError in err, and 0 when err
// has none, such as a network failure.
func StatusCode(err error) int {
	if se, ok := errors.AsType[*StatusError](err); ok {
		return se.StatusCode
	}
	return 0
}

// Settings are how a Client calls a service. Only BaseURL is required.
type Settings struct {
	// BaseURL is the URL the paths of the requests are added to, such as
	// https://billing.example.com/v1: http or https, with no query or user.
	BaseURL string
	// Timeout is how long a request may take, from sending it to reading
	// its body; 0 sets none, leaving it to the context.
	Timeout time.Duration
	// Token is sent in each request to the service, as the Authorization
	// header "Bearer <Token>"; with AuthHeader, in that header, as it is
	// (e.g. X-API-Key). Empty sends none. It is not sent to other hosts,
	// such as those of a redirect.
	Token      string
	AuthHeader string
	// TLSCAFile is the CA that signs the certificate of the service (empty:
	// the system's CAs); TLSCertFile and TLSKeyFile are the client
	// certificate, for services that require mutual TLS. They need https.
	TLSCAFile   string
	TLSCertFile string
	TLSKeyFile  string
	// MaxResponseSize is the largest response body Do reads, in bytes; 0
	// is DefaultMaxResponseSize.
	MaxResponseSize int64
	// RetryMax is how many times a request is sent again (0: never, up to
	// MaxRetries) when the service did not answer, or answered 429, 502, 503
	// or 504: only a request safe to repeat, whose method is idempotent (GET,
	// HEAD, OPTIONS, PUT, DELETE) or that has an Idempotency-Key, and while
	// the Timeout lasts. The waits double from 100ms, or are the Retry-After
	// of the answer, up to MaxRetryAfter.
	RetryMax int
	// BreakerFailures is how many failures in a row (a network failure, a
	// timeout or a 5xx) open the circuit: the requests fail at once with
	// ErrCircuitOpen for BreakerCooldown (0: DefaultBreakerCooldown), then
	// one tries the service again. 0 turns the breaker off. Each attempt
	// of a retried request counts.
	BreakerFailures int
	BreakerCooldown time.Duration
}

// Option changes a Client made by New.
type Option func(*options)

type options struct {
	wrappers      []func(http.RoundTripper) http.RoundTripper
	breakerChange func(open bool)
	breakerClock  func() time.Time
	retryDelay    func(attempt int) time.Duration // for the tests
}

// OnBreakerChange calls fn when the circuit of the service opens (true) and
// when it closes (false), such as to log it.
func OnBreakerChange(fn func(open bool)) Option {
	return func(o *options) { o.breakerChange = fn }
}

// WithTransport wraps the transport of the Client, to change or watch each
// request, such as to sign it. The first one given is the outermost. They
// run after the request id and the token are set.
func WithTransport(wrap func(next http.RoundTripper) http.RoundTripper) Option {
	return func(o *options) { o.wrappers = append(o.wrappers, wrap) }
}

// Client calls one service. It is safe for concurrent use, and is meant to
// be made once and reused: it keeps the connections open.
type Client struct {
	base        string // BaseURL, without a trailing /
	http        *http.Client
	maxResponse int64
	// transport is the innermost transport, whose idle connections
	// CloseIdleConnections closes: http.Client reaches it only through
	// wrappers that pass the call on.
	transport *http.Transport
}

// New makes the Client of the service of s. It does not connect yet; the
// certificates are read now, so a mistake in them fails here.
func New(s Settings, opts ...Option) (*Client, error) {
	base, err := parseBaseURL(s.BaseURL)
	if err != nil {
		return nil, err
	}
	if s.Timeout < 0 {
		return nil, fmt.Errorf("timeout %s: must not be negative", s.Timeout)
	}
	if s.MaxResponseSize < 0 {
		return nil, fmt.Errorf("max response size %d: must not be negative", s.MaxResponseSize)
	}
	maxResponse := s.MaxResponseSize
	if maxResponse == 0 {
		maxResponse = DefaultMaxResponseSize
	}

	auth, err := authHeader(s)
	if err != nil {
		return nil, err
	}
	if s.RetryMax < 0 || s.RetryMax > MaxRetries {
		return nil, fmt.Errorf("retry max %d: must be 0 to %d", s.RetryMax, MaxRetries)
	}
	if s.BreakerFailures < 0 {
		return nil, fmt.Errorf("breaker failures %d: must not be negative", s.BreakerFailures)
	}
	if s.BreakerCooldown < 0 {
		return nil, fmt.Errorf("breaker cooldown %s: must not be negative", s.BreakerCooldown)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = MaxIdleConnsPerHost
	if transport.TLSClientConfig, err = tlsConfig(base.Scheme, s); err != nil {
		return nil, err
	}

	var o options
	for _, opt := range opts {
		opt(&o)
	}
	// sender -> retrier -> breaker -> the app's wrappers -> transport: each
	// attempt of a request is counted by the breaker, and seen by the
	// wrappers
	var rt http.RoundTripper = transport
	for _, wrap := range slices.Backward(o.wrappers) {
		rt = wrap(rt)
	}
	if s.BreakerFailures > 0 {
		cooldown := cmp.Or(s.BreakerCooldown, DefaultBreakerCooldown)
		var bopts []breaker.Option
		if o.breakerChange != nil {
			bopts = append(bopts, breaker.OnStateChange(o.breakerChange))
		}
		if o.breakerClock != nil {
			bopts = append(bopts, breaker.WithClock(o.breakerClock))
		}
		rt = &breakerTransport{next: rt, cb: breaker.New(s.BreakerFailures, cooldown, bopts...)}
	}
	if s.RetryMax > 0 {
		r := newRetrier(rt, s.RetryMax)
		if o.retryDelay != nil {
			r.delay = o.retryDelay
		}
		rt = r
	}
	rt = &sender{next: rt, scheme: base.Scheme, host: base.Host, auth: auth}

	return &Client{
		base:        strings.TrimSuffix(base.String(), "/"),
		http:        &http.Client{Transport: rt, Timeout: s.Timeout},
		maxResponse: maxResponse,
		transport:   transport,
	}, nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("base URL: required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("base URL %q: use http:// or https://", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("base URL %q: no host", raw)
	}
	if u.User != nil {
		return nil, errors.New("base URL: has a user: send the credentials as the token, not in the URL")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("base URL %q: must have no query or fragment", raw)
	}
	return u, nil
}

// authHeader returns the header and value of the token of s, or nil
// without one.
func authHeader(s Settings) ([]string, error) {
	if s.Token == "" {
		if s.AuthHeader != "" {
			return nil, fmt.Errorf("auth header %s: set without a token", s.AuthHeader)
		}
		return nil, nil
	}
	if s.AuthHeader == "" {
		return []string{"Authorization", "Bearer " + s.Token}, nil
	}
	if !validHeaderName(s.AuthHeader) {
		return nil, fmt.Errorf("auth header %q: not a valid header name", s.AuthHeader)
	}
	return []string{s.AuthHeader, s.Token}, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", c):
		default:
			return false
		}
	}
	return true
}

// tlsConfig returns the TLS of s, or nil for the defaults of net/http.
func tlsConfig(scheme string, s Settings) (*tls.Config, error) {
	if (s.TLSCertFile == "") != (s.TLSKeyFile == "") {
		return nil, errors.New("TLS cert and key files: set both, or neither")
	}
	if s.TLSCAFile == "" && s.TLSCertFile == "" {
		return nil, nil
	}
	if scheme != "https" {
		return nil, errors.New("TLS files set for an http:// base URL: use https://, or remove them")
	}

	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.TLSCAFile != "" {
		pem, err := os.ReadFile(s.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA: %w", err)
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("read CA: no certificate found in %s", s.TLSCAFile)
		}
	}
	if s.TLSCertFile != "" {
		cert, err := tls.LoadX509KeyPair(s.TLSCertFile, s.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("load certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

// sender sets, on each request, the request id of its context and, when it
// goes to the service, the token: a redirect to another host does not get
// it.
type sender struct {
	next         http.RoundTripper
	scheme, host string
	auth         []string
}

func (s *sender) RoundTrip(req *http.Request) (*http.Response, error) {
	id, hasID := requestid.From(req.Context())
	setID := hasID && req.Header.Get(requestid.Header) == ""
	setAuth := s.auth != nil && req.Header.Get(s.auth[0]) == "" &&
		req.URL.Scheme == s.scheme && strings.EqualFold(req.URL.Host, s.host)
	if !setID && !setAuth {
		return s.next.RoundTrip(req)
	}

	// a RoundTripper must not change the request it gets
	req = req.Clone(req.Context())
	if setID {
		req.Header.Set(requestid.Header, id)
	}
	if setAuth {
		req.Header.Set(s.auth[0], s.auth[1])
	}
	return s.next.RoundTrip(req)
}

// HTTPClient returns the *http.Client of the Client, for the requests Do
// does not cover, such as a body that is not JSON. Its requests get the
// timeout, the TLS, the token and the request id, but not the errors by
// category: use Send for those.
func (c *Client) HTTPClient() *http.Client { return c.http }

// URL returns the URL of path in the service: the base URL followed by
// path, which may have a query, such as "/invoices?status=open". Escape
// the values in it (url.PathEscape, url.Values). A path with a scheme or a
// host is refused, so the token never goes elsewhere.
func (c *Client) URL(path string) (string, error) {
	ref, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", path, err)
	}
	if ref.Scheme != "" || ref.Host != "" || ref.User != nil {
		return "", fmt.Errorf("path %q: must be relative to the base URL", path)
	}
	rest := strings.TrimPrefix(path, "/")
	if rest == "" || strings.HasPrefix(rest, "?") {
		return c.base + rest, nil
	}
	return c.base + "/" + rest, nil
}

// NewRequest returns a request to path (see URL) in the service.
func (c *Client) NewRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	u, err := c.URL(path)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return http.NewRequestWithContext(ctx, method, u, body)
}

// Send sends req, made by NewRequest, and returns the answer when it is
// 2xx; close its body. Any other answer is a *StatusError, with the body
// read and closed; a request the service did not answer is an
// ErrUnavailable, or an ErrTimeout.
func (c *Client) Send(req *http.Request) (*http.Response, error) {
	label := req.Method + " " + redact(req.URL)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, callError(req.Context(), label, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}

	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxErrorBodySize))
	return nil, &StatusError{
		Method:     req.Method,
		URL:        redact(req.URL),
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Body:       body,
	}
}

// Do sends a request to path (see URL) in the service, with in as its JSON
// body (nil: no body), and decodes the JSON of the answer into out (nil, or
// a 204: the body is ignored). Its errors are those of Send, and of the
// encoding and decoding.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s %s: encode the request: %w", method, path, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := c.NewRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if out != nil {
		req.Header.Set("Accept", "application/json")
	}

	resp, err := c.Send(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	label := method + " " + redact(req.URL)

	if out == nil || resp.StatusCode == http.StatusNoContent {
		// read, up to the limit, so the connection is reused
		if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, c.maxResponse)); err != nil {
			return callError(ctx, label+": read the response", err)
		}
		return nil
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, c.maxResponse+1))
	if err != nil {
		return callError(ctx, label+": read the response", err)
	}
	if int64(len(data)) > c.maxResponse {
		return fmt.Errorf("%s: %w: over %d bytes", label, ErrResponseTooLarge, c.maxResponse)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: decode the response: %w", label, err)
	}
	return nil
}

// CloseIdleConnections closes the connections kept open to the service:
// call it when the app stops.
func (c *Client) CloseIdleConnections() { c.transport.CloseIdleConnections() }

// callError returns the error of a request the service did not answer: an
// ErrTimeout, an ErrUnavailable, or, when ctx was canceled by the caller,
// that.
func callError(ctx context.Context, label string, err error) error {
	var ne net.Error
	timeout := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())

	// the *url.Error has the URL with its query: label has it without
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err
	}

	switch {
	case timeout:
		return fmt.Errorf("%s: %w: %w", label, ErrTimeout, err)
	case errors.Is(err, context.Canceled) && ctx.Err() != nil:
		return fmt.Errorf("%s: %w", label, err)
	default:
		return fmt.Errorf("%s: %w: %w", label, ErrUnavailable, err)
	}
}

// redact returns u without its query and user, which may carry secrets.
func redact(u *url.URL) string {
	c := *u
	c.RawQuery, c.ForceQuery, c.Fragment, c.User = "", false, "", nil
	return c.String()
}
