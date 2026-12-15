package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// APIStatementTimeout bounds every statement on the API's pool, so one
// slow query cannot hold a connection the rest are waiting for.
const APIStatementTimeout = 5 * time.Second

// Open connects a pool on dsn and checks the schema is at least
// SchemaVersion, so a role never runs against a store it does not
// understand. The caller closes the pool.
func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	return open(ctx, dsn, nil)
}

// OpenAPI is Open for the api role: every connection has a statement
// timeout of APIStatementTimeout, on top of lore_api's grants.
func OpenAPI(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	return open(ctx, dsn, map[string]string{
		"statement_timeout": strconv.FormatInt(APIStatementTimeout.Milliseconds(), 10),
	})
}

func open(ctx context.Context, dsn string, params map[string]string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse store DSN: %w", err)
	}
	for k, v := range params {
		cfg.ConnConfig.RuntimeParams[k] = v
	}
	cfg.ConnConfig.Tracer = queryTracer{}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect store: %w", err)
	}
	if err := RequireVersion(ctx, pool, SchemaVersion); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}
