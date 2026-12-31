package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store/db"
)

// PullRecord is a pull request as the review screen's header shows it.
type PullRecord struct {
	RepoID int64
	// InstallationID is the installation the repository is read through.
	InstallationID int64
	Owner          string
	Repo           string
	Number         int
	Title          string
	Body           string
	State          string
	// AuthorID is zero for an account GitHub no longer has.
	AuthorID       int64
	AuthorLogin    string
	AuthorIsBot    bool
	Draft          bool
	BaseRef        string
	BaseSHA        string
	HeadRef        string
	HeadSHA        string
	HeadChangedAt  *time.Time
	MergedAt       *time.Time
	Additions      int
	Deletions      int
	ChangedFiles   int
	Mergeable      string
	ReviewDecision string
	ChecksState    string
	Labels         []InboxLabel
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// PullByName returns the pull request owner/repo#number, or ErrNotFound
// when it does not exist or is outside set. Names match without regard
// to case, as GitHub's do.
func (r *Reader) PullByName(ctx context.Context, set RepoSet, owner, repo string, number int) (PullRecord, error) {
	row, err := db.New(r.pool).GetPullByName(ctx, db.GetPullByNameParams{
		Owner: owner, Repo: repo, Number: i32(number), Allowed: set.allowed(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return PullRecord{}, ErrNotFound
	}
	if err != nil {
		return PullRecord{}, fmt.Errorf("read pull request %s/%s#%d: %w", owner, repo, number, err)
	}
	rec := PullRecord{
		RepoID: row.RepoID, InstallationID: row.InstallationID,
		Owner: row.OwnerLogin, Repo: row.RepoName, Number: int(row.Number),
		Title: row.Title, Body: row.Body, State: row.State,
		AuthorID: row.AuthorID, AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot, Draft: row.Draft,
		BaseRef: row.BaseRef, BaseSHA: row.BaseSha, HeadRef: row.HeadRef, HeadSHA: row.HeadSha,
		HeadChangedAt: row.HeadChangedAt, MergedAt: row.MergedAt,
		Additions: int(row.Additions), Deletions: int(row.Deletions), ChangedFiles: int(row.ChangedFiles),
		Mergeable: row.Mergeable, ReviewDecision: row.ReviewDecision, ChecksState: row.ChecksState,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if err := json.Unmarshal(row.Labels, &rec.Labels); err != nil {
		return PullRecord{}, fmt.Errorf("read labels of %s/%s#%d: %w", owner, repo, number, err)
	}
	return rec, nil
}

// CanPush reports whether GitHub said the person may push to the
// repository, when lore last asked. It is false for a repository outside
// set. It decides what the UI offers and never what lore allows.
func (r *Reader) CanPush(ctx context.Context, set RepoSet, userID, repoID int64) (bool, error) {
	can, err := db.New(r.pool).GetViewerCanPush(ctx, db.GetViewerCanPushParams{
		UserID: userID, RepoID: repoID, Allowed: set.allowed(),
	})
	if err != nil {
		return false, fmt.Errorf("read what user %d may do in repository %d: %w", userID, repoID, err)
	}
	return can, nil
}

// Review states, as GitHub names them.
const (
	ReviewApproved         = "APPROVED"
	ReviewChangesRequested = "CHANGES_REQUESTED"
	ReviewCommented        = "COMMENTED"
)

// ViewerReview is a person's own review of a pull request, as it stands.
type ViewerReview struct {
	// State is ReviewApproved, ReviewChangesRequested or ReviewCommented.
	State string
	// CommitSHA is the commit they reviewed, which may no longer be the
	// head.
	CommitSHA   string
	SubmittedAt time.Time
}

// ViewerReview returns the person's own review of a pull request as it
// stands, or nil when they have none: they never reviewed it, their
// verdict was dismissed, or the pull request is outside set. Their last
// approval or request for changes is what stands, whatever they commented
// afterwards.
func (r *Reader) ViewerReview(ctx context.Context, set RepoSet, userID, repoID int64, number int) (*ViewerReview, error) {
	row, err := db.New(r.pool).GetViewerReview(ctx, db.GetViewerReviewParams{
		UserID: userID, RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.State == ReviewDismissed) {
		return nil, nil //nolint:nilnil // no review is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("read user %d's review of %d/%d: %w", userID, repoID, number, err)
	}
	return &ViewerReview{State: row.State, CommitSHA: row.CommitSha, SubmittedAt: row.CreatedAt}, nil
}

// ReviewComment is a comment someone made on a line of a pull request's
// diff.
type ReviewComment struct {
	ID          int64
	AuthorLogin string
	AuthorIsBot bool
	Body        string
	// CommitSHA is the commit the comment was made on.
	CommitSHA string
	ReviewID  int64
	// InReplyToID is the comment this one answers, and zero for the
	// first of a conversation.
	InReplyToID int64
	Path        string
	// Side is LEFT for the base and RIGHT for the head.
	Side string
	// Line is the line in the current diff, and zero when the line is
	// no longer part of it. OriginalLine is where it was made.
	Line         int
	StartLine    int
	StartSide    string
	OriginalLine int
	// DiffHunk is the lines GitHub kept with the comment.
	DiffHunk  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func deref[T, U any](p *T, conv func(T) U) U {
	if p == nil {
		var zero U
		return zero
	}
	return conv(*p)
}

func toInt(v int32) int { return int(v) }

func same(v int64) int64 { return v }

// ReviewComments returns the review comments on a pull request, oldest
// first, or nothing when it is outside set.
func (r *Reader) ReviewComments(ctx context.Context, set RepoSet, repoID int64, number int) ([]ReviewComment, error) {
	rows, err := db.New(r.pool).ListReviewComments(ctx, db.ListReviewCommentsParams{
		RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if err != nil {
		return nil, fmt.Errorf("list review comments of %d/%d: %w", repoID, number, err)
	}
	out := make([]ReviewComment, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		out = append(out, ReviewComment{
			ID: row.ID, AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot, Body: row.Body,
			CommitSHA: row.CommitSha, ReviewID: deref(row.ReviewID, same), InReplyToID: deref(row.InReplyToID, same),
			Path: row.Path, Side: row.Side, Line: deref(row.Line, toInt), StartLine: deref(row.StartLine, toInt),
			StartSide: row.StartSide, OriginalLine: deref(row.OriginalLine, toInt), DiffHunk: row.DiffHunk,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

// Reviews keeps what a person leaves on a pull request while reviewing
// it: a draft review and the files they marked viewed, each per head
// commit. Its pool logs in as lore_api.
//
// Nothing here checks what the person may see. A caller resolves the
// pull request with Reader.PullByName first and uses the key that
// answered.
type Reviews struct {
	pool *pgxpool.Pool
}

// NewReviews returns a Reviews on pool.
func NewReviews(pool *pgxpool.Pool) *Reviews {
	return &Reviews{pool: pool}
}

// ReviewKey names one person's review of one head commit of a pull
// request.
type ReviewKey struct {
	UserID  int64
	RepoID  int64
	Number  int
	HeadSHA string
}

// DraftComment is a line comment that has not been sent.
type DraftComment struct {
	// ID is the client's own, stable while the comment is edited.
	ID   string `json:"id"`
	Path string `json:"path"`
	// Side is LEFT or RIGHT.
	Side      string `json:"side"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line,omitempty"`
	StartSide string `json:"start_side,omitempty"`
	Body      string `json:"body"`
}

// Draft is a review being written. The zero value is no draft.
type Draft struct {
	Body      string
	Comments  []DraftComment
	UpdatedAt time.Time
}

// Empty reports whether the draft holds nothing worth keeping.
func (d *Draft) Empty() bool { return d.Body == "" && len(d.Comments) == 0 }

// Draft returns the person's draft, which is the zero Draft when they
// have none.
func (v *Reviews) Draft(ctx context.Context, k ReviewKey) (Draft, error) {
	row, err := db.New(v.pool).GetReviewDraft(ctx, db.GetReviewDraftParams{
		UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, nil
	}
	if err != nil {
		return Draft{}, fmt.Errorf("read draft of user %d on %d/%d: %w", k.UserID, k.RepoID, k.Number, err)
	}
	d := Draft{Body: row.Body, UpdatedAt: row.UpdatedAt}
	if err := json.Unmarshal(row.Comments, &d.Comments); err != nil {
		return Draft{}, fmt.Errorf("read draft comments of user %d on %d/%d: %w", k.UserID, k.RepoID, k.Number, err)
	}
	return d, nil
}

// SaveDraft replaces the person's draft. An empty one removes it.
func (v *Reviews) SaveDraft(ctx context.Context, k ReviewKey, d *Draft, now time.Time) error {
	q := db.New(v.pool)
	if d.Empty() {
		err := q.DeleteReviewDraft(ctx, db.DeleteReviewDraftParams{
			UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA,
		})
		if err != nil {
			return fmt.Errorf("remove draft of user %d on %d/%d: %w", k.UserID, k.RepoID, k.Number, err)
		}
		return nil
	}
	comments := d.Comments
	if comments == nil {
		comments = []DraftComment{}
	}
	raw, err := json.Marshal(comments)
	if err != nil {
		return fmt.Errorf("encode draft comments: %w", err)
	}
	err = q.UpsertReviewDraft(ctx, db.UpsertReviewDraftParams{
		UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA,
		Body: d.Body, Comments: raw, Now: now,
	})
	if err != nil {
		return fmt.Errorf("save draft of user %d on %d/%d: %w", k.UserID, k.RepoID, k.Number, err)
	}
	return nil
}

// Viewed returns the paths the person marked viewed, sorted.
func (v *Reviews) Viewed(ctx context.Context, k ReviewKey) ([]string, error) {
	paths, err := db.New(v.pool).ListViewedFiles(ctx, db.ListViewedFilesParams{
		UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA,
	})
	if err != nil {
		return nil, fmt.Errorf("list viewed files of user %d on %d/%d: %w", k.UserID, k.RepoID, k.Number, err)
	}
	return paths, nil
}

// SetViewed marks a file viewed, or not.
func (v *Reviews) SetViewed(ctx context.Context, k ReviewKey, path string, viewed bool, now time.Time) error {
	q := db.New(v.pool)
	var err error
	if viewed {
		err = q.InsertViewedFile(ctx, db.InsertViewedFileParams{
			UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA, Path: path, Now: now,
		})
	} else {
		err = q.DeleteViewedFile(ctx, db.DeleteViewedFileParams{
			UserID: k.UserID, RepoID: k.RepoID, Number: i32(k.Number), HeadSha: k.HeadSHA, Path: path,
		})
	}
	if err != nil {
		return fmt.Errorf("mark %s viewed=%t for user %d on %d/%d: %w", path, viewed, k.UserID, k.RepoID, k.Number, err)
	}
	return nil
}
