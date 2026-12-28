package httpmw

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/tiagocosta/shipwave/pkg/httpx"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

// logger logs one record per request that which takes, "http request", at
// info: method, path, status, duration_ms and ip (the client's). The query
// string is left out, as it may carry tokens.
type logger struct {
	log   *slog.Logger
	which logx.Requests
}

func (m logger) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		began := time.Now()
		sw := &statusWriter{ResponseWriter: w}

		next.ServeHTTP(sw, r)

		took := time.Since(began)
		if !m.which.Logs(sw.statusCode() >= http.StatusInternalServerError, took) {
			return
		}
		m.log.LogAttrs(r.Context(), slog.LevelInfo, "http request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", sw.statusCode()),
			slog.Float64("duration_ms", milliseconds(took)),
			slog.String("ip", httpx.ClientIP(r)),
		)
	})
}

// milliseconds is d in milliseconds, to the microsecond.
func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

// statusWriter records the status of the response. It keeps what the
// ResponseWriter of net/http can do: Flush (streaming, server-sent events)
// and Hijack (WebSocket), directly and through http.ResponseController.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// statusCode is the status sent; a handler that writes nothing sends 200.
func (w *statusWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *statusWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil && w.status == 0 {
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

// Unwrap lets http.ResponseController reach the ResponseWriter of net/http,
// for SetReadDeadline, SetWriteDeadline and EnableFullDuplex.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
