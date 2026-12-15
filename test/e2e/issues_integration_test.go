//go:build integration

package e2e_test

import (
	"testing"
	"time"

	"github.com/donaldgifford/lore/test/fakegithub"
)

// TestIssueLifecycle: an issue's webhooks keep the store current from
// opened to deleted, without a read of GitHub, and a rebuild from the log
// gives the same rows. A transferred issue leaves its repository.
func TestIssueLifecycle(t *testing.T) {
	t.Parallel()
	s := start(t)
	now := time.Now().Truncate(time.Second)
	s.install(pulls(now)...)
	reads := s.gh.GraphQLCalls(fakegithub.OpIssue)

	step := 0
	tick := func() time.Time { step++; return now.Add(time.Duration(step) * time.Second) }
	is := fakegithub.Issue{
		RepoID: api.ID, Number: 20, Title: "The gadget squeaks", Body: "Loudly.", Author: alice,
		CreatedAt: now, UpdatedAt: tick(),
	}
	thread := func() string {
		return query[string](s, `SELECT title || '|' || state || '|' || state_reason || '|' || comments_count
			FROM threads WHERE repo_id = $1 AND number = 20 AND kind = 'issue'`, api.ID)
	}
	has := func(want string) func() bool {
		return func() bool {
			return s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number = 20`, api.ID) == 1 && thread() == want
		}
	}

	s.accepted("issues", fakegithub.IssuesEvent("opened", &api, installation.ID, &is, alice))
	s.eventually("the issue opened", has("The gadget squeaks|open||0"))

	is.Title, is.UpdatedAt = "The gadget squeaks at night", tick()
	s.accepted("issues", fakegithub.IssuesEvent("edited", &api, installation.ID, &is, alice))
	s.eventually("the issue edited", has("The gadget squeaks at night|open||0"))

	at := tick()
	is.Comments = append(is.Comments, fakegithub.Comment{ID: 501, Author: bob, Body: "Oil it.", CreatedAt: at, UpdatedAt: at})
	is.UpdatedAt = at
	s.accepted("issue_comment", fakegithub.IssueCommentOnIssueEvent("created", &api, installation.ID, &is, &is.Comments[0], bob))
	s.eventually("the comment", func() bool {
		return has("The gadget squeaks at night|open||1")() &&
			s.count(`SELECT count(*) FROM entries WHERE kind = 'comment' AND id = 501 AND number = 20`) == 1
	})

	closed := tick()
	is.State, is.StateReason, is.ClosedAt, is.UpdatedAt = fakegithub.StateClosed, fakegithub.ReasonCompleted, &closed, closed
	s.accepted("issues", fakegithub.IssuesEvent("closed", &api, installation.ID, &is, bob))
	s.eventually("the issue closed", has("The gadget squeaks at night|closed|completed|1"))

	is.State, is.StateReason, is.ClosedAt, is.UpdatedAt = fakegithub.StateOpen, fakegithub.ReasonReopened, nil, tick()
	s.accepted("issues", fakegithub.IssuesEvent("reopened", &api, installation.ID, &is, alice))
	s.eventually("the issue reopened", has("The gadget squeaks at night|open|reopened|1"))

	is.Labels, is.UpdatedAt = []fakegithub.Label{{Name: "bug", Color: "d73a4a"}}, tick()
	s.accepted("issues", fakegithub.IssuesEvent("labeled", &api, installation.ID, &is, alice))
	s.eventually("the label", func() bool {
		return s.count(`SELECT count(*) FROM thread_labels WHERE repo_id = $1 AND number = 20`, api.ID) == 1
	})

	if got := s.gh.GraphQLCalls(fakegithub.OpIssue); got != reads {
		t.Errorf("issue reads = %d, want %d: a full payload needs no read", got, reads)
	}
	if got := s.count(`SELECT count(*) FROM timeline WHERE repo_id = $1 AND number = 20`, api.ID); got < 4 {
		t.Errorf("timeline rows of the issue = %d, want one per action", got)
	}
	if got := s.count(`SELECT count(*) FROM pulls WHERE repo_id = $1 AND number = 20`, api.ID); got != 0 {
		t.Errorf("pull rows of the issue = %d, want none", got)
	}
	if writes := s.gh.Writes(); len(writes) != 0 {
		t.Errorf("lore wrote to GitHub: %v", writes)
	}

	// A rebuild from the log gives the same rows.
	before := s.dump()
	if _, err := s.writer.Rebuild(t.Context()); err != nil {
		t.Fatalf("Rebuild() = %v", err)
	}
	if after := s.dump(); after != before {
		t.Errorf("after Rebuild:\n%s\nwant:\n%s", after, before)
	}

	// A second issue is transferred out of scope, and the first deleted:
	// both leave the store, with what was written on them.
	moved := fakegithub.Issue{RepoID: api.ID, Number: 21, Title: "Wrong place", Author: bob, CreatedAt: now, UpdatedAt: tick()}
	s.accepted("issues", fakegithub.IssuesEvent("opened", &api, installation.ID, &moved, bob))
	s.eventually("the second issue", func() bool {
		return s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number = 21`, api.ID) == 1
	})
	there := fakegithub.Issue{RepoID: scratch.ID, Number: 1, Title: "Wrong place", Author: bob, CreatedAt: now, UpdatedAt: tick()}
	s.accepted("issues", fakegithub.IssuesEvent("transferred", &api, installation.ID, &moved, bob,
		fakegithub.WithTransfer(&scratch, &there)))
	s.accepted("issues", fakegithub.IssuesEvent("deleted", &api, installation.ID, &is, alice))
	s.eventually("both issues gone", func() bool {
		return s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number IN (20, 21)`, api.ID) == 0
	})
	for sql, want := range map[string]int{
		`SELECT count(*) FROM entries WHERE number = 20`:                0,
		`SELECT count(*) FROM thread_labels WHERE number = 20`:          0,
		`SELECT count(*) FROM threads WHERE repo_id = 2`:                0,
		`SELECT count(*) FROM removed_threads WHERE number IN (20, 21)`: 2,
		`SELECT count(*) FROM events WHERE kind = 'thread.removed'`:     2,
	} {
		if got := s.count(sql); got != want {
			t.Errorf("%s = %d, want %d", sql, got, want)
		}
	}

	// The rebuild agrees after the removals too.
	before = s.dump()
	if _, err := s.writer.Rebuild(t.Context()); err != nil {
		t.Fatalf("Rebuild() = %v", err)
	}
	if after := s.dump(); after != before {
		t.Errorf("after Rebuild:\n%s\nwant:\n%s", after, before)
	}
}

// dump is the projections of the threads, as text a rebuild must
// reproduce.
func (s *stack) dump() string {
	s.t.Helper()
	const sql = `SELECT concat_ws(E'\n',
		(SELECT string_agg(concat_ws('|', repo_id, number, kind, title, body, state, state_reason, comments_count,
			created_at, updated_at, closed_at), E'\n' ORDER BY repo_id, number) FROM threads),
		(SELECT string_agg(concat_ws('|', kind, id, repo_id, number, body, updated_at, deleted_at), E'\n'
			ORDER BY kind, id) FROM entries),
		(SELECT string_agg(concat_ws('|', repo_id, number, name), E'\n' ORDER BY repo_id, number, name) FROM thread_labels),
		(SELECT string_agg(concat_ws('|', repo_id, number, user_id), E'\n' ORDER BY repo_id, number, user_id) FROM assignees),
		(SELECT string_agg(concat_ws('|', repo_id, number), E'\n' ORDER BY repo_id, number) FROM removed_threads),
		(SELECT count(*)::text FROM timeline))`
	return query[string](s, sql)
}
