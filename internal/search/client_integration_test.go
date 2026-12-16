//go:build integration

package search

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/meilisearch/meilisearch-go"

	"github.com/donaldgifford/lore/internal/search/searchtest"
)

var server *searchtest.Server

func TestMain(m *testing.M) {
	ctx := context.Background()
	var err error
	if server, err = searchtest.Start(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := server.Stop(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

// isolated is a client whose two indexes are this test's own.
func isolated(t *testing.T) (*Client, []Index) {
	t.Helper()
	c := New(server.URL, searchtest.MasterKey, nil)
	ixs := Indexes()
	for i := range ixs {
		ixs[i].UID = fmt.Sprintf("%s_%s", ixs[i].UID, t.Name())
	}
	return c, ixs
}

// set is s sorted: Meilisearch stores some lists in its own order.
func set(s []string) []string { return slices.Sorted(slices.Values(s)) }

func count(t *testing.T, c *Client, uid string) int64 {
	t.Helper()
	st, err := c.svc.Index(uid).GetStats(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return st.NumberOfDocuments
}

func TestEnsureIsIdempotent(t *testing.T) {
	c, ixs := isolated(t)
	ctx := t.Context()
	if err := c.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Ensure(ctx, ixs...); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	first := map[string]*meilisearch.Settings{}
	for _, ix := range ixs {
		s, err := c.Settings(ctx, ix.UID)
		if err != nil {
			t.Fatal(err)
		}
		first[ix.UID] = s
		if !slices.Equal(s.SearchableAttributes, ix.Settings.SearchableAttributes) ||
			!slices.Equal(s.RankingRules, ix.Settings.RankingRules) ||
			s.Faceting.MaxValuesPerFacet != ix.Settings.Faceting.MaxValuesPerFacet ||
			!slices.Equal(set(s.TypoTolerance.DisableOnAttributes), set(ix.Settings.TypoTolerance.DisableOnAttributes)) {
			t.Errorf("%s has settings %+v, faceting %+v, typos %+v; want %+v", ix.UID, s, s.Faceting, s.TypoTolerance, ix.Settings)
		}
		if got, want := set(s.FilterableAttributes), set(ix.Settings.FilterableAttributes); !slices.Equal(got, want) {
			t.Errorf("%s filters on %v, want %v", ix.UID, got, want)
		}
	}
	if err := c.Add(ctx, ixs[0].UID, []ThreadDocument{ThreadDoc(pull())}, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.Ensure(ctx, ixs...); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	for _, ix := range ixs {
		s, err := c.Settings(ctx, ix.UID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.SearchableAttributes, first[ix.UID].SearchableAttributes) ||
			!slices.Equal(s.FilterableAttributes, first[ix.UID].FilterableAttributes) {
			t.Errorf("the second Ensure changed %s's settings", ix.UID)
		}
	}
	if n := count(t, c, ixs[0].UID); n != 1 {
		t.Errorf("the second Ensure left %d documents, want the 1 there was", n)
	}
}

func TestWriteAndDelete(t *testing.T) {
	c, ixs := isolated(t)
	ctx := t.Context()
	if err := c.Ensure(ctx, ixs...); err != nil {
		t.Fatal(err)
	}
	threads, entries := ixs[0].UID, ixs[1].UID
	a, b := pull(), pull()
	b.RepoID, b.Number = 8, 1
	docs := []ThreadDocument{ThreadDoc(a), ThreadDoc(b)}
	if err := c.Add(ctx, threads, docs, len(docs)); err != nil {
		t.Fatal(err)
	}
	es := []EntryDocument{
		EntryDoc(a, &Entry{Kind: "comment", ID: 1, Body: "a timeout", CreatedAt: time.Now()}),
		EntryDoc(a, &Entry{Kind: "review_comment", ID: 1, Body: "and a retry", CreatedAt: time.Now()}),
		EntryDoc(b, &Entry{Kind: "comment", ID: 2, Body: "unrelated", CreatedAt: time.Now()}),
	}
	if err := c.Add(ctx, entries, es, len(es)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, c, entries); n != 3 {
		t.Fatalf("entries holds %d documents, want 3: one comment and one review comment share GitHub id 1", n)
	}

	// A filter on the copy of the thread narrows a search of comments.
	res, err := c.svc.Index(entries).Search(ctx, "retry", &meilisearch.SearchRequest{
		Filter: And(Eq("state", "merged"), Eq("labels", "bug"), Eq("dirs", "internal/ingest")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.EstimatedTotalHits != 1 {
		t.Errorf("is:merged label:bug path:internal/ingest retry found %d comments, want 1", res.EstimatedTotalHits)
	}

	// A digest round-trips, for the check of Phase 8.
	var got ThreadDocument
	if err := c.svc.Index(threads).GetDocument(ctx, docs[0].ID, nil, &got); err != nil {
		t.Fatal(err)
	}
	if got.Digest != docs[0].Digest {
		t.Errorf("stored digest %s, want %s", got.Digest, docs[0].Digest)
	}

	if err := c.Delete(ctx, threads, []string{docs[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteWhere(ctx, entries, InIDs("repo_id", []int64{7})); err != nil {
		t.Fatal(err)
	}
	if n, m := count(t, c, threads), count(t, c, entries); n != 1 || m != 1 {
		t.Errorf("after the deletes: %d threads and %d entries, want 1 and 1", n, m)
	}
	if err := c.DeleteWhere(ctx, entries, ""); err == nil {
		t.Error("DeleteWhere with no filter deleted, want it refused")
	}
}

func TestUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", "", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := c.Health(ctx); err == nil {
		t.Error("Health of nothing succeeded")
	}
}
