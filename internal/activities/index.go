package activities

import (
	"context"
	"strconv"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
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
