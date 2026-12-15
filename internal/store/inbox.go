package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/donaldgifford/lore/internal/store/db"
)

// InboxView names one of the inbox's views (DESIGN-0001 § The inbox).
type InboxView string

// The inbox's views, in the order the sidebar shows them.
const (
	ViewNeedsReview   InboxView = "needs-review"
	ViewChangedSince  InboxView = "changed-since"
	ViewMineAttention InboxView = "mine-attention"
	ViewMineWaiting   InboxView = "mine-waiting"
	ViewMineReady     InboxView = "mine-ready"
	ViewMineDrafts    InboxView = "mine-drafts"
	ViewDone          InboxView = "done"
)

// InboxViews is every view, in order.
func InboxViews() []InboxView {
	return []InboxView{
		ViewNeedsReview, ViewChangedSince, ViewMineAttention, ViewMineWaiting, ViewMineReady, ViewMineDrafts, ViewDone,
	}
}

// AuthorKind is who opened a pull request: a person or a bot. Empty is
// either.
type AuthorKind string

// The kinds of author an inbox can be narrowed to.
const (
	AuthorPeople AuthorKind = "people"
	AuthorBots   AuthorKind = "bots"
)

// InboxRepository is a repository with pull requests in a view, and how
// many of them people opened and how many bots did.
type InboxRepository struct {
	RepoID int64
	Owner  string
	Repo   string
	People int
	Bots   int
}

// InboxCursor is where a page of a view ended: the last row's place in
// the order (updated_at, repo_id, number), all descending.
type InboxCursor struct {
	UpdatedAt time.Time
	RepoID    int64
	Number    int
}

// InboxQuery says whose inbox to read and how it is narrowed.
type InboxQuery struct {
	// UserID and Login are the person's. Login matters where the
	// projections know someone only by it (who merged, who was asked).
	UserID int64
	Login  string
	// Owner and Repo narrow to an account's repositories and to one
	// name; empty does not narrow. Narrowing to something outside the
	// set finds nothing, as narrowing to something that does not exist
	// does.
	Owner string
	Repo  string
	// Author narrows to what people opened or what bots did.
	Author AuthorKind
	// DoneSince is how far back ViewDone looks.
	DoneSince time.Time
	// After is the cursor of the page before, or nil for the first.
	After *InboxCursor
	// Limit is the most rows to return.
	Limit int
}

// InboxLabel is a label on a thread.
type InboxLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// InboxRecord is a pull request in a view: what its row shows, and the
// facts its reason is made from.
type InboxRecord struct {
	RepoID         int64
	Owner          string
	Repo           string
	Number         int
	Title          string
	State          string
	AuthorLogin    string
	AuthorIsBot    bool
	Draft          bool
	HeadSHA        string
	HeadChangedAt  *time.Time
	Additions      int
	Deletions      int
	ChangedFiles   int
	Mergeable      string
	ReviewDecision string
	ChecksState    string
	Labels         []InboxLabel
	UpdatedAt      time.Time

	// Who, At and What are the view's facts. For ViewNeedsReview Who is
	// the team the request came through ("" when the person was asked
	// directly) and At when they were asked. For ViewChangedSince What
	// is the state of their last review and At when they left it. For
	// ViewMineWaiting Who is the reviewers asked, comma-separated with
	// teams as "team:<slug>", and At when the last was asked. For
	// ViewDone What is merged, closed or approved and At when. At is
	// zero when the projections do not know.
	Who  string
	At   time.Time
	What string
}

// inboxKey is one row of a view query. Every view's generated row has
// exactly these fields, so each converts to it.
type inboxKey struct {
	RepoID    int64
	Number    int32
	UpdatedAt time.Time
	Who       string
	At        time.Time
	What      string
}

func inboxKeys[T ~struct {
	RepoID    int64
	Number    int32
	UpdatedAt time.Time
	Who       string
	At        time.Time
	What      string
}](rows []T, err error) ([]inboxKey, error) {
	if err != nil {
		return nil, err
	}
	out := make([]inboxKey, len(rows))
	for i := range rows {
		out[i] = inboxKey(rows[i])
	}
	return out, nil
}

// keys runs the view's own query.
func (r *Reader) inboxKeys(ctx context.Context, set RepoSet, view InboxView, q *InboxQuery) ([]inboxKey, error) {
	var after InboxCursor
	if q.After != nil {
		after = *q.After
	}
	var (
		d       = db.New(r.pool)
		allowed = set.allowed()
		paged   = q.After != nil
		number  = i32(after.Number)
		limit   = i32(q.Limit)
	)
	switch view {
	case ViewNeedsReview:
		return inboxKeys(d.InboxNeedsReview(ctx, db.InboxNeedsReviewParams{
			UserID: q.UserID, Login: q.Login, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewChangedSince:
		return inboxKeys(d.InboxChangedSince(ctx, db.InboxChangedSinceParams{
			UserID: q.UserID, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewMineAttention:
		return inboxKeys(d.InboxMineAttention(ctx, db.InboxMineAttentionParams{
			UserID: q.UserID, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewMineWaiting:
		return inboxKeys(d.InboxMineWaiting(ctx, db.InboxMineWaitingParams{
			UserID: q.UserID, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewMineReady:
		return inboxKeys(d.InboxMineReady(ctx, db.InboxMineReadyParams{
			UserID: q.UserID, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewMineDrafts:
		return inboxKeys(d.InboxMineDrafts(ctx, db.InboxMineDraftsParams{
			UserID: q.UserID, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	case ViewDone:
		return inboxKeys(d.InboxDone(ctx, db.InboxDoneParams{
			UserID: q.UserID, Login: q.Login, Since: q.DoneSince, Allowed: allowed, Owner: q.Owner, Repo: q.Repo, Author: string(q.Author),
			Paged: paged, AfterAt: after.UpdatedAt, AfterRepo: after.RepoID, AfterNumber: number, PageSize: limit,
		}))
	}
	return nil, fmt.Errorf("%w: inbox view %q", ErrNotFound, view)
}

// InboxView returns up to q.Limit pull requests of one view of a
// person's inbox, most recent activity first, from the repositories in
// set. An unknown view is ErrNotFound.
func (r *Reader) InboxView(ctx context.Context, set RepoSet, view InboxView, q *InboxQuery) ([]InboxRecord, error) {
	keys, err := r.inboxKeys(ctx, set, view, q)
	if err != nil {
		return nil, fmt.Errorf("read inbox view %s: %w", view, err)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	pairs := make([][2]int64, len(keys))
	for i := range keys {
		pairs[i] = [2]int64{keys[i].RepoID, int64(keys[i].Number)}
	}
	raw, err := json.Marshal(pairs)
	if err != nil {
		return nil, fmt.Errorf("encode inbox keys: %w", err)
	}
	rows, err := db.New(r.pool).InboxThreads(ctx, db.InboxThreadsParams{Allowed: set.allowed(), Keys: raw})
	if err != nil {
		return nil, fmt.Errorf("read inbox rows of %s: %w", view, err)
	}
	shown := make(map[[2]int64]*db.InboxThreadsRow, len(rows))
	for i := range rows {
		shown[[2]int64{rows[i].RepoID, int64(rows[i].Number)}] = &rows[i]
	}
	out := make([]InboxRecord, 0, len(keys))
	for i := range keys {
		row, ok := shown[pairs[i]]
		if !ok {
			// Gone between the two reads.
			continue
		}
		rec, err := inboxRecord(&keys[i], row)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

func inboxRecord(k *inboxKey, row *db.InboxThreadsRow) (InboxRecord, error) {
	rec := InboxRecord{
		RepoID: row.RepoID, Owner: row.OwnerLogin, Repo: row.RepoName, Number: int(row.Number),
		Title: row.Title, State: row.State, AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot,
		Draft: row.Draft, HeadSHA: row.HeadSha, HeadChangedAt: row.HeadChangedAt,
		Additions: int(row.Additions), Deletions: int(row.Deletions), ChangedFiles: int(row.ChangedFiles),
		Mergeable: row.Mergeable, ReviewDecision: row.ReviewDecision, ChecksState: row.ChecksState,
		// The view's own read ordered by this value: the cursor is made
		// from it, not from a later one.
		UpdatedAt: k.UpdatedAt,
		Who:       k.Who, What: k.What,
	}
	if k.At.Unix() > 0 {
		rec.At = k.At
	}
	if err := json.Unmarshal(row.Labels, &rec.Labels); err != nil {
		return InboxRecord{}, fmt.Errorf("decode labels of %d/%d: %w", row.RepoID, row.Number, err)
	}
	return rec, nil
}

// InboxCounts returns how many pull requests each view of a person's
// inbox holds among the repositories in set. q.After and q.Limit are
// not used.
func (r *Reader) InboxCounts(ctx context.Context, set RepoSet, q *InboxQuery) (map[InboxView]int, error) {
	row, err := db.New(r.pool).InboxCounts(ctx, db.InboxCountsParams{
		Allowed: set.allowed(), Owner: q.Owner, Repo: q.Repo, Author: string(q.Author), UserID: q.UserID, Login: q.Login, Since: q.DoneSince,
	})
	if err != nil {
		return nil, fmt.Errorf("count inbox of user %d: %w", q.UserID, err)
	}
	return map[InboxView]int{
		ViewNeedsReview: int(row.NeedsReview), ViewChangedSince: int(row.ChangedSince),
		ViewMineAttention: int(row.MineAttention), ViewMineWaiting: int(row.MineWaiting),
		ViewMineReady: int(row.MineReady), ViewMineDrafts: int(row.MineDrafts), ViewDone: int(row.Done),
	}, nil
}

// InboxRepositories returns the repositories in set that a view of a
// person's inbox holds pull requests of, by name. It answers for the
// whole view: q's narrowing, After and Limit are not used.
func (r *Reader) InboxRepositories(ctx context.Context, set RepoSet, view InboxView, q *InboxQuery) ([]InboxRepository, error) {
	rows, err := db.New(r.pool).InboxRepositories(ctx, db.InboxRepositoriesParams{
		Allowed: set.allowed(), View: string(view), UserID: q.UserID, Login: q.Login, Since: q.DoneSince,
	})
	if err != nil {
		return nil, fmt.Errorf("read repositories of inbox view %s: %w", view, err)
	}
	out := make([]InboxRepository, len(rows))
	for i := range rows {
		out[i] = InboxRepository{
			RepoID: rows[i].RepoID, Owner: rows[i].OwnerLogin, Repo: rows[i].RepoName,
			People: int(rows[i].People), Bots: int(rows[i].Bots),
		}
	}
	return out, nil
}
