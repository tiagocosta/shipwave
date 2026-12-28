package logx

import (
	"context"
	"log/slog"
	"slices"
	"sync"
)

// A scope holds the attributes of the logs of one unit of work, such as a
// request or a message: every record logged with a context of the scope
// carries them, through the handler of NewContextHandler (New uses it).
//
//	ctx = logx.NewScope(ctx, slog.String("request_id", id)) // the request starts
//	logx.Add(ctx, slog.Int64("user_id", user.ID))           // the auth knows who
//	slog.InfoContext(ctx, "order paid")                     // request_id=... user_id=...
//
// Add changes the scope in place, so it reaches the records logged with the
// contexts above the one it got, such as the request log of a middleware
// that wraps the one that called Add.
type scope struct {
	mu    sync.Mutex
	attrs []slog.Attr
}

type scopeKey struct{}

// NewScope returns a context with a new scope, which starts with the
// attributes of the scope of ctx, if any, and then attrs. Add on the new
// context, or on one derived from it, does not change the scope of ctx.
func NewScope(ctx context.Context, attrs ...slog.Attr) context.Context {
	s := &scope{attrs: Attrs(ctx)}
	s.set(attrs)
	return context.WithValue(ctx, scopeKey{}, s)
}

// Add puts attrs in the scope of ctx, replacing the attribute of the same
// key, and reports whether ctx has a scope; without one it does nothing.
func Add(ctx context.Context, attrs ...slog.Attr) bool {
	s, ok := ctx.Value(scopeKey{}).(*scope)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set(attrs)
	return true
}

// Attrs returns the attributes of the scope of ctx, in the order they were
// added; nil without a scope.
func Attrs(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	s, ok := ctx.Value(scopeKey{}).(*scope)
	if !ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.attrs)
}

// set adds attrs, replacing those of the same key. The caller holds the lock,
// or owns s.
func (s *scope) set(attrs []slog.Attr) {
	for _, attr := range attrs {
		i := slices.IndexFunc(s.attrs, func(a slog.Attr) bool { return a.Key == attr.Key })
		if i >= 0 {
			s.attrs[i] = attr
			continue
		}
		s.attrs = append(s.attrs, attr)
	}
}

// NewContextHandler returns the handler that adds to each record the
// attributes of the scope of its context (see NewScope), then hands it to
// next. Inside a group (Logger.WithGroup), they go in the group too.
func NewContextHandler(next slog.Handler) slog.Handler {
	return contextHandler{next: next}
}

type contextHandler struct {
	next slog.Handler
}

func (h contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if attrs := Attrs(ctx); len(attrs) > 0 {
		r = r.Clone()
		r.AddAttrs(attrs...)
	}
	return h.next.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{next: h.next.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{next: h.next.WithGroup(name)}
}
