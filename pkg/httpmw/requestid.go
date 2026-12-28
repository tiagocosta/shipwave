package httpmw

import (
	"log/slog"
	"net/http"

	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

// requestID gives each request an id: the one of the X-Request-ID header,
// when requestid.Parse accepts it, or a new one. The id goes back in the
// response header, in the context (requestid.From) and in a new log scope
// (logx.NewScope) as request_id, so every record of the request carries it.
type requestID struct{}

func (requestID) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := requestid.Parse(r.Header.Get(requestid.Header))
		if !ok {
			id = requestid.New()
		}
		r.Header.Set(requestid.Header, id)
		w.Header().Set(requestid.Header, id)

		ctx := requestid.With(r.Context(), id)
		ctx = logx.NewScope(ctx, slog.String("request_id", id))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
