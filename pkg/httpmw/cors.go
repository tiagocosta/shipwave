package httpmw

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const (
	corsAllowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	corsAllowHeaders = "Authorization, Content-Type, X-Request-ID"
	// corsExposeHeaders are the response headers the pages may read, besides
	// the few every page reads (Content-Type...).
	corsExposeHeaders = "Retry-After, X-Request-ID"
	// corsMaxAge is how long (s) the browser keeps a preflight response.
	corsMaxAge = 600
)

// cors lets the browser pages of origins (already normalized) call the API,
// with credentials: the refresh token cookie is only sent by a page that calls
// fetch with credentials: "include".
//
// A request from another origin gets no CORS header, so the browser does not
// give its response to the page; its preflight is refused with 403. A
// preflight is answered here, before the app's router, so it works for any
// route, whatever the router.
type cors struct {
	origins []string
}

func (m cors) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		h := w.Header()
		h.Add("Vary", "Origin")

		preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
		if preflight {
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
		}

		if !slices.Contains(m.origins, strings.ToLower(strings.TrimSuffix(origin, "/"))) {
			if preflight {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Credentials", "true")

		if preflight {
			h.Set("Access-Control-Allow-Methods", corsAllowMethods)
			h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
			h.Set("Access-Control-Max-Age", strconv.Itoa(corsMaxAge))
			w.WriteHeader(http.StatusNoContent)
			return
		}

		h.Set("Access-Control-Expose-Headers", corsExposeHeaders)
		next.ServeHTTP(w, r)
	})
}
