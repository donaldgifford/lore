//go:build integration

package e2e_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/ingest"
	"github.com/donaldgifford/lore/internal/workflows"
	"github.com/donaldgifford/lore/test/fakegithub"
)

func asError[T error](err error, target *T) bool { return errors.As(err, target) }

// pulls is the history of acme/api: an open pull request with a
// conversation, a merged one and a closed one.
func pulls(now time.Time) []fakegithub.PR {
	day := 24 * time.Hour
	at := func(d time.Duration) time.Time { return now.Add(-d).Truncate(time.Second) }
	ptr := func(t time.Time) *time.Time { return &t }
	return []fakegithub.PR{
		{
			RepoID: api.ID, Number: 1, Title: "Add the widget", Body: "It widgets.", Author: alice,
			BaseRef: "main", BaseSHA: "b1", HeadRef: "widget", HeadSHA: "h1",
			CreatedAt: at(3 * day), UpdatedAt: at(2 * day), HeadCommittedAt: at(3 * day),
			Mergeable: fakegithub.MergeableYes, ReviewDecision: "APPROVED", ChecksState: "SUCCESS",
			Additions: 10, Deletions: 2,
			Labels:         []fakegithub.Label{{Name: "feature", Color: "00ff00"}},
			RequestedUsers: []fakegithub.User{bob},
			Files:          []fakegithub.File{{Path: "widget.go", Status: "ADDED", Additions: 10, Deletions: 2}},
			Comments: []fakegithub.Comment{
				{ID: 11, Author: bob, Body: "Does it widget?", CreatedAt: at(3 * day), UpdatedAt: at(3 * day)},
				{ID: 12, Author: alice, Body: "It does.", CreatedAt: at(2 * day), UpdatedAt: at(2 * day)},
			},
			Reviews: []fakegithub.Review{
				{ID: 21, Author: bob, State: fakegithub.ReviewApproved, Body: "Ship it.", CommitSHA: "h1", SubmittedAt: at(2 * day)},
			},
			ReviewComments: []fakegithub.ReviewComment{{
				ID: 31, ReviewID: 21, Author: bob, Body: "Nice.", Path: "widget.go", Side: "RIGHT", Line: 3,
				OriginalLine: 3, CommitSHA: "h1", DiffHunk: "@@ -0,0 +1,3 @@", CreatedAt: at(2 * day), UpdatedAt: at(2 * day),
			}},
		},
		{
			RepoID: api.ID, Number: 2, Title: "Fix the gadget", Author: bob, State: fakegithub.StateMerged,
			BaseRef: "main", BaseSHA: "b2", HeadRef: "gadget", HeadSHA: "h2", MergedBy: &alice,
			CreatedAt: at(10 * day), UpdatedAt: at(9 * day), ClosedAt: ptr(at(9 * day)), MergedAt: ptr(at(9 * day)),
		},
		{
			RepoID: api.ID, Number: 3, Title: "Try a thing", Author: alice, State: fakegithub.StateClosed,
			BaseRef: "main", BaseSHA: "b3", HeadRef: "thing", HeadSHA: "h3",
			CreatedAt: at(20 * day), UpdatedAt: at(19 * day), ClosedAt: ptr(at(19 * day)),
		},
	}
}

// issues is the issues of acme/api: an open one with a conversation, and
// one closed as not planned. They number after the pull requests.
func issues(now time.Time) []fakegithub.Issue {
	day := 24 * time.Hour
	at := func(d time.Duration) time.Time { return now.Add(-d).Truncate(time.Second) }
	closed := at(4 * day)
	return []fakegithub.Issue{
		{
			RepoID: api.ID, Number: 10, Title: "The widget wobbles", Body: "It wobbles.", Author: bob,
			CreatedAt: at(5 * day), UpdatedAt: at(1 * day),
			Labels:    []fakegithub.Label{{Name: "bug", Color: "d73a4a"}},
			Assignees: []fakegithub.User{alice},
			Comments: []fakegithub.Comment{
				{ID: 41, Author: alice, Body: "Seen it.", CreatedAt: at(1 * day), UpdatedAt: at(1 * day)},
			},
		},
		{
			RepoID: api.ID, Number: 11, Title: "Paint it blue", Author: alice,
			State: fakegithub.StateClosed, StateReason: fakegithub.ReasonNotPlanned,
			CreatedAt: at(6 * day), UpdatedAt: closed, ClosedAt: &closed,
		},
	}
}

// TestInstallAndBackfill: installing the App on an account brings in the
// history of the repositories in scope, and nothing of the others,
// without lore writing anything to GitHub.
func TestInstallAndBackfill(t *testing.T) {
	t.Parallel()
	s := start(t)
	s.gh.SetTeams(fakegithub.Team{ID: 70, Org: account, Slug: "platform", Name: "Platform", Members: []fakegithub.User{alice, bob}})
	s.gh.SetIssues(issues(time.Now())...)
	s.install(pulls(time.Now())...)

	if got := s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND kind = 'pull'`, api.ID); got != 3 {
		t.Errorf("pull requests of acme/api = %d, want 3", got)
	}
	if got := s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND kind = 'issue'`, api.ID); got != 2 {
		t.Errorf("issues of acme/api = %d, want 2", got)
	}
	if got := s.count(`SELECT count(*) FROM pulls WHERE repo_id = $1 AND number >= 10`, api.ID); got != 0 {
		t.Errorf("pull rows of issues = %d, want none", got)
	}
	if got := query[string](
		s,
		`SELECT state || '/' || state_reason FROM threads WHERE repo_id = $1 AND number = 11`,
		api.ID,
	); got != "closed/not_planned" {
		t.Errorf("state of issue 11 = %q, want closed/not_planned", got)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM entries WHERE number = 10 AND kind = 'comment'`: 1,
		`SELECT count(*) FROM thread_labels WHERE number = 10`:                1,
		`SELECT count(*) FROM assignees WHERE number = 10`:                    1,
	} {
		if got := s.count(query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	for number, want := range map[int]string{1: "open", 2: "merged", 3: "closed"} {
		if got := query[string](s, `SELECT state FROM threads WHERE repo_id = $1 AND number = $2`, api.ID, number); got != want {
			t.Errorf("state of #%d = %q, want %q", number, got, want)
		}
	}
	for kind, want := range map[string]int{"comment": 2, "review": 1, "review_comment": 1} {
		if got := s.count(`SELECT count(*) FROM entries WHERE repo_id = $1 AND number = 1 AND kind = $2`, api.ID, kind); got != want {
			t.Errorf("%s entries of #1 = %d, want %d", kind, got, want)
		}
	}
	if got := query[string](s, `SELECT review_decision FROM pulls WHERE repo_id = $1 AND number = 1`, api.ID); got != "APPROVED" {
		t.Errorf("review decision of #1 = %q, want APPROVED", got)
	}
	if got := s.count(`SELECT count(*) FROM pull_files WHERE repo_id = $1 AND number = 1`, api.ID); got != 1 {
		t.Errorf("changed files of #1 = %d, want 1", got)
	}
	if got := s.count(`SELECT count(*) FROM events WHERE source = 'backfill' AND kind = 'thread.synced'`); got != 5 {
		t.Errorf("backfilled thread events = %d, want 5", got)
	}

	if query[bool](s, `SELECT in_scope FROM repos WHERE id = $1`, scratch.ID) {
		t.Error("acme/scratch-pad is in scope, want it left out by the scope block")
	}
	if got := s.count(`SELECT count(*) FROM threads WHERE repo_id = $1`, scratch.ID); got != 0 {
		t.Errorf("threads of acme/scratch-pad = %d, want 0", got)
	}
	if writes := s.gh.Writes(); len(writes) != 0 {
		t.Errorf("lore wrote to GitHub: %v", writes)
	}
	for _, m := range s.gh.Mints() {
		for name, level := range m.Permissions {
			if level != "read" {
				t.Errorf("installation token asked for %s: %s, want read only", name, level)
			}
		}
	}
}

// TestDuplicateAndOutOfOrderDeliveries: a delivery GitHub sends twice is
// recorded once, and an older observation arriving after a newer one
// does not overwrite it.
func TestDuplicateAndOutOfOrderDeliveries(t *testing.T) {
	t.Parallel()
	s := start(t)
	now := time.Now()
	s.install(pulls(now)...)

	pr, _ := s.gh.Pull(api.ID, 1)
	newer, older := pr, pr
	newer.Title, newer.UpdatedAt = "Add the widget, properly", now.Add(-time.Minute).Truncate(time.Second)
	older.Title, older.UpdatedAt = "Add the widget, nearly", now.Add(-2*time.Minute).Truncate(time.Second)
	s.gh.PutPull(newer)

	edited := func(p *fakegithub.PR) map[string]any {
		return fakegithub.PullRequestEvent("edited", &api, installation.ID, p, alice)
	}
	s.accepted("pull_request", edited(&newer), fakegithub.WithGUID("11111111-1111-4111-8111-111111111111"))
	s.accepted("pull_request", edited(&newer), fakegithub.WithGUID("11111111-1111-4111-8111-111111111111"))
	s.accepted("pull_request", edited(&older), fakegithub.WithGUID("22222222-2222-4222-8222-222222222222"))

	if got := s.count(`SELECT count(*) FROM deliveries WHERE guid = '11111111-1111-4111-8111-111111111111'`); got != 1 {
		t.Errorf("deliveries recorded for the repeated GUID = %d, want 1", got)
	}
	if got := s.count(`SELECT count(*) FROM events
		WHERE delivery_guid = '11111111-1111-4111-8111-111111111111' AND kind = 'thread.hinted'`); got != 1 {
		t.Errorf("events of the repeated delivery = %d, want 1", got)
	}
	if got := query[string](s, `SELECT outcome FROM events
		WHERE delivery_guid = '22222222-2222-4222-8222-222222222222' AND kind = 'thread.hinted'`); got != "stale" {
		t.Errorf("outcome of the late, older delivery = %q, want stale", got)
	}

	s.eventually("the sync of #1", func() bool { return s.settled(api.ID, 1) })
	if got := query[string](s, `SELECT title FROM threads WHERE repo_id = $1 AND number = 1`, api.ID); got != newer.Title {
		t.Errorf("title of #1 = %q, want %q", got, newer.Title)
	}
}

// TestBurstIsOneSync: a burst of webhooks for one thread costs one read
// of it.
func TestBurstIsOneSync(t *testing.T) {
	t.Parallel()
	s := start(t)
	now := time.Now()
	s.install(pulls(now)...)
	before := s.gh.GraphQLCalls(fakegithub.OpThread)

	const burst = 10
	var last string
	for i := range burst {
		last = fmt.Sprintf("Add the widget, take %d", i)
		s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) {
			pr.Title = last
			pr.UpdatedAt = now.Add(time.Duration(i-burst) * time.Second).Truncate(time.Second)
		})
		pr, _ := s.gh.Pull(api.ID, 1)
		s.accepted("pull_request", fakegithub.PullRequestEvent("edited", &api, installation.ID, &pr, alice))
	}

	s.eventually("the burst to be synced", func() bool {
		return s.settled(api.ID, 1) &&
			s.count(`SELECT count(*) FROM events WHERE source = 'sync' AND kind = 'thread.synced' AND repo_id = $1`, api.ID) > 0
	})
	if got := s.gh.GraphQLCalls(fakegithub.OpThread) - before; got != 1 {
		t.Errorf("reads of #1 for %d webhooks = %d, want 1", burst, got)
	}
	if got := query[string](s, `SELECT title FROM threads WHERE repo_id = $1 AND number = 1`, api.ID); got != last {
		t.Errorf("title of #1 = %q, want %q", got, last)
	}
}

// TestDeliveryIsOneTrace: one webhook delivery is one trace, from ingest
// through the outbox and Temporal to the sync's write to the store
// (IMPL-0002 Phase 2). It does not run in parallel: it owns the global
// tracer provider while it runs.
func TestDeliveryIsOneTrace(t *testing.T) {
	spans := recordSpans(t)
	s := start(t)
	now := time.Now()
	s.install(pulls(now)...)
	synced := func() int {
		return s.count(`SELECT count(*) FROM events WHERE source = 'sync' AND kind = 'thread.synced' AND repo_id = $1`, api.ID)
	}
	before := synced()

	s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) {
		pr.Title = "Add the widget, traced"
		pr.UpdatedAt = now.Truncate(time.Second)
	})
	pr, _ := s.gh.Pull(api.ID, 1)
	s.accepted("pull_request", fakegithub.PullRequestEvent("edited", &api, installation.ID, &pr, alice))
	s.eventually("the delivery to be synced", func() bool { return s.settled(api.ID, 1) && synced() > before })

	var delivery sdktrace.ReadOnlySpan
	for _, sp := range spans.Ended() {
		if sp.Name() == "POST "+ingest.Path {
			delivery = sp
		}
	}
	if delivery == nil {
		t.Fatal("no span for the delivery")
	}
	trace := delivery.SpanContext().TraceID()
	names := map[string]bool{}
	s.eventually("the sync's spans to end", func() bool {
		for _, sp := range spans.Ended() {
			if sp.SpanContext().TraceID() == trace {
				names[sp.Name()] = true
			}
		}
		return names["sync"]
	})
	for _, want := range []string{"db InsertOutbox", "dispatch sync_thread", "sync", "db UpsertThread"} {
		if !names[want] {
			t.Errorf("the delivery's trace has no %q span; it has %v", want, names)
		}
	}
	read := false
	for name := range names {
		read = read || strings.HasPrefix(name, "github POST") && strings.HasSuffix(name, "graphql")
	}
	if !read {
		t.Errorf("the delivery's trace has no GraphQL read; it has %v", names)
	}
}

// TestOutageIsRepaired: what happened on GitHub while no webhook got
// through is in the store after the repair schedule runs, with nobody
// doing anything.
func TestOutageIsRepaired(t *testing.T) {
	t.Parallel()
	s := start(t)
	now := time.Now()
	s.gh.SetTeams(fakegithub.Team{ID: 70, Org: account, Slug: "platform", Name: "Platform", Members: []fakegithub.User{alice, bob}})
	s.gh.SetIssues(issues(now)...)
	s.install(pulls(now)...)

	// The outage. A pull request is retitled and commented on, another
	// is opened, and a label is created; none of the webhooks arrives.
	// GitHub got no answer for the last and holds it as failed.
	during := now.Add(-3 * time.Minute).Truncate(time.Second)
	s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) {
		pr.Title = "Add the widget, after the outage"
		pr.UpdatedAt = during
		pr.Comments = append(pr.Comments, fakegithub.Comment{
			ID: 13, Author: bob, Body: "Written during the outage.", CreatedAt: during, UpdatedAt: during,
		})
	})
	s.gh.PutPull(fakegithub.PR{
		RepoID: api.ID, Number: 4, Title: "Opened during the outage", Author: bob,
		BaseRef: "main", BaseSHA: "b4", HeadRef: "outage", HeadSHA: "h4",
		CreatedAt: during, UpdatedAt: during, Mergeable: fakegithub.MergeableYes,
	})
	s.gh.UpdateIssue(api.ID, 10, func(is *fakegithub.Issue) {
		is.State, is.StateReason, is.ClosedAt, is.UpdatedAt = fakegithub.StateClosed, fakegithub.ReasonCompleted, &during, during
	})
	s.gh.PutIssue(fakegithub.Issue{
		RepoID: api.ID, Number: 12, Title: "Filed during the outage", Author: bob, CreatedAt: during, UpdatedAt: during,
	})
	missed := s.gh.RecordUndelivered(t, "label",
		fakegithub.LabelEvent("created", &api, installation.ID, fakegithub.Label{Name: "outage", Color: "ff0000"}, "", alice))

	// The schedule is what runs the repair; the test only brings its
	// next run forward.
	schedule := s.tc.ScheduleClient().GetHandle(t.Context(), workflows.RepairScheduleID(appName))
	if err := schedule.Trigger(t.Context(), client.ScheduleTriggerOptions{}); err != nil {
		t.Fatalf("trigger the repair schedule: %v", err)
	}

	s.eventually("the repair", func() bool {
		return s.count(`SELECT count(*) FROM installation_sync
			WHERE installation_id = $1 AND repaired_through IS NOT NULL`, installation.ID) == 1 &&
			s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number = 4`, api.ID) == 1 &&
			s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number = 12 AND kind = 'issue'`, api.ID) == 1 &&
			s.count(`SELECT count(*) FROM threads WHERE repo_id = $1 AND number = 10 AND state = 'closed'`, api.ID) == 1 &&
			s.count(`SELECT count(*) FROM entries WHERE kind = 'comment' AND id = 13`) == 1 &&
			s.count(`SELECT count(*) FROM labels WHERE repo_id = $1 AND name = 'outage'`, api.ID) == 1 &&
			s.count(`SELECT count(*) FROM team_members WHERE team_id = 70`) == 2
	})
	if got := query[string](s, `SELECT title FROM threads WHERE repo_id = $1 AND number = 1`, api.ID); got != "Add the widget, after the outage" {
		t.Errorf("title of #1 = %q, want the one set during the outage", got)
	}
	if got := query[string](s, `SELECT status FROM deliveries WHERE guid = $1`, missed.GUID); got != "applied" {
		t.Errorf("status of the redelivered delivery = %q, want applied", got)
	}
	if got := query[string](s, `SELECT last_repair_error FROM installation_sync WHERE installation_id = $1`, installation.ID); got != "" {
		t.Errorf("last repair error = %q, want none", got)
	}
	if got := s.gh.GraphQLCalls(fakegithub.OpUpdatedThreads); got == 0 {
		t.Error("the repair did not search for updated threads")
	}
	if writes := s.gh.Writes(); len(writes) != 0 {
		t.Errorf("lore wrote to GitHub: %v", writes)
	}
}
