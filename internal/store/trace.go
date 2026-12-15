package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/donaldgifford/lore/internal/observability"
)

// Span attributes of a query, from the OpenTelemetry database
// conventions. The query's arguments are never recorded: they hold
// names, bodies and tokens.
const (
	attrDBSystem = attribute.Key("db.system.name")
	attrDBQuery  = attribute.Key("db.query.text")
	attrDBOp     = attribute.Key("db.operation.name")
)

// queryTracer records a client span for every query, named by its sqlc
// query name ("db ListView") or, for SQL written by hand, its first
// keyword ("db SELECT").
type queryTracer struct{}

func (queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	op := queryName(data.SQL)
	ctx, _ = observability.Tracer().Start(ctx, "db "+op,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attrDBSystem.String("postgresql"), attrDBOp.String(op), attrDBQuery.String(data.SQL)))
	return ctx
}

func (queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	span := trace.SpanFromContext(ctx)
	if data.Err != nil {
		// The error's text can quote a value; its class is enough.
		span.SetStatus(codes.Error, "query failed")
	}
	span.End()
}

// queryName is sqlc's name for a query, from its "-- name: X :kind"
// comment, or the SQL's first word.
func queryName(sql string) string {
	sql = strings.TrimSpace(sql)
	if rest, ok := strings.CutPrefix(sql, "-- name: "); ok {
		if name, _, ok := strings.Cut(rest, " "); ok {
			return name
		}
	}
	word, _, _ := strings.Cut(sql, " ")
	return strings.ToUpper(strings.TrimSpace(word))
}
