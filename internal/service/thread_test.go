package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// threadAt is minutes after a fixed time.
func threadAt(m int) time.Time { return time.Date(2026, 3, 1, 12, m, 0, 0, time.UTC) }

// conversations is a ThreadReader holding one thread, acme/api#7.
type conversations struct {
	header   store.ThreadHeader
	written  []store.ConversationEntry
	timeline []store.TimelineItem
}

func (c *conversations) ThreadByName(_ context.Context, _ store.RepoSet, owner, repo string, number int) (store.ThreadHeader, error) {
	if owner != "acme" || repo != "api" || number != 7 {
		return store.ThreadHeader{}, store.ErrNotFound
	}
	return c.header, nil
}

func (c *conversations) Conversation(context.Context, store.RepoSet, int64, int) ([]store.ConversationEntry, []store.TimelineItem, error) {
	return c.written, c.timeline, nil
}

func written(kind string, id int64, m int, review int64) store.ConversationEntry {
	return store.ConversationEntry{Kind: kind, State: "COMMENTED", ReviewComment: store.ReviewComment{
		ID: id, AuthorLogin: "bob", Body: fmt.Sprintf("%s %d", kind, id), ReviewID: review, CreatedAt: threadAt(m),
	}}
}

func mixed() *conversations {
	merged := threadAt(50)
	return &conversations{
		header: store.ThreadHeader{
			RepoID: 1, Owner: "acme", Repo: "api", Number: 7, Kind: store.ThreadPull, State: store.StateMerged,
			AuthorLogin: "alice", CreatedAt: threadAt(0), MergedAt: &merged, ClosedAt: &merged,
		},
		written: []store.ConversationEntry{
			written(store.EntryComment, 1, 10, 0),
			written(store.EntryReview, 2, 20, 0),
			written(store.EntryReviewComment, 3, 19, 2), // under review 2, made while it was pending
			written(store.EntryReviewComment, 4, 21, 2),
			written(store.EntryReviewComment, 5, 30, 99), // its review is not held
			written(store.EntryComment, 6, 40, 0),
		},
		timeline: []store.TimelineItem{
			{EventID: 9, Seq: 0, Kind: "opened", ActorLogin: "alice", OccurredAt: threadAt(0)},
			{EventID: 10, Seq: 0, Kind: "labeled", ActorLogin: "alice", Subject: "bug", OccurredAt: threadAt(15)},
			{EventID: 11, Seq: 0, Kind: "edited", ActorLogin: "alice", OccurredAt: threadAt(16)},
			// Two things at one time keep one order.
			{EventID: 12, Seq: 0, Kind: "head_changed", ActorLogin: "alice", Subject: "abc", OccurredAt: threadAt(40)},
		},
	}
}

func ids(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for i := range entries {
		out = append(out, entries[i].ID)
	}
	return out
}

func TestConversationOrder(t *testing.T) {
	threads := NewThreads(&ThreadsOptions{Reader: mixed(), BodiesStored: true})
	page, err := threads.Entries(t.Context(), &principal{person: true}, PullRef{Owner: "acme", Repo: "api", Number: 7}, EntriesQuery{})
	if err != nil {
		t.Fatalf("Entries() = %v", err)
	}
	want := []string{
		"opened", "comment-1", "event-10-0", "review-2", "review_comment-5",
		"comment-6", "event-12-0", "merged",
	}
	if got := ids(page.Entries); !slices.Equal(got, want) {
		t.Errorf("Entries() = %v, want %v", got, want)
	}
	if page.Next != "" || page.Previous != "" {
		t.Errorf("one page has tokens %q and %q, want none", page.Next, page.Previous)
	}
	review := page.Entries[3]
	if len(review.Comments) != 2 || review.Comments[0].ID != 3 || review.Comments[1].ID != 4 {
		t.Errorf("review-2 comments = %+v, want 3 and 4", review.Comments)
	}
	if opened := page.Entries[0]; opened.AuthorLogin != "alice" || opened.Event != EventOpened {
		t.Errorf("opened = %+v, want alice's opening", opened)
	}
	// Merged before lore was listening: when, but not who.
	if merged := page.Entries[len(page.Entries)-1]; merged.AuthorLogin != "" || !merged.At.Equal(threadAt(50)) {
		t.Errorf("merged = %+v, want the merge time and no actor", merged)
	}
}

func TestConversationPaging(t *testing.T) {
	threads := NewThreads(&ThreadsOptions{Reader: mixed()})
	ref := PullRef{Owner: "acme", Repo: "api", Number: 7}
	p := &principal{person: true}
	all := []string{
		"opened", "comment-1", "event-10-0", "review-2", "review_comment-5",
		"comment-6", "event-12-0", "merged",
	}

	// Forward three at a time reads everything once.
	var got []string
	q := EntriesQuery{Limit: 3}
	for range 10 {
		page, err := threads.Entries(t.Context(), p, ref, q)
		if err != nil {
			t.Fatalf("Entries(%+v) = %v", q, err)
		}
		got = append(got, ids(page.Entries)...)
		if page.Next == "" {
			break
		}
		q = EntriesQuery{PageToken: page.Next, Limit: 3}
	}
	if !slices.Equal(got, all) {
		t.Errorf("forward = %v, want %v", got, all)
	}

	// From the middle: the page starts at the entry, and reads back to
	// the start in pages.
	page, err := threads.Entries(t.Context(), p, ref, EntriesQuery{At: "review_comment-5", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(page.Entries); !slices.Equal(got, []string{"review_comment-5", "comment-6"}) || page.Next == "" || page.Previous == "" {
		t.Fatalf("at review_comment-5 = %v (next %q, previous %q), want it and comment-6 with both tokens", got, page.Next, page.Previous)
	}
	back := page.Previous
	var before []string
	for back != "" {
		prev, err := threads.Entries(t.Context(), p, ref, EntriesQuery{PageToken: back, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		before = append(ids(prev.Entries), before...)
		back = prev.Previous
	}
	if !slices.Equal(before, all[:4]) {
		t.Errorf("backward from review_comment-5 = %v, want %v", before, all[:4])
	}

	// An entry the thread does not have starts at the beginning.
	page, err = threads.Entries(t.Context(), p, ref, EntriesQuery{At: "comment-404", Limit: 2})
	if err != nil || page.Entries[0].ID != "opened" || page.Previous != "" {
		t.Errorf("at an unknown entry = %v, %v; want the first page", ids(page.Entries), err)
	}

	for _, q := range []EntriesQuery{{PageToken: "not-a-token"}, {Limit: MaxEntryLimit + 1}} {
		if _, err := threads.Entries(t.Context(), p, ref, q); !errors.Is(err, ErrInvalid) {
			t.Errorf("Entries(%+v) = %v, want ErrInvalid", q, err)
		}
	}
}

func TestIssueThread(t *testing.T) {
	closed := threadAt(30)
	c := &conversations{header: store.ThreadHeader{
		RepoID: 1, Owner: "acme", Repo: "api", Number: 7, Kind: store.ThreadIssue, State: store.StateClosed,
		StateReason: "not_planned", AuthorLogin: "alice", CreatedAt: threadAt(0), ClosedAt: &closed,
	}, timeline: []store.TimelineItem{
		{EventID: 3, Kind: "closed", ActorLogin: "bob", OccurredAt: closed},
	}}
	threads := NewThreads(&ThreadsOptions{Reader: c, WebBase: "https://github.example/"})
	ref := PullRef{Owner: "acme", Repo: "api", Number: 7}
	p := &principal{person: true}

	th, err := threads.Thread(t.Context(), p, ref)
	if err != nil {
		t.Fatalf("Thread() = %v", err)
	}
	if th.URL != "https://github.example/acme/api/issues/7" || th.BodiesStored {
		t.Errorf("Thread() = url %q, bodies stored %t; want the issue's page and no bodies", th.URL, th.BodiesStored)
	}
	page, err := threads.Entries(t.Context(), p, ref, EntriesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	// The timeline knows who closed it: no second close from the thread.
	if got := ids(page.Entries); !slices.Equal(got, []string{"opened", "event-3-0"}) || page.Entries[1].AuthorLogin != "bob" {
		t.Errorf("Entries() = %v, want the opening and bob's close", got)
	}

	if _, err := threads.Thread(t.Context(), p, PullRef{Owner: "acme", Repo: "api", Number: 8}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Thread(missing) = %v, want ErrNotFound", err)
	}
	hidden := PullRef{Owner: "acme", Repo: "vault", Number: 7}
	if _, err := threads.Entries(t.Context(), p, hidden, EntriesQuery{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Entries(hidden) = %v, want ErrNotFound", err)
	}
}
