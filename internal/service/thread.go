package service

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/store"
)

// Conversation page sizes.
const (
	DefaultEntryLimit = 50
	MaxEntryLimit     = 100
)

// Entry kinds, as the thread page shows them.
const (
	EntryComment       = "comment"
	EntryReview        = "review"
	EntryReviewComment = "review_comment"
	EntryEvent         = "event"
)

// Events the thread page makes from the thread itself, where the store
// has no timeline row: what happened before lore was listening.
const (
	EventOpened = "opened"
	EventClosed = "closed"
	EventMerged = "merged"
)

// hiddenEvents are timeline rows the page does not show: opened is made
// from the thread, and an edit is not a change of state.
var hiddenEvents = map[string]bool{EventOpened: true, "edited": true}

// ThreadReader is the part of the store the thread page reads.
// *store.Reader implements it.
type ThreadReader interface {
	ThreadByName(ctx context.Context, set store.RepoSet, owner, repo string, number int) (store.ThreadHeader, error)
	Conversation(ctx context.Context, set store.RepoSet, repoID int64, number int) ([]store.ConversationEntry, []store.TimelineItem, error)
}

// ThreadsOptions are what Threads needs.
type ThreadsOptions struct {
	Reader ThreadReader
	// WebBase is the address of GitHub's web pages, https://github.com
	// when empty.
	WebBase string
	// BodiesStored is false when lore keeps no bodies
	// (sync.comment_bodies = false).
	BodiesStored bool
}

// Threads answers the thread page: any issue or pull request, and its
// conversation, read only.
type Threads struct {
	reader  ThreadReader
	webBase string
	bodies  bool
}

// NewThreads returns a Threads.
func NewThreads(opts *ThreadsOptions) *Threads {
	t := &Threads{reader: opts.Reader, webBase: strings.TrimRight(opts.WebBase, "/"), bodies: opts.BodiesStored}
	if t.webBase == "" {
		t.webBase = "https://github.com"
	}
	return t
}

// Thread is a thread's header for one person.
type Thread struct {
	store.ThreadHeader

	// URL is the thread on GitHub.
	URL string
	// BodiesStored is false when lore keeps no bodies: the page links to
	// GitHub instead.
	BodiesStored bool
}

// Thread returns ref's header, or store.ErrNotFound when it does not
// exist or p may not see it.
func (t *Threads) Thread(ctx context.Context, p auth.Principal, ref PullRef) (*Thread, error) {
	_, h, err := t.find(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	return &Thread{ThreadHeader: h, URL: t.url(&h), BodiesStored: t.bodies}, nil
}

func (t *Threads) find(ctx context.Context, p auth.Principal, ref PullRef) (store.RepoSet, store.ThreadHeader, error) {
	set, err := p.AllowedRepos(ctx)
	if err != nil {
		return set, store.ThreadHeader{}, err
	}
	h, err := t.reader.ThreadByName(ctx, set, ref.Owner, ref.Repo, ref.Number)
	return set, h, err
}

func (t *Threads) url(h *store.ThreadHeader) string {
	path := "pull"
	if h.Kind == store.ThreadIssue {
		path = "issues"
	}
	return fmt.Sprintf("%s/%s/%s/%s/%d", t.webBase, h.Owner, h.Repo, path, h.Number)
}

// Entry is one item of a conversation.
type Entry struct {
	// ID is stable within the thread: comment-<id>, review-<id>,
	// review_comment-<id>, event-<event>-<seq>, opened, closed or merged.
	ID   string
	Kind string
	At   time.Time
	// AuthorLogin is empty for an event whose actor is not known.
	AuthorLogin string
	AuthorIsBot bool
	Body        string
	// ReviewState is a review's, as GitHub names it.
	ReviewState string
	// Comments are a review's line comments, oldest first.
	Comments []store.ReviewComment
	// ReviewComment is a line comment whose review the store does not
	// hold.
	ReviewComment *store.ReviewComment
	// Event and Subject are an event's.
	Event   string
	Subject string

	key entryKey
}

// entryKey orders a conversation: by time, the opening first, then by
// id so that the order is the same on every read.
type entryKey struct {
	At   time.Time `json:"a"`
	Rank int       `json:"r"`
	ID   string    `json:"i"`
}

func (k entryKey) compare(o entryKey) int {
	return cmp.Or(k.At.Compare(o.At), cmp.Compare(k.Rank, o.Rank), strings.Compare(k.ID, o.ID))
}

// EntriesQuery says which page of a conversation to read.
type EntriesQuery struct {
	// PageToken is a token an earlier page gave, empty for the first.
	PageToken string
	// At starts the page at this entry, when PageToken is empty.
	At string
	// Limit is the most entries, DefaultEntryLimit when zero.
	Limit int
}

// EntryPage is one page of a conversation.
type EntryPage struct {
	Entries  []Entry
	Next     string
	Previous string
}

// Entries returns a page of ref's conversation, or store.ErrNotFound
// when it does not exist or p may not see it.
func (t *Threads) Entries(ctx context.Context, p auth.Principal, ref PullRef, q EntriesQuery) (*EntryPage, error) {
	limit := cmp.Or(q.Limit, DefaultEntryLimit)
	if limit < 1 || limit > MaxEntryLimit {
		return nil, fmt.Errorf("%w: limit must be 1 to %d", ErrInvalid, MaxEntryLimit)
	}
	set, h, err := t.find(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	written, timeline, err := t.reader.Conversation(ctx, set, h.RepoID, h.Number)
	if err != nil {
		return nil, err
	}
	all := conversation(&h, written, timeline)

	start, end, err := window(all, q, limit)
	if err != nil {
		return nil, err
	}
	page := &EntryPage{Entries: all[start:end]}
	if end < len(all) {
		page.Next = encodeToken(pageToken{Forward: true, Key: all[end-1].key})
	}
	if start > 0 {
		page.Previous = encodeToken(pageToken{Key: all[start].key})
	}
	return page, nil
}

// window is the range of all a query reads.
func window(all []Entry, q EntriesQuery, limit int) (start, end int, err error) {
	switch {
	case q.PageToken != "":
		tok, err := decodeToken(q.PageToken)
		if err != nil {
			return 0, 0, err
		}
		// The first entry after the key, or the first at or after it
		// for a page backwards, which ends there.
		i, _ := slices.BinarySearchFunc(all, tok.Key, func(e Entry, k entryKey) int {
			if c := e.key.compare(k); c != 0 || !tok.Forward {
				return c
			}
			return -1
		})
		if tok.Forward {
			return i, min(i+limit, len(all)), nil
		}
		return max(i-limit, 0), i, nil
	case q.At != "":
		i := slices.IndexFunc(all, func(e Entry) bool { return e.ID == q.At })
		start = max(i, 0)
		return start, min(start+limit, len(all)), nil
	default:
		return 0, min(limit, len(all)), nil
	}
}

// conversation puts a thread's entries and timeline in order. A review
// carries its line comments; the opening, and a close or merge the
// timeline does not hold, come from the thread itself.
func conversation(h *store.ThreadHeader, written []store.ConversationEntry, timeline []store.TimelineItem) []Entry {
	out := make([]Entry, 0, len(written)+len(timeline)+2)
	out = append(out, Entry{
		ID: EventOpened, Kind: EntryEvent, Event: EventOpened, At: h.CreatedAt,
		AuthorLogin: h.AuthorLogin, AuthorIsBot: h.AuthorIsBot,
	})
	out = appendWritten(out, written)
	out = appendEvents(out, h, timeline)

	for i := range out {
		rank := 1
		if out[i].ID == EventOpened {
			rank = 0
		}
		out[i].key = entryKey{At: out[i].At, Rank: rank, ID: out[i].ID}
	}
	slices.SortStableFunc(out, func(a, b Entry) int { return a.key.compare(b.key) })
	return out
}

// appendWritten adds what people wrote: comments, and reviews with their
// line comments under them. A line comment whose review the store does
// not hold stands alone.
func appendWritten(out []Entry, written []store.ConversationEntry) []Entry {
	reviews := make(map[int64]int)
	var lineComments []store.ConversationEntry
	for i := range written {
		w := &written[i]
		switch w.Kind {
		case store.EntryReview:
			reviews[w.ID] = len(out)
			out = append(out, Entry{
				ID: EntryReview + "-" + strconv.FormatInt(w.ID, 10), Kind: EntryReview, At: w.CreatedAt,
				AuthorLogin: w.AuthorLogin, AuthorIsBot: w.AuthorIsBot, Body: w.Body, ReviewState: w.State,
			})
		case store.EntryReviewComment:
			lineComments = append(lineComments, *w)
		default:
			out = append(out, Entry{
				ID: EntryComment + "-" + strconv.FormatInt(w.ID, 10), Kind: EntryComment, At: w.CreatedAt,
				AuthorLogin: w.AuthorLogin, AuthorIsBot: w.AuthorIsBot, Body: w.Body,
			})
		}
	}
	for i := range lineComments {
		c := lineComments[i].ReviewComment
		if at, ok := reviews[c.ReviewID]; ok {
			out[at].Comments = append(out[at].Comments, c)
			continue
		}
		out = append(out, Entry{
			ID: EntryReviewComment + "-" + strconv.FormatInt(c.ID, 10), Kind: EntryReviewComment, At: c.CreatedAt,
			AuthorLogin: c.AuthorLogin, AuthorIsBot: c.AuthorIsBot, Body: c.Body, ReviewComment: &c,
		})
	}
	return out
}

// appendEvents adds the timeline, and a close or merge it does not hold
// from the thread itself.
func appendEvents(out []Entry, h *store.ThreadHeader, timeline []store.TimelineItem) []Entry {
	seen := make(map[string]bool)
	for i := range timeline {
		ev := &timeline[i]
		if hiddenEvents[ev.Kind] {
			continue
		}
		seen[ev.Kind] = true
		out = append(out, Entry{
			ID: fmt.Sprintf("event-%d-%d", ev.EventID, ev.Seq), Kind: EntryEvent, At: ev.OccurredAt,
			AuthorLogin: ev.ActorLogin, Event: ev.Kind, Subject: ev.Subject,
		})
	}
	// Closed or merged before lore was listening: the thread says when,
	// not who.
	switch {
	case h.State == store.StateMerged && !seen[EventMerged] && h.MergedAt != nil:
		out = append(out, Entry{ID: EventMerged, Kind: EntryEvent, Event: EventMerged, At: *h.MergedAt})
	case h.State == store.StateClosed && !seen[EventClosed] && h.ClosedAt != nil:
		out = append(out, Entry{ID: EventClosed, Kind: EntryEvent, Event: EventClosed, At: *h.ClosedAt})
	}
	return out
}

// pageToken is where a page of a conversation starts: after Key going
// forward, or before it going back.
type pageToken struct {
	Forward bool     `json:"f,omitempty"`
	Key     entryKey `json:"k"`
}

func encodeToken(t pageToken) string {
	raw, err := json.Marshal(t)
	if err != nil {
		panic(err) // a struct of plain fields always marshals
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeToken(s string) (pageToken, error) {
	var t pageToken
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(raw, &t)
	}
	if err != nil || t.Key.ID == "" {
		return t, fmt.Errorf("%w: the page token is not one lore gave", ErrInvalid)
	}
	return t, nil
}
