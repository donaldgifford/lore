package activities

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

func snapThread(repo int64, number int, state string, entries ...store.IndexEntry) store.IndexThread {
	return store.IndexThread{
		RepoID: repo, Number: number, Kind: store.ThreadPull, State: state, Title: "t", Author: "al",
		Labels: []string{"bug"}, Paths: []string{"a/b.go"}, CreatedAt: time.Unix(100, 0), UpdatedAt: time.Unix(200, 0),
		Entries: entries,
	}
}

func TestPlanIndex(t *testing.T) {
	refs := []store.IndexRef{{RepoID: 1, Number: 1}, {RepoID: 1, Number: 2}, {RepoID: 3}}
	snap := []store.IndexThread{snapThread(1, 1, "closed",
		store.IndexEntry{Kind: "comment", ID: 10, Author: "bo", Body: "why"},
		store.IndexEntry{Kind: "comment", ID: 11, Gone: true},
		store.IndexEntry{Kind: "review", ID: 10, Author: "bo", Body: "ok"},
	)}
	ch := planIndex(refs, snap)

	if len(ch.threads) != 1 || ch.threads[0].ID != "1-1" {
		t.Errorf("threads %+v, want 1-1's document", ch.threads)
	}
	ids := make([]string, 0, len(ch.entries))
	for _, e := range ch.entries {
		ids = append(ids, e.ID)
		if e.State != "closed" {
			t.Errorf("entry %s copies state %q, want the thread's closed", e.ID, e.State)
		}
	}
	if want := []string{"comment-10", "review-10"}; !slices.Equal(ids, want) {
		t.Errorf("entries %v, want %v", ids, want)
	}
	if want := []string{"comment-11"}; !slices.Equal(ch.dropEntries, want) {
		t.Errorf("dropEntries %v, want %v: the deleted comment's document", ch.dropEntries, want)
	}
	if want := []string{"1-2"}; !slices.Equal(ch.dropThreads, want) {
		t.Errorf("dropThreads %v, want %v: the thread the store no longer has", ch.dropThreads, want)
	}
	if want := []store.IndexRef{{RepoID: 1, Number: 2}}; !slices.Equal(ch.goneThreads, want) {
		t.Errorf("goneThreads %v, want %v", ch.goneThreads, want)
	}
	if want := []int64{3}; !slices.Equal(ch.purged, want) {
		t.Errorf("purged %v, want %v", ch.purged, want)
	}
	if ch.documents() != 5 {
		t.Errorf("documents() = %d, want 5", ch.documents())
	}
}

// recorder records what is written, in order.
type recorder struct{ calls []string }

func (r *recorder) Add(_ context.Context, uid string, _ any, n int) error {
	r.calls = append(r.calls, fmt.Sprintf("add %s %d", uid, n))
	return nil
}

func (r *recorder) Delete(_ context.Context, uid string, ids []string) error {
	if len(ids) > 0 {
		r.calls = append(r.calls, fmt.Sprintf("delete %s %v", uid, ids))
	}
	return nil
}

func (r *recorder) DeleteWhere(_ context.Context, uid, filter string) error {
	r.calls = append(r.calls, fmt.Sprintf("delete %s where %s", uid, filter))
	return nil
}

func TestIndexChangeWrite(t *testing.T) {
	refs := []store.IndexRef{{RepoID: 1, Number: 1}, {RepoID: 1, Number: 2}, {RepoID: 3}}
	snap := []store.IndexThread{snapThread(1, 1, "open", store.IndexEntry{Kind: "comment", ID: 10, Body: "x"})}
	ch := planIndex(refs, snap)
	var r recorder
	if err := ch.write(t.Context(), &r, search.PairNamed("v")); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"delete threads_v where repo_id IN [3]",
		"delete entries_v where repo_id IN [3]",
		"delete threads_v [1-2]",
		"delete entries_v where (repo_id = 1) AND (number = 2)",
		"add threads_v 1",
		"add entries_v 1",
	}
	if !slices.Equal(r.calls, want) {
		t.Errorf("writes:\n%v\nwant:\n%v", r.calls, want)
	}
}

func TestCompareIndex(t *testing.T) {
	want := map[string]expected{
		"1-1":       {digest: "a", thread: store.IndexRef{RepoID: 1, Number: 1}},
		"comment-1": {digest: "b", thread: store.IndexRef{RepoID: 1, Number: 1}},
		"1-2":       {digest: "c", thread: store.IndexRef{RepoID: 1, Number: 2}},
		"1-3":       {digest: "d", thread: store.IndexRef{RepoID: 1, Number: 3}},
	}
	threads := []search.Stored{
		{ID: "1-1", Digest: "a", RepoID: 1, Number: 1},
		{ID: "1-2", Digest: "old", RepoID: 1, Number: 2},
		{ID: "2-9", Digest: "x", RepoID: 2, Number: 9},
	}
	entries := []search.Stored{{ID: "comment-1", Digest: "b", RepoID: 1, Number: 1}}
	var res workflows.VerifyIndexResult
	refs := compareIndex(&res, want, threads, entries)
	if res.Missing != 1 || res.Extra != 1 || res.Different != 1 {
		t.Errorf("found %+v, want one of each", res)
	}
	if w := []store.IndexRef{{RepoID: 1, Number: 2}, {RepoID: 1, Number: 3}, {RepoID: 2, Number: 9}}; !slices.Equal(refs, w) {
		t.Errorf("queued %v, want %v", refs, w)
	}
}
