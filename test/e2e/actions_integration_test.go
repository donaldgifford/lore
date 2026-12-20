//go:build integration

package e2e_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/test/fakegithub"
)

// headOf is the head commit of pull request n in the actions fixture.
func headOf(n int) string { return fmt.Sprintf("%040x", 0xac7000+n) }

// seedActions puts pull requests 1 to n of acme/api, by alice and asking
// for bob's review, on GitHub and in the store.
func (s *signInStack) seedActions(n int) {
	s.t.Helper()
	author := store.User{ID: alice.ID, Login: alice.Login, Type: "User"}
	at := s.now().Add(-time.Hour)
	for number := 1; number <= n; number++ {
		s.gh.PutPull(fakegithub.PR{
			RepoID: api.ID, Number: number, Title: "Change", Author: alice, BaseRef: "main", BaseSHA: "b",
			HeadRef: "h", HeadSHA: headOf(number), RequestedUsers: []fakegithub.User{bob}, CreatedAt: at, UpdatedAt: at,
		})
		_, err := s.writer.AppendAndApply(s.t.Context(), store.Event{
			Key: fmt.Sprintf("seed:actions:%d", number), Source: store.SourceSync, InstallationID: installation.ID, ObservedAt: at,
			Mutation: &store.ThreadSynced{
				Thread: store.Thread{
					RepoID: api.ID, Number: number, Title: "Change", State: store.StateOpen, Author: &author,
					BaseRef: "main", BaseSHA: "b", HeadRef: "h", HeadSHA: headOf(number), CreatedAt: at, UpdatedAt: at,
				},
				Mergeable: "MERGEABLE", ReviewDecision: "REVIEW_REQUIRED",
				ReviewRequests: []store.ReviewRequest{{Kind: store.ReviewerUser, ID: bob.ID, Name: bob.Login}},
			},
		})
		if err != nil {
			s.t.Fatalf("seed pull request %d: %v", number, err)
		}
	}
}

// audit is bob's latest audit row.
func (s *signInStack) audit() store.AuditEntry {
	s.t.Helper()
	rows, err := store.NewAudit(s.apiPool).OfUser(s.t.Context(), bob.ID, 1)
	if err != nil || len(rows) != 1 {
		s.t.Fatalf("audit log of bob = %+v, %v, want a row", rows, err)
	}
	return rows[0]
}

func (s *signInStack) audited() int {
	s.t.Helper()
	rows, err := store.NewAudit(s.apiPool).OfUser(s.t.Context(), bob.ID, 1000)
	if err != nil {
		s.t.Fatal(err)
	}
	return len(rows)
}

func review(number int, event, body string, comments ...map[string]any) map[string]any {
	if comments == nil {
		comments = []map[string]any{}
	}
	return map[string]any{"head_sha": headOf(number), "event": event, "body": body, "comments": comments}
}

func problemOf(t *testing.T, a answer) gen.Problem {
	t.Helper()
	var p gen.Problem
	if err := json.Unmarshal(a.body, &p); err != nil {
		t.Fatalf("%d %s is not a problem: %v", a.status, a.body, err)
	}
	return p
}

func pullPath(number int) string { return fmt.Sprintf("/repos/acme/api/pulls/%d", number) }

// TestActions sends reviews and comments through the API as bob, against
// the fake GitHub, and checks what GitHub got, what the audit log says
// and what bob is told.
func TestActions(t *testing.T) {
	s := startSignIn(t)
	s.seedActions(8)
	bobs := s.signIn("bob")
	// The footer names the pull request it is on.
	footer := func(number int) string {
		return fmt.Sprintf("<sub>Reviewed in [lore](https://lore.test/t/acme/api/%d)</sub>", number)
	}

	t.Run("an approval is the person's review, at the commit they were shown", func(t *testing.T) {
		draft := map[string]any{"head_sha": headOf(1), "body": "Looks right.", "comments": []any{}}
		if a := s.call(http.MethodPut, pullPath(1)+"/draft", bobs, draft); a.status != http.StatusOK {
			t.Fatalf("PUT draft = %d %s", a.status, a.body)
		}
		a := s.call(http.MethodPost, pullPath(1)+"/reviews", bobs, review(1, "APPROVE", "Looks right."))
		if a.status != http.StatusCreated {
			t.Fatalf("POST reviews = %d %s, want 201", a.status, a.body)
		}
		var sent gen.Sent
		if err := json.Unmarshal(a.body, &sent); err != nil {
			t.Fatal(err)
		}
		pr, _ := s.gh.Pull(api.ID, 1)
		if len(pr.Reviews) != 1 {
			t.Fatalf("reviews on GitHub = %+v, want one", pr.Reviews)
		}
		got := pr.Reviews[0]
		if got.Author.Login != "bob" || got.State != fakegithub.ReviewApproved || got.CommitSHA != headOf(1) ||
			got.Body != "Looks right.\n\n"+footer(1) || got.ID != sent.Id || sent.State == nil || *sent.State != "APPROVED" {
			t.Errorf("the review on GitHub = %+v (answer %+v), want bob's approval at the head with the footer", got, sent)
		}
		row := s.audit()
		if row.Action != service.ActionApprove || row.Outcome != store.AuditDone || row.RepoID != api.ID || row.Number != 1 ||
			row.CommitSHA != headOf(1) || row.Login != "bob" || row.RequestID == "" || row.CompletedAt == nil ||
			row.Detail["github_id"] != float64(sent.Id) {
			t.Errorf("the audit row = %+v, want a completed approval of #1 at its head", row)
		}
		if strings.Contains(fmt.Sprint(row.Detail), "Looks right") {
			t.Errorf("the audit row holds what bob wrote: %+v", row.Detail)
		}
		var left gen.Draft
		if s.get(pullPath(1)+"/draft?head_sha="+headOf(1), bobs, &left); left.Body != "" {
			t.Errorf("the draft after it was sent = %+v, want none", left)
		}
		hints, _ := s.acted.seen()
		want := store.ThreadRef{InstallationID: installation.ID, RepoID: api.ID, Owner: "acme", Repo: "api", Number: 1}
		if len(hints) != 1 || hints[0] != want {
			t.Errorf("the worker was asked to read %+v, want %+v", hints, want)
		}
	})

	t.Run("asking for changes, with comments on lines", func(t *testing.T) {
		a := s.call(http.MethodPost, pullPath(2)+"/reviews", bobs, review(2, "REQUEST_CHANGES", "Not yet.",
			map[string]any{"id": "c1", "path": "a.go", "side": "RIGHT", "line": 12, "body": "Why not the parent context?"},
			map[string]any{"id": "c2", "path": "b.go", "side": "LEFT", "line": 9, "start_line": 7, "start_side": "LEFT", "body": "Keep these."},
		))
		if a.status != http.StatusCreated {
			t.Fatalf("POST reviews = %d %s, want 201", a.status, a.body)
		}
		pr, _ := s.gh.Pull(api.ID, 2)
		if len(pr.Reviews) != 1 || pr.Reviews[0].State != fakegithub.ReviewChangesRequested || len(pr.ReviewComments) != 2 {
			t.Fatalf("on GitHub: reviews %+v, comments %+v, want one review asking for changes with two comments", pr.Reviews, pr.ReviewComments)
		}
		if c := pr.ReviewComments[1]; c.Path != "b.go" || c.Side != "LEFT" || c.Line != 9 || c.StartLine != 7 || c.Author.Login != "bob" {
			t.Errorf("the second comment on GitHub = %+v, want b.go LEFT 7 to 9 by bob", c)
		}
		if writes := s.gh.Written(); len(writes) != 2 {
			t.Errorf("GitHub took %d writes so far, want 2: a review and its comments are one request", len(writes))
		}
		if row := s.audit(); row.Action != service.ActionRequestChanges || row.Outcome != store.AuditDone || row.Detail["comments"] != float64(2) {
			t.Errorf("the audit row = %+v, want changes requested with two comments", row)
		}
	})

	t.Run("a comment-only review, and a comment on the conversation", func(t *testing.T) {
		a := s.call(http.MethodPost, pullPath(3)+"/reviews", bobs, review(3, "COMMENT", "",
			map[string]any{"id": "c1", "path": "a.go", "side": "RIGHT", "line": 1, "body": "Nit."}))
		if a.status != http.StatusCreated {
			t.Fatalf("POST reviews = %d %s, want 201", a.status, a.body)
		}
		pr, _ := s.gh.Pull(api.ID, 3)
		if len(pr.Reviews) != 1 || pr.Reviews[0].State != fakegithub.ReviewCommented || pr.Reviews[0].Body != footer(3) {
			t.Errorf("the review on GitHub = %+v, want a comment whose body is the footer", pr.Reviews)
		}
		a = s.call(http.MethodPost, pullPath(3)+"/conversation", bobs, map[string]string{"body": "Thanks for this."})
		if a.status != http.StatusCreated {
			t.Fatalf("POST conversation = %d %s, want 201", a.status, a.body)
		}
		pr, _ = s.gh.Pull(api.ID, 3)
		if len(pr.Comments) != 1 || pr.Comments[0].Author.Login != "bob" || pr.Comments[0].Body != "Thanks for this." {
			t.Errorf("the conversation on GitHub = %+v, want bob's comment as he wrote it", pr.Comments)
		}
		if row := s.audit(); row.Action != service.ActionComment || row.Outcome != store.AuditDone {
			t.Errorf("the audit row = %+v, want a comment that was made", row)
		}
	})

	t.Run("an approval after the head moved is refused, and says what changed", func(t *testing.T) {
		before, writes := s.audited(), len(s.gh.Written())
		// lore's store has not heard yet: only GitHub knows.
		moved := headOf(900)
		s.gh.UpdatePull(api.ID, 4, func(pr *fakegithub.PR) { pr.HeadSHA = moved })
		a := s.call(http.MethodPost, pullPath(4)+"/reviews", bobs, review(4, "APPROVE", ""))
		p := problemOf(t, a)
		if a.status != http.StatusConflict || p.Code != "head_moved" || p.HeadSha == nil || *p.HeadSha != moved ||
			p.ChangesUrl == nil || !strings.HasSuffix(*p.ChangesUrl, "/acme/api/pull/4/files/"+headOf(4)+".."+moved) {
			t.Fatalf("POST reviews = %d %s, want 409 head_moved with the new head and what changed", a.status, a.body)
		}
		if got := len(s.gh.Written()); got != writes {
			t.Errorf("GitHub took %d writes for an approval lore refused", got-writes)
		}
		if row := s.audit(); s.audited() != before+1 || row.Outcome != store.AuditRefused || row.Number != 4 ||
			!strings.Contains(row.Error, "head moved") {
			t.Errorf("the audit row = %+v, want the refusal recorded", row)
		}
		// A comment on what they did read is still theirs to make.
		// A comment on what they did read is not lore's to refuse: it
		// goes to GitHub, which here knows no commit but the head.
		a = s.call(http.MethodPost, pullPath(4)+"/reviews", bobs, review(4, "COMMENT", "Read up to here."))
		if p := problemOf(t, a); p.Code != "github_refused" {
			t.Errorf("a comment at the old head = %d %s, want it sent to GitHub and GitHub's answer passed on", a.status, a.body)
		}
	})

	t.Run("GitHub's refusal is passed on as GitHub's", func(t *testing.T) {
		const why = "Resource protected by organization SAML enforcement."
		s.gh.RefuseWrites("bob", why)
		defer s.gh.RefuseWrites("bob", "")
		a := s.call(http.MethodPost, pullPath(5)+"/reviews", bobs, review(5, "APPROVE", ""))
		p := problemOf(t, a)
		if a.status != http.StatusForbidden || p.Code != "github_refused" || p.Detail == nil || *p.Detail != why {
			t.Fatalf("POST reviews = %d %s, want 403 github_refused with GitHub's message", a.status, a.body)
		}
		if row := s.audit(); row.Outcome != store.AuditRefused || row.GitHubStatus != http.StatusForbidden || row.Error != why {
			t.Errorf("the audit row = %+v, want GitHub's 403 and its message", row)
		}
		// alice wrote #5: GitHub will not have her approve it.
		alices := s.signIn("alice")
		a = s.call(http.MethodPost, pullPath(5)+"/reviews", alices, review(5, "APPROVE", ""))
		if p := problemOf(t, a); a.status != http.StatusUnprocessableEntity || p.Code != "github_refused" ||
			p.Detail == nil || !strings.Contains(*p.Detail, fakegithub.OwnPullApprove) {
			t.Errorf("approving your own = %d %s, want GitHub's 422 in its words", a.status, a.body)
		}
	})

	t.Run("GitHub asking for a pause does not fail the review", func(t *testing.T) {
		s.gh.SetSecondaryLimit(fakegithub.SecondaryWrites, 1, 7*time.Second)
		a := s.call(http.MethodPost, pullPath(6)+"/reviews", bobs, review(6, "APPROVE", ""))
		if a.status != http.StatusCreated {
			t.Fatalf("POST reviews = %d %s, want 201 after the pause", a.status, a.body)
		}
		if _, pauses := s.acted.seen(); len(pauses) != 1 || pauses[0] != 7*time.Second {
			t.Errorf("the request paused %v, want once for the 7s GitHub asked for", pauses)
		}
		if row := s.audit(); row.Outcome != store.AuditDone || row.Detail["pauses"] != float64(1) {
			t.Errorf("the audit row = %+v, want it done after one pause", row)
		}
		// A wait longer than a request can sit out is the person's to make.
		s.gh.SetSecondaryLimit(fakegithub.SecondaryWrites, 1, time.Hour)
		a = s.call(http.MethodPost, pullPath(7)+"/reviews", bobs, review(7, "APPROVE", ""))
		if p := problemOf(t, a); a.status != http.StatusTooManyRequests || p.Code != "rate_limited" {
			t.Errorf("POST reviews under an hour's limit = %d %s, want 429", a.status, a.body)
		}
		if row := s.audit(); row.Outcome != store.AuditFailed {
			t.Errorf("the audit row = %+v, want it failed", row)
		}
	})

	t.Run("what lore will not send is refused and recorded", func(t *testing.T) {
		before, writes := s.audited(), len(s.gh.Written())
		for name, body := range map[string]map[string]any{
			"changes with no summary": review(7, "REQUEST_CHANGES", " "),
			"a comment with nothing":  review(7, "COMMENT", ""),
			"an event that is none":   review(7, "MERGE", ""),
		} {
			if a := s.call(http.MethodPost, pullPath(7)+"/reviews", bobs, body); a.status != http.StatusBadRequest {
				t.Errorf("%s = %d %s, want 400", name, a.status, a.body)
			}
		}
		// A pull request bob cannot see answers as one that is not there.
		if a := s.call(http.MethodPost, "/repos/acme/vault/pulls/1/reviews", bobs, review(1, "APPROVE", "")); a.status != http.StatusNotFound {
			t.Errorf("a review of a pull request bob cannot see = %d, want 404", a.status)
		}
		if got := s.audited() - before; got != 4 {
			t.Errorf("%d audit rows for four refused attempts, want 4", got)
		}
		if row := s.audit(); row.Outcome != store.AuditRefused || row.RepoID != 0 || row.Detail["repo"] != "vault" {
			t.Errorf("the audit row for the unseen pull request = %+v, want it refused with no thread", row)
		}
		if got := len(s.gh.Written()); got != writes {
			t.Errorf("GitHub took %d writes for attempts lore refused", got-writes)
		}
	})

	t.Run("with actions off nothing reaches GitHub", func(t *testing.T) {
		off := service.NewReview(&service.ReviewOptions{
			Reader: s.reader, State: store.NewReviews(s.apiPool), Tokens: s.source, Now: s.now, Actions: s.actions(false),
		})
		person, err := s.auth.Resolve(t.Context(), bobs)
		if err != nil {
			t.Fatal(err)
		}
		ref := service.PullRef{Owner: "acme", Repo: "api", Number: 7}
		before, writes := s.audited(), len(s.gh.Writes())
		_, err = off.SubmitReview(t.Context(), person, ref, &service.ReviewInput{HeadSHA: headOf(7), Event: "APPROVE"})
		if !errors.Is(err, service.ErrActionsOff) {
			t.Errorf("SubmitReview() with actions off error = %v, want ErrActionsOff", err)
		}
		if _, err := off.Comment(t.Context(), person, ref, "hello", ""); !errors.Is(err, service.ErrActionsOff) {
			t.Errorf("Comment() with actions off error = %v, want ErrActionsOff", err)
		}
		if got := len(s.gh.Writes()); got != writes {
			t.Errorf("GitHub was sent %d writes with actions off", got-writes)
		}
		if row := s.audit(); s.audited() != before+2 || row.Outcome != store.AuditRefused {
			t.Errorf("the audit log after two refused attempts = %d new rows, last %+v", s.audited()-before, row)
		}
		pull, err := off.Pull(t.Context(), person, ref)
		if err != nil || pull.CanAct || pull.CanPush {
			t.Errorf("Pull() with actions off = %+v, %v, want no actions offered, and bob cannot push", pull, err)
		}
	})

	// Last: it signs bob out.
	t.Run("someone who revoked the App mid-review is signed out, and nothing is sent", func(t *testing.T) {
		writes := len(s.gh.Written())
		s.gh.RevokeAuthorization("bob")
		a := s.call(http.MethodPost, pullPath(8)+"/reviews", bobs, review(8, "COMMENT", "One more thing."))
		if a.status != http.StatusUnauthorized {
			t.Fatalf("POST reviews after revoking = %d %s, want 401", a.status, a.body)
		}
		if got := len(s.gh.Written()); got != writes {
			t.Errorf("GitHub took %d writes from a revoked token", got-writes)
		}
		if row := s.audit(); row.Outcome != store.AuditFailed || row.Number != 8 || row.Action != service.ActionReviewComment {
			t.Errorf("the audit row = %+v, want the attempt on #8 recorded as failed", row)
		}
		if _, status := s.me(bobs); status != http.StatusUnauthorized {
			t.Errorf("GET /me after revoking = %d, want 401", status)
		}
	})

	if secret, leaked := containsAny(s.logs.String(), s.secrets()); leaked {
		t.Errorf("the logs hold a secret: %.12s…", secret)
	}
}

// TestActionIsReadAtOnce: when the api role says someone acted, the
// worker reads the thread and records what it finds as the action's,
// with no webhook.
func TestActionIsReadAtOnce(t *testing.T) {
	s := start(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	s.install(fakegithub.PR{
		RepoID: api.ID, Number: 1, Title: "Change", Author: alice, BaseRef: "main", BaseSHA: "b", HeadRef: "h", HeadSHA: "head",
		Mergeable: fakegithub.MergeableYes, RequestedUsers: []fakegithub.User{bob}, CreatedAt: at, UpdatedAt: at, HeadCommittedAt: at,
	})
	if got := s.count(`SELECT count(*) FROM review_requests WHERE repo_id = $1 AND number = 1`, api.ID); got != 1 {
		t.Fatalf("review requests after the backfill = %d, want bob's", got)
	}

	// bob approves on GitHub, as lore's api role would have had him do.
	now := time.Now().Truncate(time.Second)
	s.gh.UpdatePull(api.ID, 1, func(pr *fakegithub.PR) {
		pr.RequestedUsers = nil
		pr.Reviews = []fakegithub.Review{{ID: 77, Author: bob, State: fakegithub.ReviewApproved, CommitSHA: "head", SubmittedAt: now}}
		pr.UpdatedAt = now
	})
	s.eventually("the backfill's syncs to settle", func() bool { return s.settled(api.ID, 1) })
	starter := &dispatch.Starter{Client: s.tc, TaskQueue: s.queue, Debounce: time.Hour}
	ref := store.ThreadRef{InstallationID: installation.ID, RepoID: api.ID, Owner: account, Repo: api.Name, Number: 1}
	if err := starter.Acted(t.Context(), ref); err != nil {
		t.Fatalf("Acted() error = %v", err)
	}

	// The debounce is an hour: only a hint that skips it gets here.
	s.eventually("the action to be recorded", func() bool {
		return s.count(`SELECT count(*) FROM events WHERE source = 'action'`) > 0
	})
	if got := s.count(`SELECT count(*) FROM review_requests WHERE repo_id = $1 AND number = 1`, api.ID); got != 0 {
		t.Errorf("review requests after the action = %d, want none: bob has reviewed", got)
	}
	if got := s.count(
		`SELECT count(*) FROM entries WHERE repo_id = $1 AND number = 1 AND kind = 'review' AND author_login = 'bob'`,
		api.ID,
	); got != 1 {
		t.Errorf("bob's reviews in the store = %d, want 1", got)
	}
}
