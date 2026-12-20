package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/donaldgifford/lore/internal/store/db"
)

// Search index states.
const (
	SearchIndexBuilding = "building"
	SearchIndexLive     = "live"
	SearchIndexRetired  = "retired"
)

// SearchIndex is one pair of search indexes, as search_index records it.
type SearchIndex struct {
	// Suffix names the pair (search.PairNamed).
	Suffix string
	// Version is search.Version of the build that made it.
	Version int
	State   string
	// SinceEvent is the newest event recorded when its build began.
	SinceEvent int64
	StartedAt  time.Time
	BuiltAt    *time.Time
	RetiredAt  *time.Time
}

func searchIndex(r *db.SearchIndex) SearchIndex {
	return SearchIndex{
		Suffix: r.Suffix, Version: int(r.Version), State: r.State, SinceEvent: r.SinceEvent,
		StartedAt: r.StartedAt, BuiltAt: r.BuiltAt, RetiredAt: r.RetiredAt,
	}
}

// liveSearchIndex reads the live pair; ok is false when there is none.
func liveSearchIndex(ctx context.Context, q *db.Queries) (SearchIndex, bool, error) {
	r, err := q.GetLiveSearchIndex(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return SearchIndex{}, false, nil
	}
	if err != nil {
		return SearchIndex{}, false, fmt.Errorf("read the live search index: %w", err)
	}
	return searchIndex(&r), true, nil
}

// LiveSearchIndex is the pair searches answer from; ok is false when
// there is none yet.
func (w *Writer) LiveSearchIndex(ctx context.Context) (SearchIndex, bool, error) {
	return liveSearchIndex(ctx, db.New(w.pool))
}

// LiveSearchIndex is the pair searches answer from; ok is false when
// there is none yet.
func (h *Health) LiveSearchIndex(ctx context.Context) (SearchIndex, bool, error) {
	return liveSearchIndex(ctx, db.New(h.pool))
}

// BeginSearchIndex records a pair being built, noting the newest event
// recorded now. It is safe to repeat: a pair already recorded is
// returned as it is.
func (w *Writer) BeginSearchIndex(ctx context.Context, suffix string, version int) (SearchIndex, error) {
	q := db.New(w.pool)
	if err := q.InsertSearchIndex(ctx, db.InsertSearchIndexParams{Suffix: suffix, Version: i32(version)}); err != nil {
		return SearchIndex{}, fmt.Errorf("record search index %s: %w", suffix, err)
	}
	r, err := q.GetSearchIndex(ctx, suffix)
	if err != nil {
		return SearchIndex{}, fmt.Errorf("read search index %s: %w", suffix, err)
	}
	return searchIndex(&r), nil
}

// GoLive makes a built pair the live one and, in the same transaction,
// queues every thread with an event recorded since its build began, so
// nothing written during the build is missed. The pair it replaces is
// retired. It is safe to repeat: the queueing collapses into rows already
// waiting, and a pair already live stays so. It returns how many rows it
// queued.
func (w *Writer) GoLive(ctx context.Context, suffix string) (queued int64, err error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin going live: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx) //nolint:errcheck // the error going live is the one to report
		}
	}()
	q := db.New(tx)
	ix, err := q.GetSearchIndex(ctx, suffix)
	if err != nil {
		return 0, fmt.Errorf("read search index %s: %w", suffix, err)
	}
	if ix.State == SearchIndexRetired {
		return 0, fmt.Errorf("search index %s was retired", suffix)
	}
	if err := q.RetireLiveSearchIndex(ctx, suffix); err != nil {
		return 0, fmt.Errorf("retire the live search index: %w", err)
	}
	if err := q.MakeSearchIndexLive(ctx, suffix); err != nil {
		return 0, fmt.Errorf("make %s live: %w", suffix, err)
	}
	threads, err := q.QueueIndexSince(ctx, ix.SinceEvent)
	if err != nil {
		return 0, fmt.Errorf("queue the threads changed during the build: %w", err)
	}
	purges, err := q.QueuePurgesSince(ctx, ix.SinceEvent)
	if err != nil {
		return 0, fmt.Errorf("queue the purges during the build: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit going live: %w", err)
	}
	return threads + purges, nil
}

// StaleSearchIndexes are the pairs whose Meilisearch indexes can go:
// those retired before the cutoff, and builds that never went live and
// began before the live pair, which went live before the cutoff.
func (w *Writer) StaleSearchIndexes(ctx context.Context, before time.Time) ([]string, error) {
	q := db.New(w.pool)
	retired, err := q.ListRetiredSearchIndexes(ctx, &before)
	if err != nil {
		return nil, fmt.Errorf("list retired search indexes: %w", err)
	}
	abandoned, err := q.ListAbandonedSearchIndexes(ctx, &before)
	if err != nil {
		return nil, fmt.Errorf("list abandoned search indexes: %w", err)
	}
	return append(retired, abandoned...), nil
}

// DeleteSearchIndex forgets a pair, once its indexes are gone.
func (w *Writer) DeleteSearchIndex(ctx context.Context, suffix string) error {
	if err := db.New(w.pool).DeleteSearchIndex(ctx, suffix); err != nil {
		return fmt.Errorf("delete search index %s: %w", suffix, err)
	}
	return nil
}

// ThreadKeysAfter is a page of threads in (repo, number) order, after
// the given one: what a rebuild walks.
func (w *Writer) ThreadKeysAfter(ctx context.Context, after IndexRef, n int) ([]IndexRef, error) {
	rows, err := db.New(w.pool).ListThreadKeysAfter(ctx, db.ListThreadKeysAfterParams{
		RepoID: after.RepoID, Number: i32(after.Number), PageSize: i32(n),
	})
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	refs := make([]IndexRef, len(rows))
	for i := range rows {
		refs[i] = IndexRef{RepoID: rows[i].RepoID, Number: int(rows[i].Number)}
	}
	return refs, nil
}

// IndexClaim is one claimed index row.
type IndexClaim struct {
	ID  int64
	Ref IndexRef
	// CreatedAt is when the change was recorded, for the index lag.
	CreatedAt time.Time
}

// ClaimIndex claims up to batch waiting index rows, oldest first, and
// holds them for hold: long enough that a claim outlives the work on it,
// so that a retry never claims rows still being written.
func (w *Writer) ClaimIndex(ctx context.Context, batch int, hold time.Duration) ([]IndexClaim, error) {
	rows, err := db.New(w.pool).ClaimIndexOutbox(ctx, db.ClaimIndexOutboxParams{
		HoldSeconds: i32(int(hold / time.Second)), Batch: i32(batch),
	})
	if err != nil {
		return nil, fmt.Errorf("claim index rows: %w", err)
	}
	out := make([]IndexClaim, 0, len(rows))
	for i := range rows {
		var ref IndexRef
		if err := json.Unmarshal(rows[i].Payload, &ref); err != nil {
			return nil, fmt.Errorf("decode index row %d: %w", rows[i].ID, err)
		}
		out = append(out, IndexClaim{ID: rows[i].ID, Ref: ref, CreatedAt: rows[i].CreatedAt})
	}
	return out, nil
}

// CompleteIndex marks index rows done.
func (w *Writer) CompleteIndex(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if err := db.New(w.pool).CompleteOutbox(ctx, ids); err != nil {
		return fmt.Errorf("complete index rows: %w", err)
	}
	return nil
}

// IndexWaiting reports whether any index row waits to be claimed.
func (w *Writer) IndexWaiting(ctx context.Context) (bool, error) {
	ok, err := db.New(w.pool).IndexOutboxWaiting(ctx)
	if err != nil {
		return false, fmt.Errorf("look for index rows: %w", err)
	}
	return ok, nil
}

// OutboxDepthByKind is how many items of each kind are waiting. Every
// kind is there, at zero when none waits, so the gauge reads 0 for an
// empty outbox and not nothing.
func (w *Writer) OutboxDepthByKind(ctx context.Context) (map[string]int64, error) {
	rows, err := db.New(w.pool).OutboxDepthByKind(ctx)
	if err != nil {
		return nil, fmt.Errorf("count outbox: %w", err)
	}
	out := make(map[string]int64, len(OutboxKinds))
	for _, k := range OutboxKinds {
		out[string(k)] = 0
	}
	for _, r := range rows {
		out[r.Kind] = r.Depth
	}
	return out, nil
}

// QueueIndex queues index work for refs, outside any event, as a check
// of the index does for what it finds different. It returns how many of
// them had no work waiting or queued since since: for a check, each of
// those is a bug.
func (w *Writer) QueueIndex(ctx context.Context, refs []IndexRef, since time.Time) (unexpected int, err error) {
	q := db.New(w.pool)
	for _, ref := range refs {
		item := IndexItem(ref)
		known, err := q.IndexRowSince(ctx, db.IndexRowSinceParams{DedupeKey: item.DedupeKey, Since: since})
		if err != nil {
			return unexpected, fmt.Errorf("look for index work on %s: %w", item.DedupeKey, err)
		}
		if !known {
			unexpected++
		}
		if err := insertOutbox(ctx, q, &item, ""); err != nil {
			return unexpected, fmt.Errorf("queue index work on %s: %w", item.DedupeKey, err)
		}
	}
	return unexpected, nil
}
