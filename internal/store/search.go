package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/donaldgifford/lore/internal/store/db"
)

// SearchThread is a thread a search found, as an inbox row draws it,
// with its kind and when it was opened. A pull request's fields are
// zero on an issue.
type SearchThread struct {
	InboxRecord

	// Kind is ThreadPull or ThreadIssue.
	Kind      string
	CreatedAt time.Time
}

// EntryRef names an entry: its kind and GitHub's id.
type EntryRef struct {
	Kind string
	ID   int64
}

// SearchEntry is an entry a search found: its own author and times, and
// its thread's title, state and kind.
type SearchEntry struct {
	EntryRef

	RepoID      int64
	Owner       string
	Repo        string
	Number      int
	AuthorLogin string
	AuthorIsBot bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ThreadTitle string
	ThreadState string
	ThreadKind  string
}

// RepoName is a repository's id, owner and name.
type RepoName struct {
	ID    int64
	Owner string
	Name  string
}

// SearchThreads reads the threads refs name that are in set, keyed by
// thread. A ref outside the set, or to a thread that is gone, is not in
// the answer: the index can be behind the store, never ahead of what a
// person may see.
func (r *Reader) SearchThreads(ctx context.Context, set RepoSet, refs []IndexRef) (map[IndexRef]SearchThread, error) {
	if len(refs) == 0 || set.Len() == 0 {
		return map[IndexRef]SearchThread{}, nil
	}
	pairs := make([][2]int64, len(refs))
	for i, ref := range refs {
		pairs[i] = [2]int64{ref.RepoID, int64(ref.Number)}
	}
	raw, err := json.Marshal(pairs)
	if err != nil {
		return nil, fmt.Errorf("encode search keys: %w", err)
	}
	rows, err := db.New(r.pool).SearchThreads(ctx, db.SearchThreadsParams{Allowed: set.allowed(), Keys: raw})
	if err != nil {
		return nil, fmt.Errorf("read searched threads: %w", err)
	}
	out := make(map[IndexRef]SearchThread, len(rows))
	for i := range rows {
		row := &rows[i]
		t := SearchThread{
			InboxRecord: InboxRecord{
				RepoID: row.RepoID, Owner: row.OwnerLogin, Repo: row.RepoName, Number: int(row.Number),
				Title: row.Title, State: row.State, AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot,
				Draft: row.Draft, HeadSHA: row.HeadSha, HeadChangedAt: row.HeadChangedAt,
				Additions: int(row.Additions), Deletions: int(row.Deletions), ChangedFiles: int(row.ChangedFiles),
				Mergeable: row.Mergeable, ReviewDecision: row.ReviewDecision, ChecksState: row.ChecksState,
				UpdatedAt: row.UpdatedAt,
			},
			Kind:      row.Kind,
			CreatedAt: row.CreatedAt,
		}
		if err := json.Unmarshal(row.Labels, &t.Labels); err != nil {
			return nil, fmt.Errorf("decode labels of %d/%d: %w", row.RepoID, row.Number, err)
		}
		out[IndexRef{RepoID: row.RepoID, Number: int(row.Number)}] = t
	}
	return out, nil
}

// SearchEntries reads the entries refs name that are in set and not
// deleted, keyed by entry.
func (r *Reader) SearchEntries(ctx context.Context, set RepoSet, refs []EntryRef) (map[EntryRef]SearchEntry, error) {
	if len(refs) == 0 || set.Len() == 0 {
		return map[EntryRef]SearchEntry{}, nil
	}
	pairs := make([][2]any, len(refs))
	for i, ref := range refs {
		pairs[i] = [2]any{ref.Kind, ref.ID}
	}
	raw, err := json.Marshal(pairs)
	if err != nil {
		return nil, fmt.Errorf("encode search keys: %w", err)
	}
	rows, err := db.New(r.pool).SearchEntries(ctx, db.SearchEntriesParams{Allowed: set.allowed(), Keys: raw})
	if err != nil {
		return nil, fmt.Errorf("read searched entries: %w", err)
	}
	out := make(map[EntryRef]SearchEntry, len(rows))
	for i := range rows {
		row := &rows[i]
		ref := EntryRef{Kind: row.Kind, ID: row.ID}
		out[ref] = SearchEntry{
			EntryRef: ref, RepoID: row.RepoID, Owner: row.OwnerLogin, Repo: row.RepoName, Number: int(row.Number),
			AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			ThreadTitle: row.Title, ThreadState: row.State, ThreadKind: row.ThreadKind,
		}
	}
	return out, nil
}

// LookupThreads finds the threads numbered number in set, in the
// repository owner/name when they are given (either may be empty), most
// recently active first, at most ten.
func (r *Reader) LookupThreads(ctx context.Context, set RepoSet, owner, name string, number int) ([]IndexRef, error) {
	if set.Len() == 0 {
		return nil, nil
	}
	rows, err := db.New(r.pool).LookupThreads(ctx, db.LookupThreadsParams{
		Allowed: set.allowed(), Number: int32(number), Owner: owner, Name: name, //nolint:gosec // a thread number
	})
	if err != nil {
		return nil, fmt.Errorf("look up thread %d: %w", number, err)
	}
	out := make([]IndexRef, len(rows))
	for i, row := range rows {
		out[i] = IndexRef{RepoID: row.RepoID, Number: int(row.Number)}
	}
	return out, nil
}

// RepoNames is the owner and name of every repository in set, by owner
// and name.
func (r *Reader) RepoNames(ctx context.Context, set RepoSet) ([]RepoName, error) {
	if set.Len() == 0 {
		return nil, nil
	}
	rows, err := db.New(r.pool).RepoNames(ctx, set.allowed())
	if err != nil {
		return nil, fmt.Errorf("read repository names: %w", err)
	}
	out := make([]RepoName, len(rows))
	for i, row := range rows {
		out[i] = RepoName{ID: row.ID, Owner: row.OwnerLogin, Name: row.Name}
	}
	return out, nil
}

// IDs is the set's repository ids, ascending.
func (s RepoSet) IDs() []int64 { return s.allowed() }

// NewRepoSet is a set of the repositories ids, for a caller that knows
// them some other way than Reader.RepoSet (a test, an admin). It does
// not check that they exist.
func NewRepoSet(ids ...int64) RepoSet {
	s := slices.Clone(ids)
	slices.Sort(s)
	return RepoSet{ids: slices.Compact(s)}
}
