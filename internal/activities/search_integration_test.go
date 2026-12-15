//go:build integration

package activities

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meilisearch/meilisearch-go"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/search/searchtest"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

// indexEnv is the activities over a database of their own and the
// shared Meilisearch, with a raw client to read whole documents.
type indexEnv struct {
	t      *testing.T
	acts   *Activities
	writer *store.Writer
	raw    meilisearch.ServiceManager
	events int
}

func newIndexEnv(t *testing.T) *indexEnv {
	t.Helper()
	w := indexWriterDB(t)
	return &indexEnv{
		t:      t,
		acts:   New(&Options{Store: w, Search: search.New(meili.URL, searchtest.MasterKey, nil)}),
		writer: w,
		raw:    meilisearch.New(meili.URL, meilisearch.WithAPIKey(searchtest.MasterKey)),
	}
}

var (
	indexOrg   = store.User{ID: 1, Login: "acme", Type: "Organization"}
	indexAlice = store.User{ID: 11, Login: "alice", Type: "User"}
	indexT0    = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
)

// apply appends ms, each observed a minute after the last.
func (e *indexEnv) apply(ms ...store.Mutation) {
	e.t.Helper()
	for _, m := range ms {
		e.events++
		_, err := e.writer.AppendAndApply(e.t.Context(), store.Event{
			Key: fmt.Sprintf("e%d", e.events), Source: store.SourceSync, InstallationID: 9001,
			ObservedAt: indexT0.Add(time.Duration(e.events) * time.Minute), Mutation: m,
		})
		if err != nil {
			e.t.Fatalf("AppendAndApply(%s) = %v", m.Kind(), err)
		}
	}
}

// batch runs WriteIndexBatch until it claims nothing, as IndexBatch does.
func (e *indexEnv) batch() {
	e.t.Helper()
	for {
		res, err := e.acts.WriteIndexBatch(e.t.Context())
		if err != nil {
			e.t.Fatalf("WriteIndexBatch() = %v", err)
		}
		if res.Claimed == 0 {
			return
		}
	}
}

// rebuild runs a ReindexAll into suffix, by hand, calling between before
// the build goes live.
func (e *indexEnv) rebuild(suffix string, between func()) {
	e.t.Helper()
	ctx := e.t.Context()
	if err := e.acts.BeginReindex(ctx, suffix); err != nil {
		e.t.Fatalf("BeginReindex(%s) = %v", suffix, err)
	}
	in := &workflows.ReindexInput{Suffix: suffix}
	for {
		page, err := e.acts.ReindexPage(ctx, in)
		if err != nil {
			e.t.Fatalf("ReindexPage(%s) = %v", suffix, err)
		}
		in.After = page.Next
		if page.Done {
			break
		}
	}
	if between != nil {
		between()
	}
	if _, err := e.acts.GoLiveIndex(ctx, suffix); err != nil {
		e.t.Fatalf("GoLiveIndex(%s) = %v", suffix, err)
	}
}

func (e *indexEnv) live() search.Pair {
	e.t.Helper()
	live, ok, err := e.writer.LiveSearchIndex(e.t.Context())
	if err != nil || !ok {
		e.t.Fatalf("LiveSearchIndex() = %+v, %v, %v; want a live pair", live, ok, err)
	}
	return search.PairNamed(live.Suffix)
}

// thread reads a thread's document from the live pair; ok is false when
// there is none.
func (e *indexEnv) thread(repoID int64, number int) (doc search.ThreadDocument, ok bool) {
	e.t.Helper()
	err := e.raw.Index(e.live().Threads).GetDocument(e.t.Context(), search.ThreadID(repoID, number), nil, &doc)
	return doc, err == nil
}

// entries reads every entry document of the live pair.
func (e *indexEnv) entries() map[string]search.EntryDocument {
	e.t.Helper()
	var res meilisearch.DocumentsResult
	if err := e.raw.Index(e.live().Entries).GetDocuments(e.t.Context(), &meilisearch.DocumentsQuery{Limit: 1000}, &res); err != nil {
		e.t.Fatalf("read entries: %v", err)
	}
	var docs []search.EntryDocument
	if err := res.Results.DecodeInto(&docs); err != nil {
		e.t.Fatalf("decode entries: %v", err)
	}
	out := map[string]search.EntryDocument{}
	for i := range docs {
		out[docs[i].ID] = docs[i]
	}
	return out
}

func indexRepo(id int64, inScope bool) *store.RepoUpserted {
	return &store.RepoUpserted{Repo: store.Repo{
		ID: id, Owner: indexOrg, Name: fmt.Sprintf("r%d", id), InstallationID: 9001, DefaultBranch: "main", InScope: inScope,
	}}
}

func indexSync(repoID int64, number int, minute int, title, state string, labels ...string) *store.ThreadSynced {
	ls := make([]store.Label, len(labels))
	for i, l := range labels {
		ls[i] = store.Label{Name: l}
	}
	return &store.ThreadSynced{
		Thread: store.Thread{
			RepoID: repoID, Number: number, NodeID: fmt.Sprintf("PR_%d_%d", repoID, number),
			Title: title, State: state, Author: &indexAlice, BaseRef: "main", HeadRef: "f", HeadSHA: "h",
			CreatedAt: indexT0, UpdatedAt: indexT0.Add(time.Duration(minute) * time.Minute),
		},
		Labels: ls,
	}
}

func indexComment(id, repoID int64, number, minute int, body string) *store.EntryUpserted {
	return &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryComment, ID: id, RepoID: repoID, Number: number, Author: &indexAlice, Body: body,
		CreatedAt: indexT0, UpdatedAt: indexT0.Add(time.Duration(minute) * time.Minute),
	}}
}

// TestIndexFollowsTheStore walks the index through what changes a thread
// and its entries, a purge, a rebuild with writes during it and one
// interrupted halfway, and the cleanup after.
func TestIndexFollowsTheStore(t *testing.T) {
	e := newIndexEnv(t)
	ctx := t.Context()

	// Search turned on: no live pair, so a rebuild makes one.
	e.apply(
		&store.InstallationUpserted{Installation: store.Installation{ID: 9001, App: "lore", Account: indexOrg, RepositorySelection: "all"}},
		indexRepo(1, true), indexRepo(2, true),
		indexSync(1, 1, 1, "First title", store.StateOpen, "bug"),
		indexComment(901, 1, 1, 1, "a comment"),
		&store.EntryUpserted{Entry: store.Entry{
			Kind: store.EntryReview, ID: 902, RepoID: 1, Number: 1, Author: &indexAlice, Body: "a review",
			State: "APPROVED", CreatedAt: indexT0, UpdatedAt: indexT0,
		}},
	)
	e.batch() // no live pair: the rows are completed unwritten
	e.rebuild("a", nil)
	if doc, ok := e.thread(1, 1); !ok || doc.Title != "First title" {
		t.Fatalf("after the first rebuild the thread is %+v (%v), want its title", doc, ok)
	}

	t.Run("a title edit reaches the thread and every entry's copy", func(t *testing.T) {
		e.apply(indexSync(1, 1, 10, "Second title", store.StateOpen, "bug"))
		e.batch()
		if doc, _ := e.thread(1, 1); doc.Title != "Second title" {
			t.Errorf("thread title = %q, want Second title", doc.Title)
		}
		for id, d := range e.entries() {
			if d.Title != "Second title" {
				t.Errorf("%s's copy of the title = %q, want Second title", id, d.Title)
			}
		}
	})

	t.Run("a new, an edited and a deleted comment", func(t *testing.T) {
		e.apply(indexComment(903, 1, 1, 11, "a new comment"), indexComment(901, 1, 1, 12, "an edited comment"))
		e.batch()
		got := e.entries()
		if got["comment-903"].Body != "a new comment" || got["comment-901"].Body != "an edited comment" {
			t.Errorf("entries = %+v, want the new comment and the edit", got)
		}
		e.apply(&store.EntryDeleted{EntryKind: store.EntryComment, ID: 903, RepoID: 1, Number: 1})
		e.batch()
		if _, ok := e.entries()["comment-903"]; ok {
			t.Error("a deleted comment is still in the index")
		}
	})

	t.Run("a close and a label change reach every entry's copy", func(t *testing.T) {
		e.apply(indexSync(1, 1, 20, "Second title", store.StateClosed, "ui"))
		e.batch()
		if doc, _ := e.thread(1, 1); doc.State != store.StateClosed || !slices.Equal(doc.Labels, []string{"ui"}) {
			t.Errorf("thread = %s %v, want closed [ui]", doc.State, doc.Labels)
		}
		for id, d := range e.entries() {
			if d.State != store.StateClosed || !slices.Equal(d.Labels, []string{"ui"}) {
				t.Errorf("%s's copy = %s %v, want closed [ui]", id, d.State, d.Labels)
			}
		}
	})

	t.Run("a label rename", func(t *testing.T) {
		e.apply(&store.LabelUpserted{RepoID: 1, Label: store.Label{Name: "frontend"}, PreviousName: "ui"})
		e.batch()
		if doc, _ := e.thread(1, 1); !slices.Equal(doc.Labels, []string{"frontend"}) {
			t.Errorf("thread labels = %v, want [frontend]", doc.Labels)
		}
		for id, d := range e.entries() {
			if !slices.Equal(d.Labels, []string{"frontend"}) {
				t.Errorf("%s's copy of the labels = %v, want [frontend]", id, d.Labels)
			}
		}
	})

	t.Run("a purge", func(t *testing.T) {
		e.apply(indexSync(2, 5, 30, "Soon gone", store.StateOpen), indexComment(950, 2, 5, 30, "soon gone"))
		e.batch()
		if _, ok := e.thread(2, 5); !ok {
			t.Fatal("the thread to purge was never indexed")
		}
		e.apply(indexRepo(2, false), &store.RepoPurged{ID: 2})
		e.batch()
		if _, ok := e.thread(2, 5); ok {
			t.Error("a purged repository's thread is still in the index")
		}
		if _, ok := e.entries()["comment-950"]; ok {
			t.Error("a purged repository's comment is still in the index")
		}
	})

	t.Run("writes during a rebuild reach the new pair", func(t *testing.T) {
		e.rebuild("b", func() {
			// The build has read the store; this lands in the old pair,
			// and GoLive queues it again for the new one.
			e.apply(indexSync(1, 1, 40, "Written during the rebuild", store.StateClosed, "frontend"))
			e.batch()
		})
		if got := e.live(); got != search.PairNamed("b") {
			t.Fatalf("live pair = %+v, want b", got)
		}
		e.batch()
		if doc, _ := e.thread(1, 1); doc.Title != "Written during the rebuild" {
			t.Errorf("thread title in the new pair = %q, want the write made during the rebuild", doc.Title)
		}
	})

	t.Run("a rebuild interrupted halfway resumes", func(t *testing.T) {
		// The first attempt began, wrote a page and died; the workflow
		// repeats both, and they change nothing the second time.
		if err := e.acts.BeginReindex(ctx, "c"); err != nil {
			t.Fatalf("BeginReindex(c) = %v", err)
		}
		if _, err := e.acts.ReindexPage(ctx, &workflows.ReindexInput{Suffix: "c"}); err != nil {
			t.Fatalf("ReindexPage(c) = %v", err)
		}
		want := stored(t, e, e.live())
		e.rebuild("c", nil)
		if got := stored(t, e, e.live()); !slices.Equal(got, want) {
			t.Errorf("after a resumed rebuild the index holds %v, want %v", got, want)
		}
	})

	t.Run("replaced and abandoned pairs are deleted an hour on", func(t *testing.T) {
		if err := e.acts.BeginReindex(ctx, "abandoned"); err != nil {
			t.Fatalf("BeginReindex(abandoned) = %v", err)
		}
		// Begun after the live pair, it may be the rebuild running now.
		if n, err := e.acts.deleteStaleIndexes(ctx, time.Now().Add(2*time.Hour)); err != nil || n != 2 {
			t.Errorf("deleteStaleIndexes(in two hours) = %d, %v; want a and b, not the build begun since", n, err)
		}
		// A later build went live: the one begun before it was abandoned.
		e.rebuild("d", nil)
		if n, err := e.acts.deleteStaleIndexes(ctx, time.Now()); err != nil || n != 0 {
			t.Errorf("deleteStaleIndexes(now) = %d, %v; want nothing within the hour", n, err)
		}
		n, err := e.acts.deleteStaleIndexes(ctx, time.Now().Add(2*time.Hour))
		if err != nil || n != 2 {
			t.Errorf("deleteStaleIndexes(in two hours) = %d, %v; want c and abandoned", n, err)
		}
		for _, suffix := range []string{"a", "b", "c", "abandoned"} {
			if there, _ := e.acts.search.Exists(ctx, search.PairNamed(suffix).Threads); there {
				t.Errorf("pair %s is still in Meilisearch", suffix)
			}
		}
		if there, _ := e.acts.search.Exists(ctx, e.live().Threads); !there {
			t.Error("the live pair was deleted")
		}
	})
}

// stored is every id and digest of a pair, sorted.
func stored(t *testing.T, e *indexEnv, pair search.Pair) []string {
	t.Helper()
	var out []string
	for _, uid := range []string{pair.Threads, pair.Entries} {
		docs, err := e.acts.search.Stored(context.WithoutCancel(t.Context()), uid)
		if err != nil {
			t.Fatalf("Stored(%s) = %v", uid, err)
		}
		for _, d := range docs {
			out = append(out, d.ID+"="+d.Digest)
		}
	}
	slices.Sort(out)
	return out
}

// TestRebuildAtScale times a rebuild of 4,000 threads with 20 entries
// each, more than the backlog INV-0001 measured, against the five
// minutes IMPL-0002 allows. It takes minutes to load, so it runs only
// with LORE_INDEX_SCALE set.
func TestRebuildAtScale(t *testing.T) {
	if os.Getenv("LORE_INDEX_SCALE") == "" {
		t.Skip("set LORE_INDEX_SCALE to time a rebuild of 4,000 threads")
	}
	const threads, perThread = 4000, 20
	e := newIndexEnv(t)
	e.apply(
		&store.InstallationUpserted{Installation: store.Installation{ID: 9001, App: "lore", Account: indexOrg, RepositorySelection: "all"}},
		indexRepo(1, true),
	)
	body := strings.Repeat("A paragraph of a review comment, as long as most are. ", 8)
	batch := make([]store.Event, 0, perThread+1)
	for n := 1; n <= threads; n++ {
		batch = batch[:0]
		for _, m := range append([]store.Mutation{indexSync(1, n, 1, fmt.Sprintf("Thread %d", n), store.StateOpen, "bug")},
			entryRun(n, perThread, body)...) {
			e.events++
			batch = append(batch, store.Event{
				Key: fmt.Sprintf("e%d", e.events), Source: store.SourceSync, InstallationID: 9001,
				ObservedAt: indexT0, Mutation: m,
			})
		}
		if _, err := e.writer.AppendAndApply(t.Context(), batch...); err != nil {
			t.Fatalf("AppendAndApply(thread %d) = %v", n, err)
		}
	}

	began := time.Now()
	e.rebuild("scale", nil)
	took := time.Since(began)
	t.Logf("rebuilt %d threads and %d entries in %v", threads, threads*perThread, took)
	if took > 5*time.Minute {
		t.Errorf("the rebuild took %v, want under five minutes", took)
	}
	if doc, ok := e.thread(1, threads); !ok || doc.Title != fmt.Sprintf("Thread %d", threads) {
		t.Errorf("the last thread in the new pair = %+v (%v)", doc, ok)
	}
}

// entryRun is n comments on thread number.
func entryRun(number, n int, body string) []store.Mutation {
	out := make([]store.Mutation, n)
	for i := range out {
		out[i] = indexComment(int64(number*100+i), 1, number, 1, body)
	}
	return out
}
