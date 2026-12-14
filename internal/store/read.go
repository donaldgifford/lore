package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store/db"
)

// ErrNotFound is returned when a row does not exist, or exists in a
// repository the caller may not see. The two are not told apart, so a
// read cannot be used to learn that a private thread exists.
var ErrNotFound = errors.New("not found")

// RepoSet is the repositories a person may see (ADR-0004). Every read of
// thread data takes one and filters by it in SQL. The zero value sees
// nothing, and only Reader.RepoSet makes one that sees anything.
type RepoSet struct {
	ids []int64
}

// Len is the number of repositories in the set.
func (s RepoSet) Len() int { return len(s.ids) }

// Contains reports whether the set holds the repository.
func (s RepoSet) Contains(repoID int64) bool {
	_, ok := slices.BinarySearch(s.ids, repoID)
	return ok
}

// allowed is the set as a query argument. It is never nil: a nil array
// compares as NULL, and an empty one as "nothing".
func (s RepoSet) allowed() []int64 {
	if s.ids == nil {
		return []int64{}
	}
	return s.ids
}

// Reader reads the projections for the API. Its pool logs in as
// lore_api.
type Reader struct {
	pool *pgxpool.Pool
}

// NewReader returns a Reader on pool.
func NewReader(pool *pgxpool.Pool) *Reader {
	return &Reader{pool: pool}
}

// RepoSet returns the repositories userID may see: every in-scope
// repository that is public, and every in-scope private one GitHub
// listed for the person with at least read access. The listing counts
// only when it was read after freshAfter and has not been marked stale
// since, so a caller that did not refresh it sees public repositories
// only. A repository that has left scope or the installation is in
// nobody's set.
func (r *Reader) RepoSet(ctx context.Context, userID int64, freshAfter time.Time) (RepoSet, error) {
	ids, err := db.New(r.pool).VisibleRepoIDs(ctx, db.VisibleRepoIDsParams{UserID: userID, FreshAfter: freshAfter})
	if err != nil {
		return RepoSet{}, fmt.Errorf("read visible repositories of user %d: %w", userID, err)
	}
	return RepoSet{ids: ids}, nil
}

// ThreadRecord is a pull request as the projections hold it.
type ThreadRecord struct {
	db.Thread

	Pull db.Pull
}

// Thread returns one pull request, or ErrNotFound when it does not exist
// or is outside set.
func (r *Reader) Thread(ctx context.Context, set RepoSet, repoID int64, number int) (ThreadRecord, error) {
	row, err := db.New(r.pool).GetThread(ctx, db.GetThreadParams{
		RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ThreadRecord{}, ErrNotFound
	}
	if err != nil {
		return ThreadRecord{}, fmt.Errorf("read thread %d/%d: %w", repoID, number, err)
	}
	return ThreadRecord{Thread: row.Thread, Pull: row.Pull}, nil
}

// Threads returns up to limit pull requests in set, most recently
// updated first.
func (r *Reader) Threads(ctx context.Context, set RepoSet, limit int) ([]ThreadRecord, error) {
	rows, err := db.New(r.pool).ListThreads(ctx, db.ListThreadsParams{Allowed: set.allowed(), PageSize: i32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	out := make([]ThreadRecord, 0, len(rows))
	for i := range rows {
		out = append(out, ThreadRecord{Thread: rows[i].Thread, Pull: rows[i].Pull})
	}
	return out, nil
}

// Entries returns what people wrote on a thread, oldest first, or
// nothing when the thread is outside set.
func (r *Reader) Entries(ctx context.Context, set RepoSet, repoID int64, number int) ([]db.Entry, error) {
	rows, err := db.New(r.pool).ListEntries(ctx, db.ListEntriesParams{
		RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if err != nil {
		return nil, fmt.Errorf("list entries of %d/%d: %w", repoID, number, err)
	}
	return rows, nil
}
