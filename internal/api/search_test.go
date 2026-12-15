package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// fakeSearch answers with res or err, and records what it was asked.
type fakeSearch struct {
	enabled bool
	res     service.SearchResult
	err     error
	asked   *service.SearchRequest
}

func (f *fakeSearch) Enabled() bool { return f.enabled }

func (f *fakeSearch) Search(_ context.Context, _ auth.Principal, req *service.SearchRequest) (service.SearchResult, error) {
	f.asked = req
	return f.res, f.err
}

func TestSearch(t *testing.T) {
	q, err := service.ParseQuery("retry -label:wip #4", "al")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeSearch{enabled: true, res: service.SearchResult{
		Query: q, ThreadsTotal: 1, CommentsTotal: 9, Next: "p2",
		Threads: []service.ThreadHit{{
			SearchThread: store.SearchThread{
				InboxRecord: store.InboxRecord{
					RepoID:      5,
					Owner:       "acme",
					Repo:        "web",
					Number:      4,
					Title:       "Retry",
					State:       "open",
					ChecksState: "SUCCESS",
				},
				Kind: "issue",
			},
			TitleSegments: []service.Segment{{Text: "Retry", Mark: true}}, Named: true,
		}},
		Facets: service.Facets{Repo: []service.RepoFacet{{RepoName: store.RepoName{ID: 5, Owner: "acme", Name: "web"}, Count: 1}}},
	}}
	h := NewServer(&Options{Auth: new(signedIn), Search: fake}).Handler()
	rec := do(t, h, http.MethodGet, BasePath+"/search?q=retry&sort=updated&limit=5", goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /search = %d %s", rec.Code, rec.Body)
	}
	if fake.asked.Q != "retry" || fake.asked.Sort != service.SortUpdated || fake.asked.Limit != 5 {
		t.Errorf("the service was asked %+v", fake.asked)
	}
	var got gen.SearchResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.In != gen.SearchResultInThreads || got.Threads == nil || len(*got.Threads) != 1 || got.Comments != nil ||
		got.CommentsTotal != 9 || got.NextPageToken == nil || len(got.Facets.Repository) != 1 {
		t.Fatalf("answer = %s", rec.Body)
	}
	hit := (*got.Threads)[0]
	if hit.Kind != gen.ThreadHitKindIssue || !hit.Named || hit.Checks != gen.ThreadHitChecksPassing || !hit.TitleSegments[0].Mark {
		t.Errorf("hit = %+v", hit)
	}
	if got.Query.Text != "retry" || len(got.Query.Filters) != 1 || !got.Query.Filters[0].Negated || len(got.Query.Refs) != 1 {
		t.Errorf("query read = %+v", got.Query)
	}
}

func TestSearchFailures(t *testing.T) {
	tests := []struct {
		name   string
		search *fakeSearch
		status int
		code   Code
	}{
		{"no search block", &fakeSearch{}, http.StatusNotImplemented, CodeSearchDisabled},
		{
			"a bad value",
			&fakeSearch{enabled: true, err: &service.QueryError{Prefix: "is", Value: "wip", Expected: "pr"}},
			http.StatusBadRequest,
			CodeBadRequest,
		},
		{"too long", &fakeSearch{enabled: true, err: service.ErrQueryTooLong}, http.StatusBadRequest, CodeBadRequest},
		{"meilisearch away", &fakeSearch{enabled: true, err: service.ErrSearchUnavailable}, http.StatusServiceUnavailable, CodeSearchUnavailable},
		{"too many at once", &fakeSearch{enabled: true, err: service.ErrTooManySearches}, http.StatusTooManyRequests, CodeRateLimited},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewServer(&Options{Auth: new(signedIn), Search: tt.search}).Handler()
			rec := do(t, h, http.MethodGet, BasePath+"/search?q=x", goodSession, "")
			var p gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tt.status || p.Code != string(tt.code) {
				t.Errorf("GET /search = %d %s, want %d %s", rec.Code, p.Code, tt.status, tt.code)
			}
		})
	}
}

func TestMetaSaysWhetherSearchIsOn(t *testing.T) {
	for _, on := range []bool{false, true} {
		h := NewServer(&Options{Search: &fakeSearch{enabled: on}}).Handler()
		rec := do(t, h, http.MethodGet, BasePath+"/meta", "", "")
		var m gen.Meta
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if m.Search != on {
			t.Errorf("getMeta search = %v, want %v", m.Search, on)
		}
	}
}
