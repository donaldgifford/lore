//go:build integration

package store_test

import (
	"testing"

	"github.com/donaldgifford/lore/internal/store"
)

// issue is issue number in repoID as it was at updated minutes.
func issue(repoID int64, number, updated int) *store.ThreadSynced {
	return &store.ThreadSynced{
		Thread: store.Thread{
			RepoID: repoID, Number: number, ThreadKind: store.ThreadIssue,
			NodeID: "I_1", Title: "It breaks", Body: "steps", State: store.StateOpen, Author: &alice,
			CreatedAt: at(1), UpdatedAt: at(updated),
		},
		CommentsCount: 1,
		Labels:        []store.Label{{Name: "bug", Color: "d73a4a"}},
		Assignees:     []store.User{bob},
	}
}

func TestIssueIsAThreadWithoutAPull(t *testing.T) {
	e := newEnv(t)
	events := append(setup(),
		event("issue:1", 10, issue(publicRepoID, 8, 10)),
		// Recorded before threads had a kind: a pull request.
		event("pull:1", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")),
		event("issue:hint", 11, &store.ThreadHinted{Thread: func() store.Thread {
			th := issue(publicRepoID, 8, 11).Thread
			th.State, th.ClosedAt = store.StateClosed, atp(11)
			return th
		}()}),
	)
	for i, got := range e.appendAll(t, events...) {
		if got != store.OutcomeApplied {
			t.Errorf("AppendAndApply(%s) = %s, want %s", events[i].Key, got, store.OutcomeApplied)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM threads WHERE number = 8 AND kind = 'issue' AND state = 'closed' AND comments_count = 1`: 1,
		`SELECT count(*) FROM threads WHERE number = 7 AND kind = 'pull'`:                                              1,
		`SELECT count(*) FROM pulls WHERE number = 8`:                                                                  0,
		`SELECT count(*) FROM thread_labels WHERE number = 8`:                                                          1,
		`SELECT count(*) FROM assignees WHERE number = 8`:                                                              1,
		`SELECT count(*) FROM review_requests WHERE number = 8`:                                                        0,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}
