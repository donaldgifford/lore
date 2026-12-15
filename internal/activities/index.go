package activities

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"go.temporal.io/sdk/temporal"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

// maxIndexBytes is the most JSON one write to Meilisearch carries.
const maxIndexBytes = 8 << 20

// indexChange is what one batch of index work does to a pair of indexes.
// The unit is a thread: its document and every entry's, which copy it,
// are written together from one snapshot of the store, so that closing a
// pull request also moves the copies on its comments.
type indexChange struct {
	threads []search.ThreadDocument
	entries []search.EntryDocument
	// dropThreads are the documents of threads the store no longer has,
	// and dropEntries those of entries that leave none: deleted, pending,
	// or without a body.
	dropThreads []string
	dropEntries []string
	// goneThreads lose every entry document: the store has no entries
	// left to name them by.
	goneThreads []store.IndexRef
	// purged repositories lose every document.
	purged []int64
}

// planIndex turns the refs of a batch and a snapshot of the threads they
// name into the change that makes a pair match the store.
func planIndex(refs []store.IndexRef, snap []store.IndexThread) indexChange {
	var ch indexChange
	have := make(map[store.IndexRef]bool, len(snap))
	for i := range snap {
		t := &snap[i]
		have[store.IndexRef{RepoID: t.RepoID, Number: t.Number}] = true
		st := searchThread(t)
		ch.threads = append(ch.threads, search.ThreadDoc(st))
		for j := range t.Entries {
			e := &t.Entries[j]
			if e.Gone {
				ch.dropEntries = append(ch.dropEntries, search.EntryID(e.Kind, e.ID))
				continue
			}
			ch.entries = append(ch.entries, search.EntryDoc(st, &search.Entry{
				Kind: e.Kind, ID: e.ID, Author: e.Author, Body: e.Body, CreatedAt: e.CreatedAt,
			}))
		}
	}
	for _, r := range refs {
		switch {
		case r.Number == 0:
			ch.purged = append(ch.purged, r.RepoID)
		case !have[r]:
			ch.dropThreads = append(ch.dropThreads, search.ThreadID(r.RepoID, r.Number))
			ch.goneThreads = append(ch.goneThreads, r)
		}
	}
	return ch
}

// searchThread is the search package's view of a stored thread.
func searchThread(t *store.IndexThread) *search.Thread {
	return &search.Thread{
		RepoID: t.RepoID, Number: t.Number, Kind: string(t.Kind), State: t.State, Draft: t.Draft,
		Title: t.Title, Body: t.Body, Author: t.Author, AuthorIsBot: t.AuthorIsBot,
		Labels: t.Labels, Assignees: t.Assignees, Paths: t.Paths,
		ReviewDecision: t.ReviewDecision, Checks: t.Checks,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, ClosedAt: t.ClosedAt,
	}
}

// indexWriter is what writing a change needs of search.Client.
type indexWriter interface {
	Add(ctx context.Context, uid string, docs any, n int) error
	Delete(ctx context.Context, uid string, ids []string) error
	DeleteWhere(ctx context.Context, uid, filter string) error
}

// write applies ch to pair. Deletions come first, so a thread removed
// and re-created in one batch ends with its new documents; each request
// waits for Meilisearch to finish before the next.
func (ch *indexChange) write(ctx context.Context, c indexWriter, pair search.Pair) error {
	if len(ch.purged) > 0 {
		filter := search.InIDs("repo_id", ch.purged)
		for _, uid := range []string{pair.Threads, pair.Entries} {
			if err := c.DeleteWhere(ctx, uid, filter); err != nil {
				return err
			}
		}
	}
	if err := c.Delete(ctx, pair.Threads, ch.dropThreads); err != nil {
		return err
	}
	if err := c.Delete(ctx, pair.Entries, ch.dropEntries); err != nil {
		return err
	}
	if len(ch.goneThreads) > 0 {
		parts := make([]string, len(ch.goneThreads))
		for i, r := range ch.goneThreads {
			parts[i] = search.And("repo_id = "+strconv.FormatInt(r.RepoID, 10), "number = "+strconv.Itoa(r.Number))
		}
		if err := c.DeleteWhere(ctx, pair.Entries, search.Or(parts...)); err != nil {
			return err
		}
	}
	for _, run := range search.Chunks(ch.threads, maxIndexBytes) {
		if err := c.Add(ctx, pair.Threads, run, len(run)); err != nil {
			return err
		}
	}
	for _, run := range search.Chunks(ch.entries, maxIndexBytes) {
		if err := c.Add(ctx, pair.Entries, run, len(run)); err != nil {
			return err
		}
	}
	return nil
}

// documents is how many documents ch writes or deletes, for the metrics.
func (ch *indexChange) documents() int {
	return len(ch.threads) + len(ch.entries) + len(ch.dropThreads) + len(ch.dropEntries)
}

// SearchIndex is what the activities need of search.Client.
type SearchIndex interface {
	indexWriter
	Ensure(ctx context.Context, indexes ...search.Index) error
	Exists(ctx context.Context, uid string) (bool, error)
	DeleteIndex(ctx context.Context, uid string) error
	Stored(ctx context.Context, uid string) ([]search.Stored, error)
}

// Index batch and rebuild sizes.
const (
	// indexClaim is how many index rows one WriteIndexBatch takes.
	indexClaim = 200
	// indexHold keeps claimed rows from a retry until the attempt that
	// claimed them has certainly stopped.
	indexHold = workflows.IndexWriteTimeout + time.Minute
	// reindexPage is how many threads one ReindexPage writes.
	reindexPage = 200
)

// errNoSearch is the activities' answer when there is no search block.
var errNoSearch = temporal.NewNonRetryableApplicationError("no search block in lore.hcl", errTypePermanent, nil)

// writeBudget is the context an index write runs in: it ends before the
// activity's timeout, so that a retry never overlaps it.
func writeBudget(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, workflows.IndexWriteTimeout-workflows.IndexWriteMargin)
}

// WriteIndexBatch claims a batch of index rows, writes what they name to
// the live pair, waits for Meilisearch to finish, and only then completes
// them. With no live pair the rows are completed unwritten: the rebuild
// that makes one reads the store, and queues again what changes while
// it runs.
func (a *Activities) WriteIndexBatch(ctx context.Context) (workflows.IndexBatchResult, error) {
	if a.search == nil {
		return workflows.IndexBatchResult{}, errNoSearch
	}
	ctx, cancel := writeBudget(ctx)
	defer cancel()
	claims, err := a.store.ClaimIndex(ctx, indexClaim, indexHold)
	if err != nil || len(claims) == 0 {
		return workflows.IndexBatchResult{}, err
	}
	res := workflows.IndexBatchResult{Claimed: len(claims)}
	refs := make([]store.IndexRef, len(claims))
	ids := make([]int64, len(claims))
	for i, c := range claims {
		refs[i], ids[i] = c.Ref, c.ID
	}
	live, ok, err := a.store.LiveSearchIndex(ctx)
	if err != nil {
		return res, err
	}
	if ok {
		ch, err := a.indexChange(ctx, refs)
		if err != nil {
			return res, err
		}
		if err := ch.write(ctx, a.search, search.PairNamed(live.Suffix)); err != nil {
			a.metrics.IndexFailed("batch")
			return res, fmt.Errorf("write the index: %w", err)
		}
		res.Documents = ch.documents()
	}
	if err := a.store.CompleteIndex(ctx, ids); err != nil {
		return res, err
	}
	now := a.now()
	lags := make([]time.Duration, len(claims))
	for i, c := range claims {
		lags[i] = now.Sub(c.CreatedAt)
	}
	a.metrics.IndexWritten("batch", res.Documents, lags)
	return res, nil
}

// indexChange reads refs' threads in one snapshot and plans the change.
func (a *Activities) indexChange(ctx context.Context, refs []store.IndexRef) (indexChange, error) {
	snap, err := a.store.IndexSnapshot(ctx, refs)
	if err != nil {
		return indexChange{}, err
	}
	return planIndex(refs, snap), nil
}

// BeginReindex records a pair about to be built and creates its two
// indexes with their settings. It is safe to repeat.
func (a *Activities) BeginReindex(ctx context.Context, suffix string) error {
	if a.search == nil {
		return errNoSearch
	}
	if _, err := a.store.BeginSearchIndex(ctx, suffix, search.Version); err != nil {
		return err
	}
	if err := a.search.Ensure(ctx, search.PairNamed(suffix).Indexes()...); err != nil {
		a.metrics.IndexFailed("rebuild")
		return err
	}
	return nil
}

// ReindexPage writes one page of threads, in store order, to the pair
// being built.
func (a *Activities) ReindexPage(ctx context.Context, in *workflows.ReindexInput) (workflows.ReindexPageResult, error) {
	if a.search == nil {
		return workflows.ReindexPageResult{}, errNoSearch
	}
	ctx, cancel := writeBudget(ctx)
	defer cancel()
	refs, err := a.store.ThreadKeysAfter(ctx, store.IndexRef{RepoID: in.After.RepoID, Number: in.After.Number}, reindexPage)
	if err != nil {
		return workflows.ReindexPageResult{}, err
	}
	res := workflows.ReindexPageResult{Next: in.After, Threads: len(refs), Done: len(refs) < reindexPage}
	if len(refs) == 0 {
		return res, nil
	}
	ch, err := a.indexChange(ctx, refs)
	if err != nil {
		return res, err
	}
	if err := ch.write(ctx, a.search, search.PairNamed(in.Suffix)); err != nil {
		a.metrics.IndexFailed("rebuild")
		return res, fmt.Errorf("write the new index: %w", err)
	}
	last := refs[len(refs)-1]
	res.Next = workflows.IndexCursor{RepoID: last.RepoID, Number: last.Number}
	a.metrics.IndexWritten("rebuild", ch.documents(), nil)
	return res, nil
}

// GoLiveIndex makes a built pair live, queueing what changed while it
// was built.
func (a *Activities) GoLiveIndex(ctx context.Context, suffix string) (int64, error) {
	queued, err := a.store.GoLive(ctx, suffix)
	if err != nil {
		return 0, err
	}
	a.metrics.IndexRebuilt(a.now())
	a.log.InfoContext(ctx, "search index live", "suffix", suffix, "version", search.Version, "queued", queued)
	return queued, nil
}

// verifyPage is how many threads one read of the store takes while
// checking the index.
const verifyPage = 500

// expected is what the store would put in the index for one document.
type expected struct {
	digest string
	thread store.IndexRef
}

// VerifyIndex compares the id and digest of every document in the live
// pair with what the store would build, and queues the threads of what
// is missing, extra or different. A difference with no index work
// waiting or queued since the check began is a bug: it is counted, and
// alerted on.
func (a *Activities) VerifyIndex(ctx context.Context) (workflows.VerifyIndexResult, error) {
	var res workflows.VerifyIndexResult
	if a.search == nil {
		return res, nil
	}
	began := a.now()
	live, ok, err := a.store.LiveSearchIndex(ctx)
	if err != nil || !ok {
		return res, err
	}
	pair := search.PairNamed(live.Suffix)
	// The index first, then the store: a change that lands between the
	// two is in the store with its index work queued after began.
	threads, err := a.search.Stored(ctx, pair.Threads)
	if err != nil {
		a.metrics.IndexFailed("verify")
		return res, err
	}
	entries, err := a.search.Stored(ctx, pair.Entries)
	if err != nil {
		a.metrics.IndexFailed("verify")
		return res, err
	}
	want, err := a.expectedIndex(ctx)
	if err != nil {
		return res, err
	}

	refs := compareIndex(&res, want, threads, entries)
	if res.Unexpected, err = a.store.QueueIndex(ctx, refs, began); err != nil {
		return res, err
	}
	a.metrics.IndexVerified(res.Missing, res.Extra, res.Different, res.Unexpected)
	if res.Unexpected > 0 {
		a.log.ErrorContext(ctx, "search index differs from the store with no work queued",
			"missing", res.Missing, "extra", res.Extra, "different", res.Different, "unexpected", res.Unexpected)
	}
	return res, nil
}

// compareIndex counts what differs between want and the stored
// documents into res, and returns the threads to write again.
func compareIndex(res *workflows.VerifyIndexResult, want map[string]expected, stored ...[]search.Stored) []store.IndexRef {
	queue := map[store.IndexRef]bool{}
	for _, docs := range stored {
		for _, d := range docs {
			w, ok := want[d.ID]
			switch {
			case !ok:
				res.Extra++
				queue[store.IndexRef{RepoID: d.RepoID, Number: d.Number}] = true
			case w.digest != d.Digest:
				res.Different++
				queue[w.thread] = true
			}
			delete(want, d.ID)
		}
	}
	for _, w := range want {
		res.Missing++
		queue[w.thread] = true
	}
	refs := make([]store.IndexRef, 0, len(queue))
	for r := range queue {
		if r.Number > 0 {
			refs = append(refs, r)
		}
	}
	slices.SortFunc(refs, func(a, b store.IndexRef) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.Number, b.Number))
	})
	return refs
}

// expectedIndex is every document the store would build, by id.
func (a *Activities) expectedIndex(ctx context.Context) (map[string]expected, error) {
	want := map[string]expected{}
	after := store.IndexRef{}
	for {
		refs, err := a.store.ThreadKeysAfter(ctx, after, verifyPage)
		if err != nil {
			return nil, err
		}
		if len(refs) == 0 {
			return want, nil
		}
		ch, err := a.indexChange(ctx, refs)
		if err != nil {
			return nil, err
		}
		for i := range ch.threads {
			d := &ch.threads[i]
			want[d.ID] = expected{digest: d.Digest, thread: store.IndexRef{RepoID: d.RepoID, Number: d.Number}}
		}
		for i := range ch.entries {
			d := &ch.entries[i]
			want[d.ID] = expected{digest: d.Digest, thread: store.IndexRef{RepoID: d.RepoID, Number: d.Number}}
		}
		after = refs[len(refs)-1]
	}
}
