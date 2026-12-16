package store

import (
	"context"
	"fmt"

	"github.com/donaldgifford/lore/internal/store/db"
)

// rebuildPage is how many events a rebuild reads at a time.
const rebuildPage = 500

// RebuildResult is what one Rebuild did.
type RebuildResult struct {
	// Events is how many events were replayed.
	Events int64
}

// Rebuild empties the projections and replays the log into them, in the
// order the events were recorded. The result is what applying them one
// by one produced, because an apply reads nothing but the event and the
// projections.
//
// It runs in one transaction. Appends wait for it, and readers see the
// old projections until it commits. An event whose payload was trimmed
// is skipped: retention trims only what a later event replaced, and a
// purge trims what it then deletes. The users table is not emptied,
// because a person who signed in may appear in no event; replaying over
// it leaves the same rows. Outbox rows are not written again.
func (w *Writer) Rebuild(ctx context.Context) (res RebuildResult, err error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return res, fmt.Errorf("begin rebuild: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx) //nolint:errcheck // the rebuild error is the one to report
		}
	}()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, 0)`, lockStore); err != nil {
		return res, fmt.Errorf("lock store: %w", err)
	}

	q := db.New(tx)
	// Threads first: the tables that hang off them go with them.
	for _, del := range []func(context.Context) error{
		q.DeleteAllThreads, q.DeleteAllRemovedThreads, q.DeleteAllEntries, q.DeleteAllLabels, q.DeleteAllTeams,
		q.DeleteAllRepos, q.DeleteAllOwners, q.DeleteAllInstallations,
	} {
		if err := del(ctx); err != nil {
			return res, fmt.Errorf("empty projections: %w", err)
		}
	}

	var after int64
	for {
		rows, err := q.ListEventsAfter(ctx, db.ListEventsAfterParams{After: after, PageSize: rebuildPage})
		if err != nil {
			return res, fmt.Errorf("read events after %d: %w", after, err)
		}
		for i := range rows {
			if err := replay(ctx, q, &rows[i]); err != nil {
				return res, err
			}
		}
		res.Events += int64(len(rows))
		if len(rows) < rebuildPage {
			break
		}
		after = rows[len(rows)-1].ID
	}

	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit rebuild: %w", err)
	}
	return res, nil
}

// replay applies one recorded event again.
func replay(ctx context.Context, q *db.Queries, row *db.ListEventsAfterRow) error {
	m, err := decodeMutation(Kind(row.Kind), row.Payload)
	if err != nil {
		return fmt.Errorf("event %d (%s): %w", row.ID, row.Key, err)
	}

	e := Event{
		Key:        row.Key,
		Source:     Source(row.Source),
		ObservedAt: row.ObservedAt,
		Mutation:   m,
	}
	if row.InstallationID != nil {
		e.InstallationID = *row.InstallationID
	}
	if row.ActorLogin != nil {
		e.ActorLogin = *row.ActorLogin
	}

	// The digest is of the mutation encoded the way it first was, not of
	// the stored bytes: jsonb does not keep them.
	_, digest, err := encode(m)
	if err != nil {
		return fmt.Errorf("event %d (%s): encode: %w", row.ID, row.Key, err)
	}

	a := applier{q: q, id: row.ID, e: &e, digest: digest}
	if _, err := a.apply(ctx); err != nil {
		return fmt.Errorf("replay event %d (%s): %w", row.ID, row.Key, err)
	}
	return nil
}
