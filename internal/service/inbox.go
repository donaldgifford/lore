package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/store"
)

// Errors a transport maps.
var (
	// ErrNotAPerson is returned to a principal that is no GitHub user:
	// an inbox is a person's.
	ErrNotAPerson = errors.New("the principal is not a person")
	// ErrUnknownView is returned for a view the inbox does not have.
	ErrUnknownView = errors.New("unknown inbox view")
	// ErrBadPageToken is returned for a page token this service did not
	// issue.
	ErrBadPageToken = errors.New("bad page token")
)

const (
	// DoneWindow is how far back "recently done" looks.
	DoneWindow = 14 * 24 * time.Hour
	// DefaultPageSize is a page of a view when the caller does not say.
	DefaultPageSize = 50
	// MaxPageSize is the most rows a page of a view holds.
	MaxPageSize = 100
)

// InboxReader is the part of the store the inbox reads. *store.Reader
// implements it.
type InboxReader interface {
	InboxView(ctx context.Context, set store.RepoSet, view store.InboxView, q *store.InboxQuery) ([]store.InboxRecord, error)
	InboxCounts(ctx context.Context, set store.RepoSet, q *store.InboxQuery) (map[store.InboxView]int, error)
	InboxRepositories(ctx context.Context, set store.RepoSet, view store.InboxView, q *store.InboxQuery) ([]store.InboxRepository, error)
}

// Filter narrows the inbox to an account's repositories, to one of them
// by name, and to what people or bots opened. The zero value does not
// narrow.
type Filter struct {
	Owner  string
	Repo   string
	Author store.AuthorKind
}

// ViewCount is a view and how many pull requests it holds.
type ViewCount struct {
	View  store.InboxView
	Count int
}

// Row is a pull request in a view, with why it is there.
type Row struct {
	store.InboxRecord

	// Reason is why the pull request is in the view, for a person to
	// read. Its times are relative to when the page was made.
	Reason string
}

// Page is some of a view. Next is empty on the last page.
type Page struct {
	Rows []Row
	Next string
}

// Inbox answers what wants a person's attention.
type Inbox struct {
	reader InboxReader
	now    func() time.Time
}

// NewInbox returns an Inbox over reader. now is the clock, time.Now when
// nil.
func NewInbox(reader InboxReader, now func() time.Time) *Inbox {
	if now == nil {
		now = time.Now
	}
	return &Inbox{reader: reader, now: now}
}

// query resolves whose inbox p asks for and what they may see.
func (i *Inbox) query(ctx context.Context, p auth.Principal, f Filter) (store.RepoSet, *store.InboxQuery, error) {
	id, ok := p.UserID()
	if !ok {
		return store.RepoSet{}, nil, ErrNotAPerson
	}
	set, err := p.AllowedRepos(ctx)
	if err != nil {
		return store.RepoSet{}, nil, err
	}
	return set, &store.InboxQuery{
		UserID: id, Login: p.Login(), Owner: f.Owner, Repo: f.Repo, Author: f.Author, DoneSince: i.now().Add(-DoneWindow),
	}, nil
}

// Counts returns every view with how many pull requests it holds for p,
// in the order the sidebar shows them.
func (i *Inbox) Counts(ctx context.Context, p auth.Principal, f Filter) ([]ViewCount, error) {
	set, q, err := i.query(ctx, p, f)
	if err != nil {
		return nil, err
	}
	counts, err := i.reader.InboxCounts(ctx, set, q)
	if err != nil {
		return nil, err
	}
	views := store.InboxViews()
	out := make([]ViewCount, 0, len(views))
	for _, v := range views {
		out = append(out, ViewCount{View: v, Count: counts[v]})
	}
	return out, nil
}

// View returns a page of one view for p: up to limit rows after the page
// token, most recent activity first. A limit below one is
// DefaultPageSize and one above MaxPageSize is MaxPageSize.
func (i *Inbox) View(ctx context.Context, p auth.Principal, view store.InboxView, f Filter, token string, limit int) (Page, error) {
	if !knownView(view) {
		return Page{}, ErrUnknownView
	}
	set, q, err := i.query(ctx, p, f)
	if err != nil {
		return Page{}, err
	}
	switch {
	case limit < 1:
		limit = DefaultPageSize
	case limit > MaxPageSize:
		limit = MaxPageSize
	}
	if token != "" {
		if q.After, err = decodeCursor(token); err != nil {
			return Page{}, err
		}
	}
	// One more than asked for says whether there is a next page.
	q.Limit = limit + 1
	recs, err := i.reader.InboxView(ctx, set, view, q)
	if err != nil {
		return Page{}, err
	}
	var page Page
	if len(recs) > limit {
		recs = recs[:limit]
		last := &recs[limit-1]
		page.Next = encodeCursor(&store.InboxCursor{UpdatedAt: last.UpdatedAt, RepoID: last.RepoID, Number: last.Number})
	}
	now := i.now()
	page.Rows = make([]Row, 0, len(recs))
	for k := range recs {
		page.Rows = append(page.Rows, Row{InboxRecord: recs[k], Reason: reason(view, &recs[k], now)})
	}
	return page, nil
}

// Repositories returns the repositories a view holds pull requests of
// for p, by name: what the view can be narrowed to. It is always the
// whole view's, so a picker offers the way out of a narrowing too.
func (i *Inbox) Repositories(ctx context.Context, p auth.Principal, view store.InboxView) ([]store.InboxRepository, error) {
	if !knownView(view) {
		return nil, ErrUnknownView
	}
	set, q, err := i.query(ctx, p, Filter{})
	if err != nil {
		return nil, err
	}
	return i.reader.InboxRepositories(ctx, set, view, q)
}

func knownView(view store.InboxView) bool {
	for _, v := range store.InboxViews() {
		if v == view {
			return true
		}
	}
	return false
}

// A page token is the last row's place in the order: its updated_at in
// microseconds (all Postgres keeps), its repository and its number.
func encodeCursor(c *store.InboxCursor) string {
	raw := fmt.Sprintf("%d.%d.%d", c.UpdatedAt.UnixMicro(), c.RepoID, c.Number)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(token string) (*store.InboxCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, ErrBadPageToken
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 {
		return nil, ErrBadPageToken
	}
	micros, err1 := strconv.ParseInt(parts[0], 10, 64)
	repo, err2 := strconv.ParseInt(parts[1], 10, 64)
	number, err3 := strconv.ParseInt(parts[2], 10, 32)
	if err1 != nil || err2 != nil || err3 != nil || repo < 1 || number < 1 {
		return nil, ErrBadPageToken
	}
	return &store.InboxCursor{UpdatedAt: time.UnixMicro(micros).UTC(), RepoID: repo, Number: int(number)}, nil
}
