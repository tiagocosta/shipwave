// Package logx builds the log/slog logger of an app from its settings: the
// lowest level logged and the format of the records.
//
//	level, err := logx.ParseLevel(os.Getenv("LOG_LEVEL"))   // debug, info, warn, error
//	format, err := logx.ParseFormat(os.Getenv("LOG_FORMAT")) // text or json
//	logger := logx.New(os.Stdout, level, format)
//
// The records of a request or a message carry its ids, put in the scope of
// its context with NewScope and Add.
package logx

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Format is how the records are written: Text, key=value pairs for people,
// or JSON, one object per line for a log collector.
type Format string

const (
	Text Format = "text"
	JSON Format = "json"
)

var (
	ErrInvalidLevel  = errors.New("invalid log level: it must be debug, info, warn or error")
	ErrInvalidFormat = errors.New("invalid log format: it must be text or json")
)

// ParseLevel reads a level, whatever its case: debug, info, warn or error.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("%w: %q", ErrInvalidLevel, s)
}

// ParseFormat reads a format, whatever its case: text or json.
func ParseFormat(s string) (Format, error) {
	switch format := Format(strings.ToLower(strings.TrimSpace(s))); format {
	case Text, JSON:
		return format, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidFormat, s)
}

// New returns the logger that writes to w the records of level and above, in
// format, with the attributes of the scope of their context (see NewScope).
func New(w io.Writer, level slog.Level, format Format) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == JSON {
		return slog.New(NewContextHandler(slog.NewJSONHandler(w, opts)))
	}
	return slog.New(NewContextHandler(slog.NewTextHandler(w, opts)))
}
