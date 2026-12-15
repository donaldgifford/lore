//go:build integration

package e2e_test

import (
	"testing"
	"time"

	"github.com/meilisearch/meilisearch-go"

	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/search/searchtest"
	"github.com/donaldgifford/lore/test/fakegithub"
)

// live is the stack's live pair, once there is one.
func (s *stack) live() (search.Pair, bool) {
	s.t.Helper()
	live, ok, err := s.writer.LiveSearchIndex(s.t.Context())
	if err != nil {
		s.t.Fatalf("LiveSearchIndex() = %v", err)
	}
	return search.PairNamed(live.Suffix), ok
}

// indexed waits for a live pair and for every index row to be written.
func (s *stack) indexed() search.Pair {
	s.t.Helper()
	var pair search.Pair
	s.eventually("the search index to catch up", func() bool {
		var ok bool
		pair, ok = s.live()
		return ok && s.count(`SELECT count(*) FROM outbox WHERE kind = 'index' AND done_at IS NULL`) == 0
	})
	return pair
}

// documents is how many documents an index holds that match filter.
func (s *stack) documents(uid, filter string) int {
	s.t.Helper()
	raw := meilisearch.New(meili.URL, meilisearch.WithAPIKey(searchtest.MasterKey))
	var res meilisearch.DocumentsResult
	q := &meilisearch.DocumentsQuery{Limit: 1000, Fields: []string{"id"}}
	if filter != "" {
		q.Filter = filter
	}
	if err := raw.Index(uid).GetDocuments(s.t.Context(), q, &res); err != nil {
		s.t.Fatalf("read %s: %v", uid, err)
	}
	return int(res.Total)
}

// has reports whether an index holds the document id.
func (s *stack) has(uid, id string) bool {
	s.t.Helper()
	raw := meilisearch.New(meili.URL, meilisearch.WithAPIKey(searchtest.MasterKey))
	var doc map[string]any
	return raw.Index(uid).GetDocument(s.t.Context(), id, nil, &doc) == nil
}

// TestSearchFollowsGitHub: turning search on with history to index
// builds the index from the store, a check finds no difference, a new
// comment is searchable within the debounce and five seconds, and
// closing a pull request moves its comments from open to closed.
func TestSearchFollowsGitHub(t *testing.T) {
	t.Parallel()
	s := startSearch(t)
	s.gh.SetIssues(issues(time.Now())...)
	prs := pulls(time.Now())
	s.install(prs...)
	pair := s.indexed()

	threads := s.count(`SELECT count(*) FROM threads`)
	entries := s.count(`SELECT count(*) FROM entries WHERE deleted_at IS NULL AND state <> 'PENDING' AND body <> ''`)
	if got := s.documents(pair.Threads, ""); got != threads {
		t.Errorf("threads documents = %d, want one for each of the %d threads", got, threads)
	}
	if got := s.documents(pair.Entries, ""); got != entries || entries == 0 {
		t.Errorf("entries documents = %d, want one for each of the %d entries with a body", got, entries)
	}
	starter := &dispatch.Starter{Client: s.tc, TaskQueue: s.queue}
	found, err := starter.VerifyIndex(t.Context())
	if err != nil {
		t.Fatalf("VerifyIndex() = %v", err)
	}
	if found.Missing+found.Extra+found.Different+found.Unexpected != 0 {
		t.Errorf("verify-index after the backfill found %+v, want nothing", found)
	}

	t.Run("a comment is searchable within the debounce and five seconds", func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		comment := fakegithub.Comment{ID: 7777, Author: bob, Body: "searchable soon", CreatedAt: now, UpdatedAt: now}
		s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) { pr.Comments = append(pr.Comments, comment) })
		pr, _ := s.gh.Pull(api.ID, 1)
		sent := time.Now()
		s.accepted("issue_comment", fakegithub.IssueCommentEvent("created", &api, installation.ID, &pr, &comment, bob))
		s.eventually("the comment in the index", func() bool {
			return s.has(pair.Entries, search.EntryID("comment", 7777))
		})
		if took, limit := time.Since(sent), s.cfg.Sync.Debounce+5*time.Second; took > limit {
			t.Errorf("the comment took %v to be searchable, want under %v", took, limit)
		}
	})

	t.Run("closing a pull request moves its comments to closed", func(t *testing.T) {
		open := s.documents(pair.Entries, "repo_id = 1 AND number = 1 AND state = open")
		if open == 0 {
			t.Fatal("no open entries of #1 to move")
		}
		s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) {
			pr.State = fakegithub.StateClosed
			pr.UpdatedAt = time.Now().Truncate(time.Second)
		})
		pr, _ := s.gh.Pull(api.ID, 1)
		s.accepted("pull_request", fakegithub.PullRequestEvent("closed", &api, installation.ID, &pr, alice))
		s.eventually("the entries of #1 to be closed", func() bool {
			return s.documents(pair.Entries, "repo_id = 1 AND number = 1 AND state = closed") == open
		})
		if got := s.documents(pair.Entries, "repo_id = 1 AND number = 1 AND state = open"); got != 0 {
			t.Errorf("open entries of #1 after the close = %d, want none", got)
		}
	})
}
