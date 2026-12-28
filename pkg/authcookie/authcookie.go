// Package authcookie carries the refresh token of a single-page app (React,
// Vue...) in an HttpOnly cookie, so the JavaScript of the page never reads it.
//
// The access token stays out of cookies: the SPA keeps it in memory and sends
// it in the Authorization header. Only the refresh token, which lives longer,
// travels in the cookie, and only to the auth routes (Path).
package authcookie

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Transport says how the refresh token travels between the API and its clients.
type Transport string

const (
	// TransportCookie sends the refresh token only in an HttpOnly cookie: the
	// choice for browsers (SPA).
	TransportCookie Transport = "cookie"
	// TransportBody sends the refresh token only in the JSON body: the choice
	// for clients without cookies (mobile apps, other services).
	TransportBody Transport = "body"
	// TransportBoth sends the refresh token in the cookie and in the body, and
	// reads it from either. Use it only to serve browsers and other clients
	// with the same API: the token in the body can be read by JavaScript.
	TransportBoth Transport = "both"
)

// DefaultName is the cookie name used when none is configured.
const DefaultName = "refresh_token"

var (
	// ErrMissingToken is returned when the request carries no refresh token.
	ErrMissingToken = errors.New("refresh token is missing")
	// ErrOriginNotAllowed is returned when a request reading the cookie comes
	// from an origin that is neither the API nor an allowed one (CSRF).
	ErrOriginNotAllowed = errors.New("request origin is not allowed")
)

// ParseTransport parses a REFRESH_TOKEN_TRANSPORT value. An empty value is
// TransportBody, the behavior of apps created before the cookie.
func ParseTransport(value string) (Transport, error) {
	switch t := Transport(strings.ToLower(strings.TrimSpace(value))); t {
	case "":
		return TransportBody, nil
	case TransportCookie, TransportBody, TransportBoth:
		return t, nil
	default:
		return "", fmt.Errorf("invalid refresh token transport %q: use cookie, body or both", value)
	}
}

// ParseSameSite parses a COOKIE_SAMESITE value. An empty value is Strict.
func ParseSameSite(value string) (http.SameSite, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "strict":
		return http.SameSiteStrictMode, nil
	case "lax":
		return http.SameSiteLaxMode, nil
	case "none":
		return http.SameSiteNoneMode, nil
	default:
		return 0, fmt.Errorf("invalid cookie SameSite %q: use strict, lax or none", value)
	}
}

// ParseOrigins validates and normalizes a list of origins (scheme://host[:port])
// allowed to call the API from a browser. "*" is refused: the cookie needs the
// origins to be listed one by one.
func ParseOrigins(values []string) ([]string, error) {
	var origins []string
	for _, value := range values {
		origin, err := normalizeOrigin(value)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	return origins, nil
}

func normalizeOrigin(value string) (string, error) {
	if value == "*" {
		return "", errors.New(`invalid origin "*": list each allowed origin, such as https://app.example.com`)
	}
	u, err := url.Parse(strings.TrimSuffix(value, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid origin %q: use scheme://host[:port], such as https://app.example.com", value)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// RefreshToken writes and reads the refresh token cookie.
type RefreshToken struct {
	Transport Transport
	// Name, Domain and Path of the cookie. Path should be the base path of the
	// auth routes, so the browser sends the cookie only to them.
	Name   string
	Domain string
	Path   string
	// Secure sends the cookie only over HTTPS. Turn it off only in development.
	Secure bool
	// Persist keeps the cookie for MaxAge; without it the cookie is gone when
	// the browser closes.
	Persist  bool
	MaxAge   time.Duration
	SameSite http.SameSite
	// AllowedOrigins are the browser origins, besides the API itself, allowed
	// to send the cookie (see ParseOrigins).
	AllowedOrigins []string
}

// Validate reports a configuration the browsers would refuse.
func (rt RefreshToken) Validate() error {
	if _, err := ParseTransport(string(rt.Transport)); err != nil {
		return err
	}
	if rt.InCookie() && rt.SameSite == http.SameSiteNoneMode && !rt.Secure {
		return errors.New("cookie SameSite none requires a secure cookie: set COOKIE_SECURE=true")
	}
	return nil
}

// InBody reports whether the refresh token goes in the JSON body.
func (rt RefreshToken) InBody() bool {
	return rt.Transport == TransportBody || rt.Transport == TransportBoth || rt.Transport == ""
}

// InCookie reports whether the refresh token goes in the cookie.
func (rt RefreshToken) InCookie() bool {
	return rt.Transport == TransportCookie || rt.Transport == TransportBoth
}

func (rt RefreshToken) name() string {
	if rt.Name == "" {
		return DefaultName
	}
	return rt.Name
}

func (rt RefreshToken) path() string {
	if rt.Path == "" {
		return "/"
	}
	return rt.Path
}

func (rt RefreshToken) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     rt.name(),
		Value:    value,
		Path:     rt.path(),
		Domain:   rt.Domain,
		MaxAge:   maxAge,
		Secure:   rt.Secure,
		HttpOnly: true,
		SameSite: rt.SameSite,
	}
}

// Set writes the refresh token cookie. It does nothing when the transport
// does not use the cookie.
func (rt RefreshToken) Set(w http.ResponseWriter, token string) {
	if !rt.InCookie() {
		return
	}
	maxAge := 0 // session cookie: gone when the browser closes
	if rt.Persist {
		maxAge = max(int(rt.MaxAge/time.Second), 1)
	}
	http.SetCookie(w, rt.cookie(token, maxAge))
}

// Clear deletes the refresh token cookie. It does nothing when the transport
// does not use the cookie.
func (rt RefreshToken) Clear(w http.ResponseWriter) {
	if !rt.InCookie() {
		return
	}
	http.SetCookie(w, rt.cookie("", -1))
}

// FromRequest returns the refresh token of the request: bodyToken, when the
// transport uses the body and the client sent it, or else the cookie. The
// cookie is only read from the API's own origin or an allowed one.
func (rt RefreshToken) FromRequest(r *http.Request, bodyToken string) (string, error) {
	if rt.InBody() && bodyToken != "" {
		return bodyToken, nil
	}
	if !rt.InCookie() {
		return "", ErrMissingToken
	}

	cookie, err := r.Cookie(rt.name())
	if err != nil || cookie.Value == "" {
		return "", ErrMissingToken
	}
	if !rt.originAllowed(r) {
		return "", ErrOriginNotAllowed
	}
	return cookie.Value, nil
}

// originAllowed protects the cookie against CSRF, together with SameSite.
// Browsers send Origin in every cross-origin POST: a request without it comes
// from the same origin or from a client that is not a browser.
func (rt RefreshToken) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return false // includes "null", sent by sandboxed pages and file://
	}
	if u, _ := url.Parse(normalized); strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return slices.Contains(rt.AllowedOrigins, normalized)
}
