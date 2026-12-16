//go:build integration

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// seedSearch writes n generated threads across acme/api, acme/web and
// the canary: pull requests and issues, open, closed and merged, opened
// by people and by a bot, changing files under charts/lore, beside it
// (charts/lorem) and elsewhere, with comments by people and a bot.
func (s *signInStack) seedSearch(n int) {
	s.t.Helper()
	rng := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // a test's reproducible fixture
	human := store.User{ID: alice.ID, Login: alice.Login, Type: "User"}
	robot := store.User{ID: 99, Login: "renovate[bot]", Type: "Bot"}
	repos := []int64{api.ID, web.ID, vault.ID}
	files := [][]string{{"charts/lore/values.yaml"}, {"charts/lore/templates/a.yaml", "go.mod"}, {"charts/lorem/x.yaml"}, {"internal/x.go"}}
	var events []store.Event
	add := func(m store.Mutation) {
		events = append(events, store.Event{
			Key: fmt.Sprintf("seed:search:%d", len(events)), Source: store.SourceSync, InstallationID: installation.ID,
			ObservedAt: s.now(), Mutation: m,
		})
	}
	for i := range n {
		repo, number := repos[i%3], 100+i
		author := human
		if rng.IntN(3) == 0 {
			author = robot
		}
		at := s.now().Add(-time.Duration(rng.IntN(500)) * time.Hour)
		th := store.Thread{
			RepoID: repo, Number: number, Title: fmt.Sprintf("Change the chart %d", i), State: store.StateOpen,
			Author: &author, BaseRef: "main", HeadRef: "b", HeadSHA: fmt.Sprintf("h%d", i),
			CreatedAt: at, UpdatedAt: at.Add(time.Duration(rng.IntN(50)) * time.Hour),
		}
		m := &store.ThreadSynced{Thread: th}
		if rng.IntN(4) == 0 {
			m.ThreadKind = store.ThreadIssue
			if rng.IntN(2) == 0 {
				m.State, m.ClosedAt = store.StateClosed, &th.UpdatedAt
			}
		} else {
			for _, f := range files[rng.IntN(len(files))] {
				m.Files = append(m.Files, store.File{Path: f, Status: "modified"})
			}
			switch rng.IntN(3) {
			case 0:
				m.State, m.MergedAt, m.ClosedAt = store.StateMerged, &th.UpdatedAt, &th.UpdatedAt
			case 1:
				m.State, m.ClosedAt = store.StateClosed, &th.UpdatedAt
			}
		}
		add(m)
		for c := range rng.IntN(4) {
			commenter := human
			if c%2 == 1 {
				commenter = robot
			}
			add(&store.EntryUpserted{Entry: store.Entry{
				Kind: store.EntryComment, ID: int64(number*10 + c), RepoID: repo, Number: number, Author: &commenter,
				Body: fmt.Sprintf("about the chart, comment %d", c), CreatedAt: at.Add(time.Duration(c) * time.Minute),
				UpdatedAt: at.Add(time.Duration(c) * time.Minute),
			}})
		}
	}
	if _, err := s.writer.AppendAndApply(s.t.Context(), events...); err != nil {
		s.t.Fatalf("seed search: %v", err)
	}
	s.index()
}

// all pages through a search and returns every hit's key, in order.
func all(
	t *testing.T,
	svc *service.Search,
	p *asPerson,
	q string,
	in service.SearchIn,
	sort service.SearchSort,
	limit int,
) (keys []string, total int) {
	t.Helper()
	req := &service.SearchRequest{Q: q, In: in, Sort: sort, Limit: limit}
	for {
		res, err := svc.Search(t.Context(), p, req)
		if err != nil {
			t.Fatalf("Search(%q) = %v", q, err)
		}
		for i := range res.Threads {
			keys = append(keys, fmt.Sprintf("%d/%d", res.Threads[i].RepoID, res.Threads[i].Number))
		}
		for i := range res.Comments {
			keys = append(keys, fmt.Sprintf("%s-%d", res.Comments[i].Kind, res.Comments[i].ID))
		}
		total = res.ThreadsTotal
		if in == service.InComments {
			total = res.CommentsTotal
		}
		if res.Next == "" {
			return keys, total
		}
		req.PageToken = res.Next
	}
}

// sqlKeys runs a query answering keys.
func (s *signInStack) sqlKeys(sql string, args ...any) []string {
	s.t.Helper()
	rows, err := s.owner.Query(s.t.Context(), sql, args...)
	if err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, k)
	}
	return out
}

// TestSearchMatchesSQL: a search answers what the same question asked of
// Postgres does, pages in a total order, and counts its facets right.
func TestSearchMatchesSQL(t *testing.T) {
	s := startSignIn(t)
	s.seed(&vault)
	s.seedSearch(90)
	p := &asPerson{user: alice, set: store.NewRepoSet(api.ID, web.ID)}
	svc := service.NewSearch(&service.SearchOptions{Reader: s.reader, Index: s.health, Engine: s.search, Timeout: 10 * time.Second})

	t.Run("path:charts/lore is:merged -is:bot is the SQL answer", func(t *testing.T) {
		const where = `t.repo_id = ANY ($1) AND t.kind = 'pull' AND t.state = 'merged' AND t.author_login NOT LIKE '%[bot]'
			AND EXISTS (SELECT 1 FROM pull_files f WHERE f.repo_id = t.repo_id AND f.number = t.number
			            AND (f.path = 'charts/lore' OR f.path LIKE 'charts/lore/%'))`
		set := []int64{api.ID, web.ID}
		want := s.sqlKeys(`SELECT t.repo_id || '/' || t.number FROM threads t WHERE `+where, set)
		got, total := all(t, svc, p, "path:charts/lore is:merged -is:bot", service.InThreads, service.SortRelevance, 50)
		slices.Sort(want)
		slices.Sort(got)
		if len(want) == 0 || !slices.Equal(got, want) || total != len(want) {
			t.Errorf("threads = %v (total %d), SQL = %v", got, total, want)
		}

		want = s.sqlKeys(`SELECT e.kind || '-' || e.id FROM entries e JOIN threads t USING (repo_id, number)
			WHERE e.deleted_at IS NULL AND e.body <> '' AND `+where, set)
		got, total = all(t, svc, p, "path:charts/lore is:merged -is:bot", service.InComments, service.SortRelevance, 50)
		slices.Sort(want)
		slices.Sort(got)
		if len(want) == 0 || !slices.Equal(got, want) || total != len(want) {
			t.Errorf("comments = %v (total %d), SQL = %v", got, total, want)
		}
	})

	t.Run("a requested sort is a total order across pages", func(t *testing.T) {
		for _, in := range []service.SearchIn{service.InThreads, service.InComments} {
			for _, sort := range []service.SearchSort{service.SortUpdated, service.SortCreated} {
				got, total := all(t, svc, p, "chart", in, sort, 7)
				seen := map[string]bool{}
				for _, k := range got {
					if seen[k] {
						t.Errorf("%s by %s: %s on two pages", in, sort, k)
					}
					seen[k] = true
				}
				if len(got) != total || total == 0 {
					t.Errorf("%s by %s: %d hits over the pages, total %d", in, sort, len(got), total)
				}
				again, _ := all(t, svc, p, "chart", in, sort, 11)
				if !slices.Equal(got, again) {
					t.Errorf("%s by %s: pages of 7 and of 11 give different orders", in, sort)
				}
			}
		}
	})

	t.Run("facets count every hit, and name only visible repositories", func(t *testing.T) {
		res, err := svc.Search(t.Context(), p, &service.SearchRequest{Q: "chart", Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		want := s.sqlKeys(`SELECT t.state || '=' || count(*) FROM threads t WHERE t.repo_id = ANY ($1) GROUP BY t.state ORDER BY 1`,
			[]int64{api.ID, web.ID})
		var got []string
		for _, v := range res.Facets.State {
			got = append(got, fmt.Sprintf("%s=%d", v.Value, v.Count))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("state facet = %v, SQL = %v", got, want)
		}
		var repos []string
		for _, r := range res.Facets.Repo {
			repos = append(repos, r.Owner+"/"+r.Name)
		}
		slices.Sort(repos)
		if !slices.Equal(repos, []string{"acme/api", "acme/web"}) {
			t.Errorf("repository facet = %v, want acme/api and acme/web", repos)
		}
	})

	t.Run("the Postgres check drops a hit the index should not have given", func(t *testing.T) {
		leaky := service.NewSearch(&service.SearchOptions{Reader: s.reader, Index: s.health, Engine: &leakyEngine{s.search, vault.ID}})
		res, err := leaky.Search(t.Context(), p, &service.SearchRequest{Q: "chart"})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Threads) == 0 {
			t.Fatal("no hits at all: the check would be vacuous")
		}
		for i := range res.Threads {
			if res.Threads[i].RepoID == vault.ID {
				t.Errorf("a hit from the hidden repository came through: %+v", res.Threads[i])
			}
		}
	})
}

// leakyEngine is Meilisearch with the visibility filter taken off and a
// hit from a hidden repository put first, as a bug in the filter would.
type leakyEngine struct {
	*search.Client

	hidden int64
}

func (e *leakyEngine) Search(ctx context.Context, qs ...*search.Query) ([]search.Result, error) {
	res, err := e.Client.Search(ctx, qs...)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"repo_id": e.hidden, "number": 100 + 2, "_formatted": map[string]any{"title": "x"}})
	if err != nil {
		return nil, err
	}
	res[0].Hits = append([]json.RawMessage{raw}, res[0].Hits...)
	return res, nil
}
