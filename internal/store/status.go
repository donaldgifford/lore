package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store/db"
)

// Health reads how lore is doing rather than what it holds: when
// deliveries arrived, what work waits, how far repair and backfill have
// got, and which search index is live. It reads no thread, so unlike a
// Reader it takes no RepoSet; the api role's status and search use it.
type Health struct {
	pool *pgxpool.Pool
}

// NewHealth returns a Health over pool.
func NewHealth(pool *pgxpool.Pool) *Health {
	return &Health{pool: pool}
}

// InstallationRepair is an installation and how far repair has got for
// it.
type InstallationRepair struct {
	ID              int64
	App             string
	Account         string
	RepairedThrough *time.Time
	LastRepairAt    *time.Time
	LastRepairError string
}

// BackfillRepo is a repository in scope and where its backfill is.
type BackfillRepo struct {
	ID             int64
	InstallationID int64
	Owner          string
	Name           string
	// State is pending, running or done.
	State     string
	StartedAt *time.Time
	DoneAt    *time.Time
}

// Ping reports whether Postgres answers.
func (h *Health) Ping(ctx context.Context) error {
	return h.pool.Ping(ctx)
}

// LatestDelivery is when the newest webhook delivery arrived, and false
// when none has.
func (h *Health) LatestDelivery(ctx context.Context) (time.Time, bool, error) {
	rows, err := db.New(h.pool).LatestDelivery(ctx)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read the latest delivery: %w", err)
	}
	if len(rows) == 0 {
		return time.Time{}, false, nil
	}
	return rows[0], true, nil
}

// OldestWaiting is when the oldest outbox work of these kinds still
// waiting was asked for, and false when nothing waits.
func (h *Health) OldestWaiting(ctx context.Context, kinds ...OutboxKind) (time.Time, bool, error) {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	rows, err := db.New(h.pool).OldestWaiting(ctx, names)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read the oldest waiting work: %w", err)
	}
	if len(rows) == 0 {
		return time.Time{}, false, nil
	}
	return rows[0], true, nil
}

// InstallationRepairs is every installation lore holds that is neither
// suspended nor removed, with its repair watermark.
func (h *Health) InstallationRepairs(ctx context.Context) ([]InstallationRepair, error) {
	rows, err := db.New(h.pool).InstallationRepairs(ctx)
	if err != nil {
		return nil, fmt.Errorf("read installations' repairs: %w", err)
	}
	out := make([]InstallationRepair, len(rows))
	for i := range rows {
		row := &rows[i]
		out[i] = InstallationRepair{
			ID: row.ID, App: row.App, Account: row.AccountLogin, RepairedThrough: row.RepairedThrough,
			LastRepairAt: row.LastRepairAt, LastRepairError: row.LastRepairError,
		}
	}
	return out, nil
}

// BackfillRepos is every repository in scope with its backfill.
func (h *Health) BackfillRepos(ctx context.Context) ([]BackfillRepo, error) {
	rows, err := db.New(h.pool).BackfillRepos(ctx)
	if err != nil {
		return nil, fmt.Errorf("read backfills: %w", err)
	}
	out := make([]BackfillRepo, len(rows))
	for i := range rows {
		row := &rows[i]
		out[i] = BackfillRepo{
			ID: row.ID, InstallationID: row.InstallationID, Owner: row.OwnerLogin, Name: row.Name,
			State: row.BackfillState, StartedAt: row.BackfillStartedAt, DoneAt: row.BackfillDoneAt,
		}
	}
	return out, nil
}
