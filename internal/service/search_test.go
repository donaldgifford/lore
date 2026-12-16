package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
)

// searcher is a principal who sees repositories 1 and 2.
type searcher struct{ repos []int64 }

func (searcher) Login() string         { return "al" }
func (searcher) Admin() bool           { return false }
func (searcher) UserID() (int64, bool) { return 7, true }
func (s searcher) AllowedRepos(context.Context) (store.RepoSet, error) {
	return store.NewRepoSet(s.repos...), nil
}

// searchStore answers as the store would: only what the set holds.
type searchStore struct {
	threads map[store.IndexRef]store.SearchThread
	live    bool
}

func (f *searchStore) SearchThreads(_ context.Context, set store.RepoSet, refs []store.IndexRef) (map[store.IndexRef]store.SearchThread, error) {
	out := map[store.IndexRef]store.SearchThread{}
	for _, r := range refs {
		if t, ok := f.threads[r]; ok && set.Contains(r.RepoID) {
			out[r] = t
		}
	}
	return out, nil
}

func (*searchStore) SearchEntries(context.Context, store.RepoSet, []store.EntryRef) (map[store.EntryRef]store.SearchEntry, error) {
	return map[store.EntryRef]store.SearchEntry{}, nil
}

func (f *searchStore) LookupThreads(_ context.Context, set store.RepoSet, _, _ string, number int) ([]store.IndexRef, error) {
	var out []store.IndexRef
	for r := range f.threads {
		if r.Number == number && set.Contains(r.RepoID) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (*searchStore) RepoNames(_ context.Context, set store.RepoSet) ([]store.RepoName, error) {
	all := []store.RepoName{{ID: 1, Owner: "acme", Name: "api"}, {ID: 2, Owner: "acme", Name: "web"}, {ID: 3, Owner: "acme", Name: "hidden"}}
	var out []store.RepoName
	for _, n := range all {
		if set.Contains(n.ID) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (f *searchStore) LiveSearchIndex(context.Context) (store.SearchIndex, bool, error) {
	return store.SearchIndex{Suffix: "a", Version: search.Version}, f.live, nil
}

// engine records what it was asked and answers with results.
type engine struct {
	mu      sync.Mutex
	asked   [][]*search.Query
	results []search.Result
	block   chan struct{}
}

func (e *engine) Search(ctx context.Context, qs ...*search.Query) ([]search.Result, error) {
	e.mu.Lock()
	e.asked = append(e.asked, qs)
	e.mu.Unlock()
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if e.results != nil {
		return e.results, nil
	}
	return []search.Result{{}, {}}, nil
}

func hit(t *testing.T, repo int64, number int, title string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"repo_id": repo, "number": number, "_formatted": map[string]any{"title": title, "body": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func newSearchFixture() (*searchStore, *engine) {
	st := &searchStore{live: true, threads: map[store.IndexRef]store.SearchThread{
		{RepoID: 1, Number: 418}: {
			InboxRecord: store.InboxRecord{RepoID: 1, Number: 418, Title: "Retry the webhook"},
			Kind:        string(store.ThreadPull),
		},
		{RepoID: 2, Number: 5}: {InboxRecord: store.InboxRecord{RepoID: 2, Number: 5, Title: "Flaky test"}, Kind: "issue"},
		{RepoID: 3, Number: 9}: {InboxRecord: store.InboxRecord{RepoID: 3, Number: 9, Title: "canary"}, Kind: string(store.ThreadPull)},
	}}
	return st, &engine{}
}

func TestSearchDisabled(t *testing.T) {
	s := NewSearch(&SearchOptions{Reader: &searchStore{}, Index: &searchStore{}})
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x"}); !errors.Is(err, ErrSearchDisabled) {
		t.Errorf("Search() with no engine = %v, want ErrSearchDisabled", err)
	}
}

func TestSearchWithNoRepositoriesAsksNothing(t *testing.T) {
	st, eng := newSearchFixture()
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
	res, err := s.Search(t.Context(), searcher{}, &SearchRequest{Q: "flaky"})
	if err != nil || res.ThreadsTotal != 0 || len(res.Threads) != 0 {
		t.Fatalf("Search() = %+v, %v; want nothing", res, err)
	}
	if len(eng.asked) != 0 {
		t.Errorf("Meilisearch was asked %d times for a person who sees nothing", len(eng.asked))
	}
}

func TestSearchDropsWhatTheStoreDoesNotShow(t *testing.T) {
	st, eng := newSearchFixture()
	eng.results = []search.Result{{Hits: []json.RawMessage{hit(t, 3, 9, "canary"), hit(t, 2, 5, "\x02Flaky\x03 test")}, Total: 2}, {}}
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
	res, err := s.Search(t.Context(), searcher{repos: []int64{1, 2}}, &SearchRequest{Q: "flaky"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Threads) != 1 || res.Threads[0].RepoID != 2 {
		t.Fatalf("threads = %+v, want only 2#5: the hidden hit dropped", res.Threads)
	}
	want := []Segment{{Text: "Flaky", Mark: true}, {Text: " test"}}
	if diff := cmp.Diff(want, res.Threads[0].TitleSegments); diff != "" {
		t.Errorf("title segments (-want +got):\n%s", diff)
	}
}

// filters is the filter of each query of the last search.
func (e *engine) filters() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	last := e.asked[len(e.asked)-1]
	out := make([]string, len(last))
	for i, q := range last {
		out[i] = q.Filter
	}
	return out
}

func TestSearchFilters(t *testing.T) {
	tests := []struct {
		q       string
		threads string
		entries string
	}{
		{q: "x", threads: "repo_id IN [1, 2]", entries: "repo_id IN [1, 2]"},
		{q: "repo:acme/api repo:web", threads: "repo_id IN [1, 2]", entries: "repo_id IN [1, 2]"},
		{q: "-repo:api", threads: "repo_id IN [2]", entries: "repo_id IN [2]"},
		{q: "repo:acme/hidden", threads: "repo_id IN [-1]", entries: "repo_id IN [-1]"},
		{q: "repo:acme/nothing-here", threads: "repo_id IN [-1]", entries: "repo_id IN [-1]"},
		{
			q:       "author:al author:bo label:bug label:api",
			threads: `(repo_id IN [1, 2]) AND ((author IN ["al", "bo"]) AND (labels = "bug") AND (labels = "api"))`,
			entries: `(repo_id IN [1, 2]) AND ((author IN ["al", "bo"]) AND (labels = "bug") AND (labels = "api"))`,
		},
		{
			q:       "commenter:al",
			threads: "(repo_id IN [1, 2]) AND (repo_id IN [-1])",
			entries: `(repo_id IN [1, 2]) AND (commenter IN ["al"])`,
		},
		{
			q:       "path:charts/lore is:merged -is:bot",
			threads: `(repo_id IN [1, 2]) AND (((dirs = "charts/lore") OR (paths = "charts/lore")) AND (state IN ["merged"]) AND (author_is_bot = false))`,
			entries: `(repo_id IN [1, 2]) AND (((dirs = "charts/lore") OR (paths = "charts/lore")) AND (state IN ["merged"]) AND (author_is_bot = false))`,
		},
		{
			q:       "checks:failing -review:approved",
			threads: `(repo_id IN [1, 2]) AND ((NOT (review_decision IN ["APPROVED"])) AND (checks IN ["FAILURE", "ERROR"]))`,
			entries: `(repo_id IN [1, 2]) AND ((NOT (review_decision IN ["APPROVED"])) AND (checks IN ["FAILURE", "ERROR"]))`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.q, func(t *testing.T) {
			st, eng := newSearchFixture()
			s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
			if _, err := s.Search(t.Context(), searcher{repos: []int64{1, 2}}, &SearchRequest{Q: tt.q}); err != nil {
				t.Fatal(err)
			}
			got := eng.filters()
			if got[0] != tt.threads || got[1] != tt.entries {
				t.Errorf("filters = %q, want threads %q and entries %q", got, tt.threads, tt.entries)
			}
		})
	}
}

func TestSearchNamedThreadsComeFirst(t *testing.T) {
	st, eng := newSearchFixture()
	eng.results = []search.Result{{Hits: []json.RawMessage{hit(t, 2, 5, "Flaky"), hit(t, 1, 418, "Retry")}, Total: 2}, {}}
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
	res, err := s.Search(t.Context(), searcher{repos: []int64{1, 2}}, &SearchRequest{Q: "acme/api#418 retry"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Threads) != 2 || !res.Threads[0].Named || res.Threads[0].Number != 418 || res.Threads[1].Number != 5 {
		t.Errorf("threads = %+v, want #418 named first and once, then #5", res.Threads)
	}

	// Only a ref: nothing to search for, and Meilisearch is not asked.
	asked := len(eng.asked)
	res, err = s.Search(t.Context(), searcher{repos: []int64{1, 2}}, &SearchRequest{Q: "#418"})
	if err != nil || len(res.Threads) != 1 || res.ThreadsTotal != 1 || len(eng.asked) != asked {
		t.Errorf("Search(#418) = %+v, %v, asked %d more; want the thread alone", res.Threads, err, len(eng.asked)-asked)
	}
}

func TestSearchFacetsNameOnlyWhatTheSetHolds(t *testing.T) {
	st, eng := newSearchFixture()
	eng.results = []search.Result{{Facets: map[string]map[string]int{
		"repo_id": {"1": 3, "3": 9, "x": 1}, "state": {"open": 2, "merged": 5},
	}}, {}}
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
	res, err := s.Search(t.Context(), searcher{repos: []int64{1, 2}}, &SearchRequest{Q: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Facets.Repo) != 1 || res.Facets.Repo[0].Name != "api" || res.Facets.Repo[0].Count != 3 {
		t.Errorf("repository facet = %+v, want acme/api alone", res.Facets.Repo)
	}
	if want := []FacetValue{{"merged", 5}, {"open", 2}}; !cmp.Equal(res.Facets.State, want) {
		t.Errorf("state facet = %+v, want %+v", res.Facets.State, want)
	}
}

func TestSearchUnavailable(t *testing.T) {
	st, eng := newSearchFixture()
	eng.block = make(chan struct{})
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng, Timeout: 20 * time.Millisecond})
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x"}); !errors.Is(err, ErrSearchUnavailable) {
		t.Errorf("Search() against a stalled engine = %v, want ErrSearchUnavailable", err)
	}
	st.live = false
	eng.block = nil
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x"}); !errors.Is(err, ErrSearchUnavailable) {
		t.Errorf("Search() with no index built = %v, want ErrSearchUnavailable", err)
	}
}

func TestSearchesPerPerson(t *testing.T) {
	st, eng := newSearchFixture()
	eng.block = make(chan struct{})
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng, PerPerson: 1, Timeout: time.Minute})
	done := make(chan error, 1)
	go func() {
		_, err := s.Search(context.Background(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x"})
		done <- err
	}()
	for {
		eng.mu.Lock()
		n := len(eng.asked)
		eng.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "y"}); !errors.Is(err, ErrTooManySearches) {
		t.Errorf("a second search at once = %v, want ErrTooManySearches", err)
	}
	close(eng.block)
	if err := <-done; err != nil {
		t.Errorf("the first search = %v", err)
	}
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "y"}); err != nil {
		t.Errorf("a search after the first ended = %v", err)
	}
}

func TestSearchPaging(t *testing.T) {
	st, eng := newSearchFixture()
	eng.results = []search.Result{{Total: 45}, {Total: 3}}
	s := NewSearch(&SearchOptions{Reader: st, Index: st, Engine: eng})
	res, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x", Sort: SortUpdated})
	if err != nil || res.Next == "" || res.ThreadsTotal != 45 || res.CommentsTotal != 3 {
		t.Fatalf("Search() = %+v, %v; want a next page and both totals", res, err)
	}
	q := eng.asked[0]
	if q[0].PerPage != SearchPageSize || q[1].PerPage != 0 || strings.Join(q[0].Sort, ",") != "updated_at:desc,id:asc" {
		t.Errorf("queries = %+v %+v, want a page of threads sorted with the id tie-break, and a count of comments", q[0], q[1])
	}
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x", PageToken: res.Next}); err != nil {
		t.Fatal(err)
	}
	if got := eng.asked[1][0].Page; got != 2 {
		t.Errorf("the next page asked for page %d, want 2", got)
	}
	if _, err := s.Search(t.Context(), searcher{repos: []int64{1}}, &SearchRequest{Q: "x", PageToken: "nonsense"}); !errors.Is(err, ErrBadPageToken) {
		t.Errorf("a bad page token = %v, want ErrBadPageToken", err)
	}
}
