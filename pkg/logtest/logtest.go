// Package logtest records what is logged with log/slog, for tests: each
// record with its level, message and attributes, so a test checks the
// fields of a log rather than its text.
//
//	logger, logs := logtest.New()
//	svc := NewService(logger)
//	svc.Run()
//	record, ok := logs.Find("payment failed")
//	// record.Level == slog.LevelError, record.Attrs["order_id"] == int64(7)
package logtest

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/tiagocosta/shipwave/pkg/logx"
)

// Record is a logged record. Attrs has the attributes of the record, of the
// logger (With) and of the scope of its context (logx.NewScope), a group's
// ones as "group.key"; each value is the one
// slog resolved: an int is an int64, a duration a time.Duration, an error
// the error.
type Record struct {
	Level   slog.Level
	Message string
	Attrs   map[string]any
}

// Recorder keeps the records of the loggers made by New. It is safe for
// concurrent use.
type Recorder struct {
	mu      sync.Mutex
	records []Record
}

// New returns a logger of every level, debug included, and the Recorder of
// what it logs.
func New() (*slog.Logger, *Recorder) {
	recorder := &Recorder{}
	return slog.New(logx.NewContextHandler(&handler{recorder: recorder})), recorder
}

// Records returns the records logged so far, in order.
func (r *Recorder) Records() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.records)
}

// Find returns the first record with message.
func (r *Recorder) Find(message string) (Record, bool) {
	for _, record := range r.Records() {
		if record.Message == message {
			return record, true
		}
	}
	return Record{}, false
}

// Count returns how many records have message.
func (r *Recorder) Count(message string) int {
	n := 0
	for _, record := range r.Records() {
		if record.Message == message {
			n++
		}
	}
	return n
}

// Messages returns the message of each record, in order.
func (r *Recorder) Messages() []string {
	var messages []string
	for _, record := range r.Records() {
		messages = append(messages, record.Message)
	}
	return messages
}

// Reset forgets the records logged so far.
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = nil
}

type handler struct {
	recorder *Recorder
	attrs    []slog.Attr
	group    string
}

func (h *handler) Enabled(context.Context, slog.Level) bool { return true }

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	record := Record{Level: r.Level, Message: r.Message, Attrs: map[string]any{}}
	for _, attr := range h.attrs {
		add(record.Attrs, "", attr)
	}
	r.Attrs(func(attr slog.Attr) bool {
		add(record.Attrs, h.group, attr)
		return true
	})

	h.recorder.mu.Lock()
	defer h.recorder.mu.Unlock()
	h.recorder.records = append(h.recorder.records, record)
	return nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	scoped := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	scoped = append(scoped, h.attrs...)
	for _, attr := range attrs {
		if h.group != "" {
			attr.Key = h.group + "." + attr.Key
		}
		scoped = append(scoped, attr)
	}
	return &handler{recorder: h.recorder, attrs: scoped, group: h.group}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	group := name
	if h.group != "" {
		group = h.group + "." + name
	}
	return &handler{recorder: h.recorder, attrs: h.attrs, group: group}
}

// add puts attr in attrs under prefix, a group's attributes one by one.
func add(attrs map[string]any, prefix string, attr slog.Attr) {
	value := attr.Value.Resolve()
	key := attr.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	} else if key == "" {
		key = prefix
	}
	if value.Kind() == slog.KindGroup {
		for _, member := range value.Group() {
			add(attrs, key, member)
		}
		return
	}
	if attr.Equal(slog.Attr{}) {
		return // an empty attribute is left out, as slog's handlers do
	}
	attrs[key] = value.Any()
}
