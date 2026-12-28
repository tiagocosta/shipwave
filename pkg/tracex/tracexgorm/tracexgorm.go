// Package tracexgorm makes a span of each GORM query, a child of the span of
// the request that runs it:
//
//	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{})
//	err = db.Use(tracexgorm.Plugin(provider))
//
// It is apart from tracex so the apps without a database do not depend on
// GORM.
package tracexgorm

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/tiagocosta/shipwave/pkg/tracex"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

const (
	instrumentation = "github.com/tiagocosta/shipwave/pkg/tracex/tracexgorm"
	// spanKey keeps the span of a statement between its callbacks.
	spanKey = "tracexgorm:span"
)

// Plugin returns the GORM plugin that makes a span of each query (create,
// query, update, delete, row and raw), named after its operation and table,
// such as "SELECT users". It is a child of the span of the query's context
// (db.WithContext(ctx)), so a query run outside a request, as by a job that
// polls the database, makes no trace of its own (tracex.ChildOnly).
//
// The span has the SQL with its placeholders (db.query.text), never the
// values, which may be personal data. A failed query marks it as an error,
// with the type of the error and its SQLSTATE, but not its message, which may
// quote a value (MySQL's "Duplicate entry 'ana@example.com'"). A query that
// finds no record is not an error.
func Plugin(provider trace.TracerProvider) gorm.Plugin {
	return plugin{tracer: tracex.ChildOnly(provider).Tracer(instrumentation)}
}

type plugin struct {
	tracer trace.Tracer
}

func (plugin) Name() string { return "tracexgorm" }

// registerer is a callback position of GORM, such as Query().Before("gorm:query").
type registerer interface {
	Register(name string, fn func(*gorm.DB)) error
}

func (p plugin) Initialize(db *gorm.DB) error {
	cb := db.Callback()
	hooks := []struct {
		at   registerer
		name string
		fn   func(*gorm.DB)
	}{
		{cb.Create().Before("gorm:create"), "before_create", p.before},
		{cb.Create().After("gorm:create"), "after_create", p.after},
		{cb.Query().Before("gorm:query"), "before_query", p.before},
		{cb.Query().After("gorm:query"), "after_query", p.after},
		{cb.Update().Before("gorm:update"), "before_update", p.before},
		{cb.Update().After("gorm:update"), "after_update", p.after},
		{cb.Delete().Before("gorm:delete"), "before_delete", p.before},
		{cb.Delete().After("gorm:delete"), "after_delete", p.after},
		{cb.Row().Before("gorm:row"), "before_row", p.before},
		{cb.Row().After("gorm:row"), "after_row", p.after},
		{cb.Raw().Before("gorm:raw"), "before_raw", p.before},
		{cb.Raw().After("gorm:raw"), "after_raw", p.after},
	}
	for _, h := range hooks {
		if err := h.at.Register("tracexgorm:"+h.name, h.fn); err != nil {
			return fmt.Errorf("tracexgorm: %s: %w", h.name, err)
		}
	}
	return nil
}

// before starts the span; its name and attributes come in after, once GORM
// has built the SQL.
func (p plugin) before(tx *gorm.DB) {
	ctx := tx.Statement.Context
	if ctx == nil {
		return
	}
	_, span := p.tracer.Start(ctx, "gorm", trace.WithSpanKind(trace.SpanKindClient))
	if span.IsRecording() {
		tx.InstanceSet(spanKey, span)
	}
}

func (p plugin) after(tx *gorm.DB) {
	value, ok := tx.InstanceGet(spanKey)
	if !ok {
		return
	}
	span := value.(trace.Span)
	defer span.End()

	query := tx.Statement.SQL.String()
	operation := strings.ToUpper(strings.SplitN(strings.TrimSpace(query), " ", 2)[0])
	attrs := []attribute.KeyValue{
		attribute.String("db.system.name", system(tx.Dialector.Name())),
		attribute.String("db.query.text", query),
		attribute.String("db.operation.name", operation),
	}
	name := operation
	if table := tx.Statement.Table; table != "" {
		attrs = append(attrs, attribute.String("db.collection.name", table))
		name = strings.TrimSpace(operation + " " + table)
	}
	if name == "" {
		name = "gorm"
	}
	span.SetName(name)
	if tx.Statement.RowsAffected >= 0 {
		attrs = append(attrs, attribute.Int64("db.response.returned_rows", tx.Statement.RowsAffected))
	}

	if err := tx.Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, sql.ErrNoRows) {
		attrs = append(attrs, attribute.String("error.type", fmt.Sprintf("%T", err)))
		if state, ok := errors.AsType[sqlStateError](err); ok {
			attrs = append(attrs, attribute.String("db.response.status_code", state.SQLState()))
		}
		span.SetStatus(codes.Error, "query failed")
	}
	span.SetAttributes(attrs...)
}

// sqlStateError is an error of the database with its SQLSTATE, such as
// pgconn.PgError's.
type sqlStateError interface {
	error
	SQLState() string
}

// system is the db.system.name of a GORM dialector.
func system(dialector string) string {
	if dialector == "postgres" {
		return "postgresql"
	}
	return dialector
}
