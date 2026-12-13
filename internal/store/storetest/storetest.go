// Package storetest starts Postgres in a container for tests, with the
// database roles lore expects. It is imported only from tests under the
// integration build tag.
//
// One server serves a whole test binary: TestMain starts it with Start,
// and each test takes an empty database of its own with Server.Database.
package storetest

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Image is the Postgres image the tests run, the one dev/compose.yaml
// runs.
const Image = "postgres:17-alpine"

// The roles dev/postgres/roles.sql creates. Each one's password is its
// name.
const (
	RoleOwner  = "lore_owner"
	RoleWriter = "lore_writer"
	RoleAPI    = "lore_api"
)

const (
	superuser = "postgres"
	password  = "lore"
	// database is the one the roles script expects to exist.
	database = "lore"

	startTimeout = 2 * time.Minute
)

// Server is a running Postgres container.
type Server struct {
	container *postgres.PostgresContainer
	addr      string
	seq       atomic.Int64
}

// Start runs Postgres on a free host port and creates the three roles
// from dev/postgres/roles.sql, so the tests and the local stack cannot
// disagree about them. The caller stops it with Stop.
func Start(ctx context.Context) (*Server, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return nil, fmt.Errorf("storetest: cannot locate the source tree")
	}
	roles := filepath.Join(filepath.Dir(file), "..", "..", "..", "dev", "postgres", "roles.sql")

	container, err := postgres.Run(ctx, Image,
		postgres.WithUsername(superuser),
		postgres.WithPassword(password),
		postgres.WithDatabase(database),
		postgres.WithInitScripts(roles),
		testcontainers.WithWaitStrategy(
			// The image restarts the server once after initdb, so the
			// second "ready" line is the one that counts.
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(startTimeout),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("storetest: start %s: %w", Image, err)
	}

	host, err := container.Host(ctx)
	if err != nil {
		return nil, fmt.Errorf("storetest: read host: %w", err)
	}
	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		return nil, fmt.Errorf("storetest: read port: %w", err)
	}

	return &Server{container: container, addr: net.JoinHostPort(host, port.Port())}, nil
}

// Stop removes the container.
func (s *Server) Stop(ctx context.Context) error {
	if err := s.container.Terminate(ctx); err != nil {
		return fmt.Errorf("storetest: stop: %w", err)
	}
	return nil
}

// Database is one empty database on the server, owned by lore_owner the
// way a deployment's is.
type Database struct {
	addr string
	name string
}

// Database creates a database for tb and drops it when tb finishes.
func (s *Server) Database(tb testing.TB) *Database {
	tb.Helper()

	ctx := tb.Context()
	name := fmt.Sprintf("t%d", s.seq.Add(1))
	super := dsn(s.addr, superuser, password, database)

	exec(ctx, tb, super, fmt.Sprintf("CREATE DATABASE %s OWNER %s", name, RoleOwner))
	tb.Cleanup(func() {
		// tb's context is done by now, so the drop gets its own.
		exec(context.Background(), tb, super, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", name))
	})

	return &Database{addr: s.addr, name: name}
}

// OwnerDSN connects as lore_owner, the role migrations run as.
func (d *Database) OwnerDSN() string { return dsn(d.addr, RoleOwner, RoleOwner, d.name) }

// WriterDSN connects as lore_writer, the role of ingest and the worker.
func (d *Database) WriterDSN() string { return dsn(d.addr, RoleWriter, RoleWriter, d.name) }

// APIDSN connects as lore_api, the role of the api.
func (d *Database) APIDSN() string { return dsn(d.addr, RoleAPI, RoleAPI, d.name) }

// SuperDSN connects as the superuser, for a test to look at any table.
func (d *Database) SuperDSN() string { return dsn(d.addr, superuser, password, d.name) }

func dsn(addr, user, pass, db string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     addr,
		Path:     "/" + db,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

func exec(ctx context.Context, tb testing.TB, dsn, stmt string) {
	tb.Helper()

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		tb.Fatalf("storetest: connect: %v", err)
	}
	defer func() {
		if cerr := conn.Close(context.WithoutCancel(ctx)); cerr != nil {
			tb.Logf("storetest: close: %v", cerr)
		}
	}()

	if _, err := conn.Exec(ctx, stmt); err != nil {
		tb.Fatalf("storetest: %s: %v", stmt, err)
	}
}
