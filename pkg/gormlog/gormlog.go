// Package gormlog is GORM's logger on log/slog, with no values of the
// queries:
//
//	db, err := gorm.Open(dialector, &gorm.Config{Logger: gormlog.New(nil, 200*time.Millisecond)})
//
// GORM's own loggers write the SQL with its values, such as an e-mail, and
// log every failed query, even those the app answers on purpose (a duplicate
// e-mail is a 409).
package gormlog

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"gorm.io/gorm/logger"
)

// New returns the logger of GORM that logs to log, or to slog's default
// logger when log is nil (the one the app sets with slog.SetDefault), with
// the context of the query, so the records carry its request_id and
// trace_id.
//
//   - A query slower than slowThreshold is a warn record, "slow query", with
//     the SQL and its placeholders ($1, ?), never the values, its duration
//     (duration_ms) and its rows. 0 turns it off.
//   - A failed query is not logged: the error goes to the caller, which
//     answers it or logs it (the cause of a 500 is logged with the request).
//   - The messages of GORM itself (Warn, Error) are logged at their level;
//     Info ones at debug.
func New(log *slog.Logger, slowThreshold time.Duration) logger.Interface {
	return &gormLogger{log: log, slow: slowThreshold, level: logger.Warn}
}

// markedPlaceholder is a numbered placeholder ($1) as GORM leaves it when it
// has no value to put there: "$1$".
var markedPlaceholder = regexp.MustCompile(`\$(\d+)\$`)

type gormLogger struct {
	log   *slog.Logger
	slow  time.Duration
	level logger.LogLevel
}

// LogMode returns the logger at level, as db.Debug() and db.Logger.LogMode
// ask: logger.Silent logs nothing.
func (l *gormLogger) LogMode(level logger.LogLevel) logger.Interface {
	copied := *l
	copied.level = level
	return &copied
}

func (l *gormLogger) logger() *slog.Logger {
	if l.log != nil {
		return l.log
	}
	return slog.Default()
}

func (l *gormLogger) Info(ctx context.Context, msg string, data ...any) {
	if l.level >= logger.Info {
		l.logger().DebugContext(ctx, fmt.Sprintf(msg, data...))
	}
}

func (l *gormLogger) Warn(ctx context.Context, msg string, data ...any) {
	if l.level >= logger.Warn {
		l.logger().WarnContext(ctx, fmt.Sprintf(msg, data...))
	}
}

func (l *gormLogger) Error(ctx context.Context, msg string, data ...any) {
	if l.level >= logger.Error {
		l.logger().ErrorContext(ctx, fmt.Sprintf(msg, data...))
	}
}

// Trace logs the slow queries.
func (l *gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= logger.Silent || err != nil || l.slow <= 0 {
		return
	}
	elapsed := time.Since(begin)
	if elapsed <= l.slow {
		return
	}
	sql, rows := fc()
	l.logger().WarnContext(ctx, "slow query",
		slog.String("sql", markedPlaceholder.ReplaceAllString(sql, "$$$1")),
		slog.Float64("duration_ms", float64(elapsed.Microseconds())/1000),
		slog.Int64("rows", rows))
}

// ParamsFilter drops the values of the queries, so the SQL GORM gives Trace
// keeps its placeholders.
func (l *gormLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}
