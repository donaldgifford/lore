package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/donaldgifford/lore/internal/store/db"
)

// indexRefs is what an event changes in the search index if it applies,
// or nothing when the Writer does not index:
// the threads whose documents are built from what it writes, or the
// repository whose documents go. It is the one place that decides, so no
// caller has to remember to queue indexing.
//
// A thread's documents are its own and its entries', which copy the
// thread, so any change to a thread or an entry rewrites the thread. A
// label renamed or deleted changes every thread that carries it. A
// colour, a team, a hint that only adds to the timeline, and a
// repository's own fields change no document: nothing indexed holds
// them.
func indexRefs(ctx context.Context, q *db.Queries, m Mutation, index bool) ([]IndexRef, error) {
	if !index {
		return nil, nil
	}
	switch m := m.(type) {
	case *ThreadSynced, *ThreadHinted, *ThreadRemoved, *EntryUpserted, *EntryDeleted:
		repoID, number := m.thread()
		return []IndexRef{{RepoID: repoID, Number: number}}, nil
	case *LabelUpserted:
		if m.PreviousName == "" || m.PreviousName == m.Label.Name {
			return nil, nil
		}
		return labelled(ctx, q, m.RepoID, m.PreviousName)
	case *LabelDeleted:
		return labelled(ctx, q, m.RepoID, m.Name)
	case *RepoPurged:
		return []IndexRef{{RepoID: m.ID}}, nil
	}
	return nil, nil
}

// labelled is every thread of a repository that carries a label.
func labelled(ctx context.Context, q *db.Queries, repoID int64, name string) ([]IndexRef, error) {
	numbers, err := q.ListThreadsWithLabel(ctx, db.ListThreadsWithLabelParams{RepoID: repoID, Name: name})
	if err != nil {
		return nil, fmt.Errorf("list threads labelled %q: %w", name, err)
	}
	refs := make([]IndexRef, len(numbers))
	for i, n := range numbers {
		refs[i] = IndexRef{RepoID: repoID, Number: int(n)}
	}
	return refs, nil
}

// IndexThread is what a thread's search documents are built from: the
// thread, and every entry it has, including those that leave no document,
// whose documents are deleted.
type IndexThread struct {
	RepoID         int64
	Number         int
	Kind           ThreadKind
	Title          string
	Body           string
	State          string
	Author         string
	AuthorIsBot    bool
	Draft          bool
	ReviewDecision string
	Checks         string
	Labels         []string
	Assignees      []string
	Paths          []string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ClosedAt       *time.Time
	Entries        []IndexEntry
}

// IndexEntry is one entry of an IndexThread.
type IndexEntry struct {
	Kind      string
	ID        int64
	Author    string
	Body      string
	CreatedAt time.Time
	// Gone is an entry with no document: deleted, a pending review, or
	// one with no body (no bodies are stored, or it never had one).
	Gone bool
}

// IndexSnapshot reads the threads refs names, each with all its
// entries, in one snapshot of the store, so that a thread's documents and
// its entries' copies of it agree. A thread the store does not have is
// not in the result: its documents are to be deleted. Refs without a
// number are ignored.
func (w *Writer) IndexSnapshot(ctx context.Context, refs []IndexRef) ([]IndexThread, error) {
	var params db.IndexThreadsParams
	for _, r := range refs {
		if r.Number != 0 {
			params.RepoIds = append(params.RepoIds, r.RepoID)
			params.Numbers = append(params.Numbers, i32(r.Number))
		}
	}
	if len(params.RepoIds) == 0 {
		return nil, nil
	}
	tx, err := w.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin index snapshot: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read only: nothing to keep or lose
	q := db.New(tx)

	rows, err := q.IndexThreads(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("read threads to index: %w", err)
	}
	entries, err := q.IndexEntries(ctx, db.IndexEntriesParams(params))
	if err != nil {
		return nil, fmt.Errorf("read entries to index: %w", err)
	}
	type key struct {
		repo   int64
		number int32
	}
	byThread := make(map[key][]IndexEntry, len(rows))
	for i := range entries {
		e := &entries[i]
		k := key{e.RepoID, e.Number}
		byThread[k] = append(byThread[k], IndexEntry{
			Kind: e.Kind, ID: e.ID, Author: e.AuthorLogin, Body: e.Body, CreatedAt: e.CreatedAt, Gone: e.Gone,
		})
	}
	out := make([]IndexThread, len(rows))
	for i := range rows {
		r := &rows[i]
		out[i] = IndexThread{
			RepoID: r.RepoID, Number: int(r.Number), Kind: ThreadKind(r.Kind), Title: r.Title, Body: r.Body,
			State: r.State, Author: r.AuthorLogin, AuthorIsBot: r.AuthorIsBot, Draft: r.Draft,
			ReviewDecision: r.ReviewDecision, Checks: r.ChecksState,
			Labels: r.Labels, Assignees: r.Assignees, Paths: r.Paths,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ClosedAt: r.ClosedAt,
			Entries: byThread[key{r.RepoID, r.Number}],
		}
	}
	return out, nil
}
