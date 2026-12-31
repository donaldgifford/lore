//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// TestViewerReview holds what a person is told of their own review: the
// verdict that stands, on the commit it was given, and no one else's.
func TestViewerReview(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	for n := 1; n <= 6; n++ {
		e.appendAll(t, inboxPull(publicRepoID, n, 2, nil))
	}
	e.appendAll(t, inboxPull(privateRepoID, 1, 2, nil))
	aliceApproved := event("review:alice", 3, &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryReview, ID: 800, RepoID: publicRepoID, Number: 1, Author: &alice,
		State: store.ReviewApproved, CommitSHA: "head1", CreatedAt: at(3), UpdatedAt: at(3),
	}})
	e.appendAll(t,
		// 1: someone else's approval is not bob's.
		aliceApproved,
		// 2: approved, at the head.
		bobReviewed(810, publicRepoID, 2, store.ReviewApproved, "head1", 3),
		// 3: approved, then a comment-only review: the approval stands.
		bobReviewed(820, publicRepoID, 3, store.ReviewApproved, "head0", 3),
		bobReviewed(821, publicRepoID, 3, store.ReviewCommented, "head1", 4),
		// 4: approved, then asked for changes.
		bobReviewed(830, publicRepoID, 4, store.ReviewApproved, "head0", 3),
		bobReviewed(831, publicRepoID, 4, store.ReviewChangesRequested, "head1", 4),
		// 5: commented, approved, and the approval dismissed.
		bobReviewed(840, publicRepoID, 5, store.ReviewCommented, "head1", 3),
		bobReviewed(841, publicRepoID, 5, store.ReviewApproved, "head1", 4),
		event("review:dismissed", 5, &store.EntryUpserted{Entry: store.Entry{
			Kind: store.EntryReview, ID: 841, RepoID: publicRepoID, Number: 5, Author: &bob,
			State: store.ReviewDismissed, CommitSHA: "head1", CreatedAt: at(4), UpdatedAt: at(5),
		}}),
		// 6: a comment-only review and nothing else.
		bobReviewed(850, publicRepoID, 6, store.ReviewCommented, "head1", 3),
		// The private repository: approved, and bob may not see it.
		bobReviewed(860, privateRepoID, 1, store.ReviewApproved, "head1", 3),
	)
	public, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if public.Len() != 1 {
		t.Fatalf("bob's set holds %d repositories, want the public one", public.Len())
	}

	for _, tc := range []struct {
		name   string
		repoID int64
		number int
		want   *store.ViewerReview
	}{
		{"someone else's approval", publicRepoID, 1, nil},
		{"an approval", publicRepoID, 2, &store.ViewerReview{State: store.ReviewApproved, CommitSHA: "head1", SubmittedAt: at(3)}},
		{"a comment after an approval", publicRepoID, 3, &store.ViewerReview{State: store.ReviewApproved, CommitSHA: "head0", SubmittedAt: at(3)}},
		{"changes requested after an approval", publicRepoID, 4, &store.ViewerReview{State: store.ReviewChangesRequested, CommitSHA: "head1", SubmittedAt: at(4)}},
		{"a dismissed approval", publicRepoID, 5, nil},
		{"a comment-only review", publicRepoID, 6, &store.ViewerReview{State: store.ReviewCommented, CommitSHA: "head1", SubmittedAt: at(3)}},
		{"a repository outside the set", privateRepoID, 1, nil},
		{"no such pull request", publicRepoID, 99, nil},
	} {
		got, err := e.reader.ViewerReview(ctx, public, bob.ID, tc.repoID, tc.number)
		if err != nil {
			t.Errorf("%s: ViewerReview() error = %v", tc.name, err)
			continue
		}
		switch {
		case got == nil && tc.want == nil:
		case got == nil || tc.want == nil,
			got.State != tc.want.State, got.CommitSHA != tc.want.CommitSHA, !got.SubmittedAt.Equal(tc.want.SubmittedAt):
			t.Errorf("%s: ViewerReview() = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
