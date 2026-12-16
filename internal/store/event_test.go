package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestDecodeMutationRoundTrip(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	count := 3
	labels := []Label{{Name: "bug", Color: "d73a4a"}}
	author := &User{ID: 11, Login: "alice", Type: "User"}
	thread := Thread{
		RepoID: 101, Number: 7, Title: "Change", State: StateOpen, Author: author,
		HeadSHA: "head1", CreatedAt: at, UpdatedAt: at,
	}

	mutations := []Mutation{
		&InstallationUpserted{Installation: Installation{ID: 1, App: "lore", Account: User{ID: 2, Login: "acme"}}},
		&InstallationRemoved{ID: 1},
		&RepoUpserted{Repo: Repo{ID: 101, Name: "widgets", InScope: true}},
		&RepoRemoved{ID: 101},
		&RepoPurged{ID: 101},
		&ThreadSynced{Thread: thread, Labels: labels, Files: []File{{Path: "a.go", Additions: 1}}},
		&ThreadHinted{Thread: thread, CommentsCount: &count, Labels: &labels, Activity: []Activity{{Kind: "opened"}}},
		&EntryUpserted{Entry: Entry{Kind: EntryReview, ID: 900, RepoID: 101, Number: 7, CreatedAt: at, UpdatedAt: at}},
		&ThreadRemoved{RepoID: 101, Number: 7, Reason: "deleted"},
		&EntryDeleted{EntryKind: EntryComment, ID: 901, RepoID: 101, Number: 7},
		&LabelUpserted{RepoID: 101, Label: Label{Name: "defect"}, PreviousName: "bug"},
		&LabelDeleted{RepoID: 101, Name: "bug"},
		&TeamUpserted{Team: Team{ID: 501, Slug: "platform"}},
		&TeamDeleted{ID: 501},
		&TeamMembersSet{Team: Team{ID: 501}, Members: []User{*author}},
		&TeamMemberChanged{Team: Team{ID: 501}, Member: *author, Removed: true},
		&Noted{Event: "issues", Action: "opened", Payload: json.RawMessage(`{"a":1}`)},
	}
	if len(mutations) != len(mutationsByKind()) {
		t.Fatalf("the test covers %d kinds, the store knows %d", len(mutations), len(mutationsByKind()))
	}

	for _, m := range mutations {
		t.Run(string(m.Kind()), func(t *testing.T) {
			payload, err := json.Marshal(m)
			if err != nil {
				t.Fatalf("Marshal() = %v", err)
			}
			got, err := decodeMutation(m.Kind(), payload)
			if err != nil {
				t.Fatalf("decodeMutation(%s) = %v", m.Kind(), err)
			}
			if !reflect.DeepEqual(got, m) {
				t.Errorf("decodeMutation(%s) = %+v, want %+v", m.Kind(), got, m)
			}
		})
	}
}

func mutationsByKind() map[Kind]func() Mutation { return mutations }

func TestDecodeMutationErrors(t *testing.T) {
	if _, err := decodeMutation("thread.exploded", []byte(`{}`)); !errors.Is(err, ErrUnknownKind) {
		t.Errorf("decodeMutation(unknown kind) = %v, want ErrUnknownKind", err)
	}
	if _, err := decodeMutation(KindRepoRemoved, []byte(`{"id":"x"}`)); err == nil {
		t.Error("decodeMutation(bad payload) = nil, want an error")
	}
}

// Two reads of the same state, with the sets in a different order, have
// the same digest. A different state does not.
func TestEncodeDigest(t *testing.T) {
	snapshot := func(checks string, reversed bool) *ThreadSynced {
		m := &ThreadSynced{
			Thread:      Thread{RepoID: 101, Number: 7},
			ChecksState: checks,
			Labels:      []Label{{Name: "a"}, {Name: "b"}},
			ReviewRequests: []ReviewRequest{
				{Kind: ReviewerTeam, ID: 5}, {Kind: ReviewerUser, ID: 9}, {Kind: ReviewerUser, ID: 3},
			},
			Assignees: []User{{ID: 1}, {ID: 2}},
			Files:     []File{{Path: "a.go"}, {Path: "b.go"}},
		}
		if reversed {
			m.Labels[0], m.Labels[1] = m.Labels[1], m.Labels[0]
			m.ReviewRequests[0], m.ReviewRequests[2] = m.ReviewRequests[2], m.ReviewRequests[0]
			m.Assignees[0], m.Assignees[1] = m.Assignees[1], m.Assignees[0]
			m.Files[0], m.Files[1] = m.Files[1], m.Files[0]
		}
		return m
	}
	digest := func(m Mutation) string {
		t.Helper()
		_, d, err := encode(m)
		if err != nil {
			t.Fatalf("encode() = %v", err)
		}
		return d
	}

	base := digest(snapshot("PENDING", false))
	if base == "" {
		t.Fatal("encode(ThreadSynced) has no digest")
	}
	if got := digest(snapshot("PENDING", true)); got != base {
		t.Errorf("encode() of the same state in another order = %s, want %s", got, base)
	}
	if got := digest(snapshot("SUCCESS", false)); got == base {
		t.Error("encode() of a different state has the same digest")
	}
	if got := digest(&ThreadHinted{Thread: Thread{RepoID: 101, Number: 7}}); got != "" {
		t.Errorf("encode(ThreadHinted) digest = %q, want none", got)
	}
}

func TestDeliveryKey(t *testing.T) {
	comment := &EntryUpserted{Entry: Entry{Kind: EntryComment, ID: 901, RepoID: 101, Number: 7}}
	review := &EntryUpserted{Entry: Entry{Kind: EntryReview, ID: 901, RepoID: 101, Number: 7}}
	hint := &ThreadHinted{Thread: Thread{RepoID: 101, Number: 7}}

	keys := map[string]string{
		"comment":          DeliveryKey("guid-1", comment),
		"review":           DeliveryKey("guid-1", review),
		"hint":             DeliveryKey("guid-1", hint),
		"another delivery": DeliveryKey("guid-2", comment),
	}
	seen := make(map[string]string, len(keys))
	for name, key := range keys {
		if other, dup := seen[key]; dup {
			t.Errorf("DeliveryKey() for %s and %s are both %q", name, other, key)
		}
		seen[key] = name
	}
	if got, want := DeliveryKey("guid-1", comment), keys["comment"]; got != want {
		t.Errorf("DeliveryKey() = %q then %q, want it stable", want, got)
	}
}

func TestRepoSet(t *testing.T) {
	var none RepoSet
	if none.Len() != 0 || none.Contains(1) {
		t.Errorf("the zero RepoSet holds %d repositories, want none", none.Len())
	}
	if got := none.allowed(); got == nil {
		t.Error("RepoSet{}.allowed() = nil, want an empty array: nil compares as NULL in SQL")
	}

	set := RepoSet{ids: []int64{3, 7, 11}}
	for id, want := range map[int64]bool{3: true, 7: true, 11: true, 1: false, 8: false, 12: false} {
		if got := set.Contains(id); got != want {
			t.Errorf("Contains(%d) = %t, want %t", id, got, want)
		}
	}
}
