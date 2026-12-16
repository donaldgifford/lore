//go:build integration

package e2e_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
	"github.com/donaldgifford/lore/test/fakegithub"
)

// asPerson is a principal for a person, seeing a set read beforehand.
type asPerson struct {
	user fakegithub.User
	set  store.RepoSet
}

func (p *asPerson) Login() string         { return p.user.Login }
func (*asPerson) Admin() bool             { return false }
func (p *asPerson) UserID() (int64, bool) { return p.user.ID, true }
func (p *asPerson) AllowedRepos(context.Context) (store.RepoSet, error) {
	return p.set, nil
}

// TestNeedsReviewMatchesGitHub: for the same pull requests, lore's
// "needs my review" is GitHub's `is:open review-requested:@me`, the list
// people already trust, less what they have reviewed at its current
// head.
func TestNeedsReviewMatchesGitHub(t *testing.T) {
	s := start(t)
	now := time.Now()
	reviewers := fakegithub.Team{ID: 70, Org: account, Slug: "reviewers", Name: "Reviewers", Members: []fakegithub.User{bob, alice}}
	others := fakegithub.Team{ID: 71, Org: account, Slug: "others", Name: "Others", Members: []fakegithub.User{alice}}
	s.gh.SetTeams(reviewers, others)

	pr := func(number int, change func(*fakegithub.PR)) fakegithub.PR {
		at := now.Add(-time.Duration(number) * time.Hour).Truncate(time.Second)
		p := fakegithub.PR{
			RepoID: api.ID, Number: number, Title: "Change", Author: alice,
			BaseRef: "main", BaseSHA: "b", HeadRef: "h", HeadSHA: "head", Mergeable: fakegithub.MergeableYes,
			CreatedAt: at, UpdatedAt: at, HeadCommittedAt: at,
		}
		change(&p)
		return p
	}
	asked := func(p *fakegithub.PR) { p.RequestedUsers = []fakegithub.User{bob} }
	s.install(
		pr(1, asked),
		pr(2, func(p *fakegithub.PR) { p.RequestedTeams = []fakegithub.Team{reviewers} }),
		pr(3, func(p *fakegithub.PR) { p.RequestedTeams = []fakegithub.Team{others} }),
		pr(4, func(p *fakegithub.PR) { p.RequestedUsers = []fakegithub.User{alice} }),
		pr(5, func(p *fakegithub.PR) { asked(p); p.State, p.ClosedAt = fakegithub.StateClosed, &now }),
		pr(6, func(p *fakegithub.PR) { asked(p); p.Draft = true }),
		pr(7, func(*fakegithub.PR) {}),
		pr(8, func(p *fakegithub.PR) { asked(p); p.RequestedTeams = []fakegithub.Team{reviewers} }),
	)
	// Team membership comes with the repair.
	schedule := s.tc.ScheduleClient().GetHandle(t.Context(), workflows.RepairScheduleID(appName))
	if err := schedule.Trigger(t.Context(), client.ScheduleTriggerOptions{}); err != nil {
		t.Fatalf("trigger the repair schedule: %v", err)
	}
	s.eventually("the team's members", func() bool {
		return s.count(`SELECT count(*) FROM team_members WHERE team_id = $1`, reviewers.ID) == 2 &&
			s.count(`SELECT count(*) FROM threads WHERE repo_id = $1`, api.ID) == 8
	})

	if _, err := s.db.Exec(
		t.Context(),
		`INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES ($1, $2, true)`,
		bob.ID,
		api.ID,
	); err != nil {
		t.Fatalf("insert access: %v", err)
	}
	if _, err := s.db.Exec(t.Context(), `INSERT INTO user_access (user_id, refreshed_at) VALUES ($1, now())`, bob.ID); err != nil {
		t.Fatalf("insert access: %v", err)
	}
	reader := store.NewReader(s.db)
	set, err := reader.RepoSet(t.Context(), bob.ID, now.Add(-time.Hour))
	if err != nil || !set.Contains(api.ID) {
		t.Fatalf("RepoSet(bob) = %v, %v: want it to hold acme/api", set, err)
	}
	inbox := service.NewInbox(reader, nil)

	needsReview := func() []fakegithub.PullRef {
		t.Helper()
		page, err := inbox.View(t.Context(), &asPerson{user: bob, set: set}, store.ViewNeedsReview, service.Filter{}, "", 100)
		if err != nil {
			t.Fatalf("View(needs-review) error = %v", err)
		}
		out := make([]fakegithub.PullRef, 0, len(page.Rows))
		for i := range page.Rows {
			out = append(out, fakegithub.PullRef{RepoID: page.Rows[i].RepoID, Number: page.Rows[i].Number})
		}
		slices.SortFunc(out, func(a, b fakegithub.PullRef) int { return a.Number - b.Number })
		return out
	}

	want := s.gh.ReviewRequested(bob.Login)
	if len(want) != 3 {
		t.Fatalf("GitHub lists %v for bob, want #1, #2 and #8: the fixture is wrong", want)
	}
	if got := needsReview(); !slices.Equal(got, want) {
		t.Errorf("needs-review = %v, GitHub's review-requested:@me = %v", got, want)
	}
}

// seedInbox puts pull requests in a repository that land in every view
// of who's inbox, and one that asks alice for review. Every title and
// label carries marker, and so do the diff GitHub serves for the first
// and a review comment on it.
func (s *signInStack) seedInbox(repo *fakegithub.Repo, who fakegithub.User, marker string) {
	s.t.Helper()
	person := store.User{ID: who.ID, Login: who.Login, Type: "User"}
	author := store.User{ID: alice.ID, Login: alice.Login, Type: "User"}
	team := store.Team{ID: repo.ID*10 + 1, OwnerID: repo.OwnerID, Slug: marker + "-team", Name: marker}
	moved := s.now().Add(-3 * time.Hour)
	old := s.now().Add(-48 * time.Hour)
	number := 0
	pull := func(change func(*store.ThreadSynced)) store.Mutation {
		number++
		m := &store.ThreadSynced{
			Thread: store.Thread{
				RepoID: repo.ID, Number: number, Title: fmt.Sprintf("%s change %d", marker, number), State: store.StateOpen,
				Author: &author, BaseRef: "main", BaseSHA: "b", HeadRef: marker + "-branch", HeadSHA: fmt.Sprintf("%s-head-%d", marker, number),
				CreatedAt: old, UpdatedAt: moved.Add(time.Duration(number) * time.Minute), HeadChangedAt: &moved,
			},
			Mergeable: "MERGEABLE", ReviewDecision: "REVIEW_REQUIRED", ChecksState: "SUCCESS",
			Labels: []store.Label{{Name: marker + "-label", Color: "ff0000"}},
			Files:  []store.File{{Path: marker + "/" + marker + ".go", Status: "modified", Additions: 1}},
		}
		change(m)
		return m
	}
	mine := func(change func(*store.ThreadSynced)) store.Mutation {
		return pull(func(m *store.ThreadSynced) {
			m.Author = &person
			change(m)
		})
	}
	ask := func(r ...store.ReviewRequest) func(*store.ThreadSynced) {
		return func(m *store.ThreadSynced) { m.ReviewRequests = r }
	}
	direct := store.ReviewRequest{Kind: store.ReviewerUser, ID: who.ID, Name: who.Login}
	mutations := []store.Mutation{
		&store.TeamMembersSet{Team: team, Members: []store.User{person}},
		pull(ask(direct)), // 1: needs-review
		pull(ask(store.ReviewRequest{Kind: store.ReviewerTeam, ID: team.ID, Name: team.Slug})), // 2: needs-review, by team
		pull(func(*store.ThreadSynced) {}), // 3: changed-since, with the review below
		&store.EntryUpserted{Entry: store.Entry{
			Kind: store.EntryReview, ID: repo.ID*100 + 3, RepoID: repo.ID, Number: 3, Author: &person,
			Body: marker + " review", State: "APPROVED", CommitSHA: "older", CreatedAt: old, UpdatedAt: old,
		}},
		mine(func(m *store.ThreadSynced) { m.ReviewDecision = "CHANGES_REQUESTED" }),              // 4: mine-attention
		mine(ask(store.ReviewRequest{Kind: store.ReviewerUser, ID: alice.ID, Name: alice.Login})), // 5: mine-waiting; alice's needs-review
		mine(func(m *store.ThreadSynced) { m.ReviewDecision = "APPROVED" }),                       // 6: mine-ready
		mine(func(m *store.ThreadSynced) { m.Draft = true }),                                      // 7: mine-drafts
		pull(func(m *store.ThreadSynced) { // 8: done
			m.State, m.MergedAt, m.ClosedAt, m.MergedBy = store.StateMerged, &moved, &moved, &person
		}),
	}
	line := 1
	mutations = append(mutations, &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryReviewComment, ID: repo.ID*100 + 1, RepoID: repo.ID, Number: 1, Author: &author,
		Body: marker + " comment", CommitSHA: marker + "-head-1", Path: marker + ".go", Side: "RIGHT",
		Line: &line, OriginalLine: &line, DiffHunk: "@@ -1 +1 @@\n+" + marker, CreatedAt: old, UpdatedAt: old,
	}})
	s.gh.PutPull(fakegithub.PR{RepoID: repo.ID, Number: 1, Files: []fakegithub.File{{
		Path: marker + ".go", Status: "MODIFIED", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-old\n+" + marker,
	}}})
	for i, m := range mutations {
		_, err := s.writer.AppendAndApply(s.t.Context(), store.Event{
			Key: fmt.Sprintf("seed:inbox:%d:%d", repo.ID, i), Source: store.SourceSync, InstallationID: installation.ID,
			ObservedAt: s.now(), Mutation: m,
		})
		if err != nil {
			s.t.Fatalf("seed the inbox of %s in %s: %v", who.Login, repo.Name, err)
		}
	}
}
