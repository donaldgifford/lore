// Package wire holds GitHub's JSON shapes, as webhook payloads and the
// REST API send them, and turns them into the store's mutations.
//
// A webhook's comment and the same comment listed over REST are one
// shape, so ingest (webhooks) and backfill (REST listings) translate
// through the same functions here and cannot disagree.
package wire

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// User is an account.
type User struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	// Type is "User", "Bot" or "Organization".
	Type string `json:"type"`
}

// Store returns the account as the store records it, or nil for an
// absent one: GitHub sends null for a deleted account.
func (u *User) Store() *store.User {
	if u == nil || u.ID == 0 {
		return nil
	}
	return &store.User{ID: u.ID, Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL, Type: u.Type}
}

// Repository is a repository as events and listings carry it.
type Repository struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	Fork          bool   `json:"fork"`
	DefaultBranch string `json:"default_branch"`
	Owner         User   `json:"owner"`
}

// Store returns the repository as the store records it. inScope is the
// caller's reading of lore.hcl.
func (r *Repository) Store(installationID int64, inScope bool) store.Repo {
	return store.Repo{
		ID:             r.ID,
		Owner:          store.User{ID: r.Owner.ID, Login: r.Owner.Login, AvatarURL: r.Owner.AvatarURL, Type: r.Owner.Type},
		Name:           r.Name,
		InstallationID: installationID,
		Private:        r.Private,
		Archived:       r.Archived,
		Fork:           r.Fork,
		DefaultBranch:  r.DefaultBranch,
		InScope:        inScope,
	}
}

// Label is a label.
type Label struct {
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Description *string `json:"description"`
}

// Store returns the label as the store records it.
func (l *Label) Store() store.Label {
	out := store.Label{Name: l.Name, Color: l.Color}
	if l.Description != nil {
		out.Description = *l.Description
	}
	return out
}

// Team is a team.
type Team struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Store returns the team as the store records it, owned by ownerID.
func (t *Team) Store(ownerID int64) store.Team {
	return store.Team{ID: t.ID, OwnerID: ownerID, Slug: t.Slug, Name: t.Name}
}

// Ref is one side of a pull request.
type Ref struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

// PullRequest is a pull request as a webhook carries it. An event about
// a review carries a slimmer one than an event about the pull request
// itself, so everything that may be missing is a pointer.
type PullRequest struct {
	ID        int64      `json:"id"`
	NodeID    string     `json:"node_id"`
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	Body      *string    `json:"body"`
	State     string     `json:"state"`
	Draft     bool       `json:"draft"`
	Locked    bool       `json:"locked"`
	Merged    *bool      `json:"merged"`
	MergedAt  *time.Time `json:"merged_at"`
	MergedBy  *User      `json:"merged_by"`
	User      *User      `json:"user"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	ClosedAt  *time.Time `json:"closed_at"`
	Head      Ref        `json:"head"`
	Base      Ref        `json:"base"`

	Labels             *[]Label `json:"labels"`
	Assignees          *[]User  `json:"assignees"`
	RequestedReviewers *[]User  `json:"requested_reviewers"`
	RequestedTeams     *[]Team  `json:"requested_teams"`

	Additions      *int `json:"additions"`
	Deletions      *int `json:"deletions"`
	ChangedFiles   *int `json:"changed_files"`
	Comments       *int `json:"comments"`
	ReviewComments *int `json:"review_comments"`
}

// state is the store's state for the pull request: REST says "closed"
// for a merged one and marks the merge separately.
func (p *PullRequest) state() string {
	switch {
	case p.MergedAt != nil || (p.Merged != nil && *p.Merged):
		return store.StateMerged
	case p.State == "closed":
		return store.StateClosed
	default:
		return store.StateOpen
	}
}

// Hinted returns the pull request as a hint: what the payload had, with
// everything it lacked left for the store to keep.
func (p *PullRequest) Hinted(repoID int64) *store.ThreadHinted {
	h := &store.ThreadHinted{
		Thread: store.Thread{
			RepoID:    repoID,
			Number:    p.Number,
			NodeID:    p.NodeID,
			Title:     p.Title,
			State:     p.state(),
			Author:    p.User.Store(),
			Locked:    p.Locked,
			Draft:     p.Draft,
			BaseRef:   p.Base.Ref,
			BaseSHA:   p.Base.SHA,
			HeadRef:   p.Head.Ref,
			HeadSHA:   p.Head.SHA,
			CreatedAt: p.CreatedAt,
			UpdatedAt: p.UpdatedAt,
			ClosedAt:  p.ClosedAt,
			MergedAt:  p.MergedAt,
			MergedBy:  p.MergedBy.Store(),
		},
		Additions:    p.Additions,
		Deletions:    p.Deletions,
		ChangedFiles: p.ChangedFiles,
	}
	if p.Body != nil {
		h.Body = *p.Body
	}
	if p.Comments != nil && p.ReviewComments != nil {
		n := *p.Comments + *p.ReviewComments
		h.CommentsCount = &n
	}
	if p.Labels != nil {
		labels := make([]store.Label, 0, len(*p.Labels))
		for i := range *p.Labels {
			labels = append(labels, (*p.Labels)[i].Store())
		}
		h.Labels = &labels
	}
	if p.Assignees != nil {
		users := make([]store.User, 0, len(*p.Assignees))
		for i := range *p.Assignees {
			if u := (*p.Assignees)[i].Store(); u != nil {
				users = append(users, *u)
			}
		}
		h.Assignees = &users
	}
	if p.RequestedReviewers != nil && p.RequestedTeams != nil {
		reqs := make([]store.ReviewRequest, 0, len(*p.RequestedReviewers)+len(*p.RequestedTeams))
		for _, u := range *p.RequestedReviewers {
			reqs = append(reqs, store.ReviewRequest{Kind: store.ReviewerUser, ID: u.ID, Name: u.Login})
		}
		for _, t := range *p.RequestedTeams {
			reqs = append(reqs, store.ReviewRequest{Kind: store.ReviewerTeam, ID: t.ID, Name: t.Slug})
		}
		h.ReviewRequests = &reqs
	}
	return h
}

// Issue is an issue as a webhook carries it. In an issue_comment payload
// the same object stands for a pull request's conversation, and then
// PullRequest is set.
type Issue struct {
	ID          int64           `json:"id"`
	NodeID      string          `json:"node_id"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        *string         `json:"body"`
	State       string          `json:"state"`
	StateReason *string         `json:"state_reason"`
	Locked      bool            `json:"locked"`
	User        *User           `json:"user"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ClosedAt    *time.Time      `json:"closed_at"`
	Labels      *[]Label        `json:"labels"`
	Assignees   *[]User         `json:"assignees"`
	Comments    *int            `json:"comments"`
	PullRequest json.RawMessage `json:"pull_request"`
}

// IsPull reports whether the object is a pull request's conversation.
func (i *Issue) IsPull() bool { return len(i.PullRequest) > 0 && string(i.PullRequest) != "null" }

// Hinted returns the issue as a hint: everything a payload says about
// it, which for an issue is all the store keeps but its comments.
func (i *Issue) Hinted(repoID int64) *store.ThreadHinted {
	state := store.StateOpen
	if i.State == "closed" {
		state = store.StateClosed
	}
	h := &store.ThreadHinted{
		Thread: store.Thread{
			RepoID:     repoID,
			Number:     i.Number,
			ThreadKind: store.ThreadIssue,
			NodeID:     i.NodeID,
			Title:      i.Title,
			Body:       deref(i.Body),
			State:      state,
			Author:     i.User.Store(),
			Locked:     i.Locked,
			CreatedAt:  i.CreatedAt,
			UpdatedAt:  i.UpdatedAt,
			ClosedAt:   i.ClosedAt,
		},
		CommentsCount: i.Comments,
	}
	if i.StateReason != nil {
		h.StateReason = strings.ToLower(*i.StateReason)
	}
	if i.Labels != nil {
		labels := make([]store.Label, 0, len(*i.Labels))
		for j := range *i.Labels {
			labels = append(labels, (*i.Labels)[j].Store())
		}
		h.Labels = &labels
	}
	if i.Assignees != nil {
		users := make([]store.User, 0, len(*i.Assignees))
		for j := range *i.Assignees {
			if u := (*i.Assignees)[j].Store(); u != nil {
				users = append(users, *u)
			}
		}
		h.Assignees = &users
	}
	return h
}

// Review is a pull request review.
type Review struct {
	ID          int64      `json:"id"`
	NodeID      string     `json:"node_id"`
	User        *User      `json:"user"`
	Body        *string    `json:"body"`
	State       string     `json:"state"`
	CommitID    string     `json:"commit_id"`
	SubmittedAt *time.Time `json:"submitted_at"`
}

// Entry returns the review as an entry, and false for a review that has
// not been submitted: a pending review is its author's draft on GitHub
// and not lore's to show. A review has no edit time, so the time it was
// submitted stands for both.
func (r *Review) Entry(repoID int64, number int) (store.Entry, bool) {
	if r.SubmittedAt == nil {
		return store.Entry{}, false
	}
	return store.Entry{
		Kind:      store.EntryReview,
		ID:        r.ID,
		RepoID:    repoID,
		Number:    number,
		NodeID:    r.NodeID,
		Author:    r.User.Store(),
		Body:      deref(r.Body),
		State:     ReviewState(r.State),
		CommitSHA: r.CommitID,
		CreatedAt: *r.SubmittedAt,
		UpdatedAt: *r.SubmittedAt,
	}, true
}

// ReviewState is a review's state in the one spelling the store keeps.
// Webhooks say "approved", the REST and GraphQL APIs say "APPROVED".
func ReviewState(s string) string { return strings.ToUpper(s) }

// IssueComment is a comment on the conversation.
type IssueComment struct {
	ID        int64     `json:"id"`
	NodeID    string    `json:"node_id"`
	User      *User     `json:"user"`
	Body      *string   `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Entry returns the comment as an entry.
func (c *IssueComment) Entry(repoID int64, number int) store.Entry {
	return store.Entry{
		Kind:      store.EntryComment,
		ID:        c.ID,
		RepoID:    repoID,
		Number:    number,
		NodeID:    c.NodeID,
		Author:    c.User.Store(),
		Body:      deref(c.Body),
		CreatedAt: c.CreatedAt,
		UpdatedAt: c.UpdatedAt,
	}
}

// ReviewComment is a comment on the diff.
type ReviewComment struct {
	ID           int64     `json:"id"`
	NodeID       string    `json:"node_id"`
	ReviewID     *int64    `json:"pull_request_review_id"`
	InReplyToID  *int64    `json:"in_reply_to_id"`
	User         *User     `json:"user"`
	Body         *string   `json:"body"`
	Path         string    `json:"path"`
	Side         string    `json:"side"`
	StartSide    *string   `json:"start_side"`
	Line         *int      `json:"line"`
	StartLine    *int      `json:"start_line"`
	OriginalLine *int      `json:"original_line"`
	DiffHunk     string    `json:"diff_hunk"`
	CommitID     string    `json:"commit_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Entry returns the comment as an entry.
func (c *ReviewComment) Entry(repoID int64, number int) store.Entry {
	return store.Entry{
		Kind:         store.EntryReviewComment,
		ID:           c.ID,
		RepoID:       repoID,
		Number:       number,
		NodeID:       c.NodeID,
		Author:       c.User.Store(),
		Body:         deref(c.Body),
		CommitSHA:    c.CommitID,
		ReviewID:     c.ReviewID,
		InReplyToID:  c.InReplyToID,
		Path:         c.Path,
		Side:         c.Side,
		Line:         c.Line,
		StartLine:    c.StartLine,
		StartSide:    deref(c.StartSide),
		OriginalLine: c.OriginalLine,
		DiffHunk:     c.DiffHunk,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
}

// Installation is an installation of the App.
type Installation struct {
	ID                  int64      `json:"id"`
	AppID               int64      `json:"app_id"`
	Account             User       `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at"`
}

// Store returns the installation as the store records it, for the app
// block named app.
func (in *Installation) Store(app string) store.Installation {
	return store.Installation{
		ID:                  in.ID,
		App:                 app,
		Account:             store.User{ID: in.Account.ID, Login: in.Account.Login, AvatarURL: in.Account.AvatarURL, Type: in.Account.Type},
		RepositorySelection: in.RepositorySelection,
		SuspendedAt:         in.SuspendedAt,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
