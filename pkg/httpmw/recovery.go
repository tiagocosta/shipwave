package httpmw

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// recovery turns a panic in a handler into a 500 response, logged at error
// as "http panic" with its method, path, panic and stack, so it does not
// close the client's connection.
//
// http.ErrAbortHandler is not an error: a handler panics with it to abort the
// response on purpose, and net/http closes the connection without logging.
type recovery struct {
	log *slog.Logger
}

func (m recovery) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			m.log.LogAttrs(r.Context(), slog.LevelError, "http panic",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("panic", fmt.Sprint(v)),
				slog.String("stack", string(debug.Stack())),
			)
			// Without a body: the app's error format
			// belongs to the app. If the handler had already written the
			// status, net/http keeps it and logs this one as superfluous.
			w.WriteHeader(http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
