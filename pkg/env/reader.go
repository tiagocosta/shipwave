package env

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

// Reader reads environment variables that must be valid when set, and keeps
// the errors, so all of them are reported at once by Err. The zero value is
// ready to use.
type Reader struct {
	errs []error
}

// Fail records an error about the configuration, such as a check across
// variables. The message should start with the name of the variable.
func (r *Reader) Fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

// Err returns every error recorded, joined, or nil.
func (r *Reader) Err() error {
	return errors.Join(r.errs...)
}

// String returns the value of key, or def when it is empty or unset.
func (r *Reader) String(key, def string) string {
	if value := Get(key); value != "" {
		return value
	}
	return def
}

// Bool returns the boolean in key (1, t, true, 0, f, false, any case), or
// def when it is empty or unset.
func (r *Reader) Bool(key string, def bool) bool {
	value := Get(key)
	if value == "" {
		return def
	}
	b, err := strconv.ParseBool(value)
	if err != nil {
		r.Fail("%s: invalid boolean %q, want true or false", key, value)
		return def
	}
	return b
}

// Duration returns the duration in key, in Go's format (30s, 15m, 168h), or
// def when it is empty or unset.
func (r *Reader) Duration(key string, def time.Duration) time.Duration {
	value := Get(key)
	if value == "" {
		return def
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		r.Fail("%s: invalid duration %q, want a number with a unit (ms, s, m, h), e.g. 30s, 15m or 168h", key, value)
		return def
	}
	return d
}

// List returns the comma-separated items of key, without spaces and empty
// items, or nil when there is none.
func (r *Reader) List(key string) []string {
	var items []string
	for item := range strings.SplitSeq(Get(key), ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// Signed are the signed integer types Int reads.
type Signed interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64
}

// Unsigned are the unsigned integer types Uint reads.
type Unsigned interface {
	~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// Int returns the integer in key, or def when it is empty or unset. The
// value must fit in T: env.Int(r, "SMTP_PORT", 1025) reads an int,
// env.Int(r, "LEVEL", int8(3)) an int8.
func Int[T Signed](r *Reader, key string, def T) T {
	value := Get(key)
	if value == "" {
		return def
	}
	n, err := strconv.ParseInt(value, 10, bitSize[T]())
	if err != nil {
		r.Fail("%s: invalid integer %q%s", key, value, rangeHint(err))
		return def
	}
	return T(n)
}

// Uint returns the non-negative integer in key, or def when it is empty or
// unset. The value must fit in T.
func Uint[T Unsigned](r *Reader, key string, def T) T {
	value := Get(key)
	if value == "" {
		return def
	}
	n, err := strconv.ParseUint(value, 10, bitSize[T]())
	if err != nil {
		r.Fail("%s: invalid non-negative integer %q%s", key, value, rangeHint(err))
		return def
	}
	return T(n)
}

func bitSize[T any]() int {
	var zero T
	return int(unsafe.Sizeof(zero)) * 8
}

func rangeHint(err error) string {
	if errors.Is(err, strconv.ErrRange) {
		return ": out of range"
	}
	return ""
}
