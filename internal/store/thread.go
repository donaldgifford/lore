package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/donaldgifford/lore/internal/store/db"
)

// ThreadHeader is an issue or a pull request as the thread page's header
// shows it.
type ThreadHeader struct {
	RepoID      int64
	Owner       string
	Repo        string
	Number      int
	Kind        ThreadKind
	Title       string
	Body        string
	State       string
	StateReason string
	AuthorLogin string
	AuthorIsBot bool
	// Draft is nil for an issue.
	Draft         *bool
	CommentsCount int
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ClosedAt      *time.Time
	MergedAt      *time.Time
	Labels        []InboxLabel
	Assignees     []Account
}

// Account is a login and whether it is a bot.
type Account struct {
	Login string `json:"login"`
	Bot   bool   `json:"bot"`
}

// ThreadByName returns the issue or pull request owner/repo#number, or
// ErrNotFound when it does not exist or is outside set. Names match
// without regard to case, as GitHub's do.
func (r *Reader) ThreadByName(ctx context.Context, set RepoSet, owner, repo string, number int) (ThreadHeader, error) {
	row, err := db.New(r.pool).GetThreadByName(ctx, db.GetThreadByNameParams{
		Owner: owner, Repo: repo, Number: i32(number), Allowed: set.allowed(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ThreadHeader{}, ErrNotFound
	}
	if err != nil {
		return ThreadHeader{}, fmt.Errorf("read thread %s/%s#%d: %w", owner, repo, number, err)
	}
	h := ThreadHeader{
		RepoID: row.RepoID, Owner: row.OwnerLogin, Repo: row.RepoName, Number: int(row.Number),
		Kind: ThreadKind(row.Kind), Title: row.Title, Body: row.Body, State: row.State, StateReason: row.StateReason,
		AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot, Draft: row.Draft,
		CommentsCount: int(row.CommentsCount), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		ClosedAt: row.ClosedAt, MergedAt: row.MergedAt,
	}
	if err := json.Unmarshal(row.Labels, &h.Labels); err != nil {
		return ThreadHeader{}, fmt.Errorf("read labels of %s/%s#%d: %w", owner, repo, number, err)
	}
	if err := json.Unmarshal(row.Assignees, &h.Assignees); err != nil {
		return ThreadHeader{}, fmt.Errorf("read assignees of %s/%s#%d: %w", owner, repo, number, err)
	}
	return h, nil
}

// ConversationEntry is something a person wrote on a thread: a comment,
// a review, or a review comment, which carries its place in the diff.
type ConversationEntry struct {
	ReviewComment

	// Kind is EntryComment, EntryReview or EntryReviewComment.
	Kind string
	// State is a review's: APPROVED, CHANGES_REQUESTED, COMMENTED or
	// DISMISSED.
	State string
}

// TimelineItem is something that happened to a thread that no one wrote:
// closed, a push, a label.
type TimelineItem struct {
	EventID    int64
	Seq        int
	Kind       string
	ActorLogin string
	Subject    string
	OccurredAt time.Time
}

// Conversation returns what was written on a thread, oldest first, with
// no deleted entry and no pending review, and its timeline. Both are
// empty when the thread is outside set.
func (r *Reader) Conversation(
	ctx context.Context, set RepoSet, repoID int64, number int,
) ([]ConversationEntry, []TimelineItem, error) {
	q := db.New(r.pool)
	rows, err := q.ListConversationEntries(ctx, db.ListConversationEntriesParams{
		RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list entries of %d/%d: %w", repoID, number, err)
	}
	entries := make([]ConversationEntry, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		entries = append(entries, ConversationEntry{
			Kind: row.Kind, State: row.State,
			ReviewComment: ReviewComment{
				ID: row.ID, AuthorLogin: row.AuthorLogin, AuthorIsBot: row.AuthorIsBot, Body: row.Body,
				CommitSHA: row.CommitSha, ReviewID: deref(row.ReviewID, same), InReplyToID: deref(row.InReplyToID, same),
				Path: row.Path, Side: row.Side, Line: deref(row.Line, toInt), StartLine: deref(row.StartLine, toInt),
				StartSide: row.StartSide, OriginalLine: deref(row.OriginalLine, toInt), DiffHunk: row.DiffHunk,
				CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			},
		})
	}

	trows, err := q.ListThreadTimeline(ctx, db.ListThreadTimelineParams{
		RepoID: repoID, Number: i32(number), Allowed: set.allowed(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list timeline of %d/%d: %w", repoID, number, err)
	}
	timeline := make([]TimelineItem, 0, len(trows))
	for i := range trows {
		row := &trows[i]
		timeline = append(timeline, TimelineItem{
			EventID: row.EventID, Seq: int(row.Seq), Kind: row.Kind, ActorLogin: row.ActorLogin,
			Subject: row.Subject, OccurredAt: row.OccurredAt,
		})
	}
	return entries, timeline, nil
}
