package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Kind names a mutation. It is stored in events.kind and selects the
// type the payload decodes into.
type Kind string

// Mutation kinds.
const (
	KindInstallationUpserted Kind = "installation.upserted"
	KindInstallationRemoved  Kind = "installation.removed"
	KindRepoUpserted         Kind = "repo.upserted"
	KindRepoRemoved          Kind = "repo.removed"
	KindRepoPurged           Kind = "repo.purged"
	KindThreadSynced         Kind = "thread.synced"
	KindThreadHinted         Kind = "thread.hinted"
	KindThreadRemoved        Kind = "thread.removed"
	KindEntryUpserted        Kind = "entry.upserted"
	KindEntryDeleted         Kind = "entry.deleted"
	KindLabelUpserted        Kind = "label.upserted"
	KindLabelDeleted         Kind = "label.deleted"
	KindTeamUpserted         Kind = "team.upserted"
	KindTeamDeleted          Kind = "team.deleted"
	KindTeamMembersSet       Kind = "team.members_set"
	KindTeamMemberChanged    Kind = "team.member_changed"
	KindNoted                Kind = "delivery.noted"
)

// payloadVersion is the version of the mutation shapes in this file,
// stored with each event.
const payloadVersion = 1

// Mutation is one change to the projections. The types in this file are
// the only implementations.
type Mutation interface {
	// Kind names the mutation.
	Kind() Kind
	// thread is the repository and thread the mutation is about, zero
	// where it is about neither.
	thread() (repoID int64, number int)
	// subject names the state the mutation replaces whole, and is empty
	// for a mutation that is a change rather than a state.
	subject() string
	// apply writes the mutation to the projections. It reports false
	// when they already held something newer and were left alone.
	apply(ctx context.Context, a *applier) (bool, error)
}

// User is a GitHub account as it appears in an event.
type User struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	// Type is "User", "Bot" or "Organization".
	Type string `json:"type,omitempty"`
}

// IsBot reports whether the account is a bot.
func (u *User) IsBot() bool { return u.Type == "Bot" }

// Installation is an installation of the App on an account.
type Installation struct {
	ID                  int64      `json:"id"`
	App                 string     `json:"app"`
	Account             User       `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at,omitempty"`
}

// InstallationUpserted records an installation as it is now.
type InstallationUpserted struct {
	Installation Installation `json:"installation"`
}

// Kind implements Mutation.
func (*InstallationUpserted) Kind() Kind { return KindInstallationUpserted }

func (*InstallationUpserted) thread() (int64, int) { return 0, 0 }
func (*InstallationUpserted) subject() string      { return "" }

// InstallationRemoved records that the App was uninstalled. Its
// repositories leave scope.
type InstallationRemoved struct {
	ID int64 `json:"id"`
}

// Kind implements Mutation.
func (*InstallationRemoved) Kind() Kind { return KindInstallationRemoved }

func (*InstallationRemoved) thread() (int64, int) { return 0, 0 }
func (*InstallationRemoved) subject() string      { return "" }

// Repo is a repository as it is now.
type Repo struct {
	ID             int64  `json:"id"`
	Owner          User   `json:"owner"`
	Name           string `json:"name"`
	InstallationID int64  `json:"installation_id"`
	Private        bool   `json:"private"`
	Archived       bool   `json:"archived"`
	Fork           bool   `json:"fork"`
	DefaultBranch  string `json:"default_branch,omitempty"`
	// InScope is the caller's reading of lore.hcl for this repository at
	// the time of the event.
	InScope bool `json:"in_scope"`
}

// RepoUpserted records a repository as it is now, including whether it
// is in scope.
type RepoUpserted struct {
	Repo Repo `json:"repo"`
}

// Kind implements Mutation.
func (*RepoUpserted) Kind() Kind { return KindRepoUpserted }

func (m *RepoUpserted) thread() (int64, int) { return m.Repo.ID, 0 }
func (*RepoUpserted) subject() string        { return "" }

// RepoRemoved records that a repository is gone from the installation:
// deleted, transferred away or deselected. It leaves scope.
type RepoRemoved struct {
	ID int64 `json:"id"`
}

// Kind implements Mutation.
func (*RepoRemoved) Kind() Kind { return KindRepoRemoved }

func (m *RepoRemoved) thread() (int64, int) { return m.ID, 0 }
func (*RepoRemoved) subject() string        { return "" }

// RepoPurged records that a repository's threads were removed, after it
// had been out of scope for the grace period. Applying it deletes every
// thread-bearing row of the repository and the payloads of the events
// that built them, so a rebuild cannot bring them back.
type RepoPurged struct {
	ID int64 `json:"id"`
}

// Kind implements Mutation.
func (*RepoPurged) Kind() Kind { return KindRepoPurged }

func (m *RepoPurged) thread() (int64, int) { return m.ID, 0 }
func (*RepoPurged) subject() string        { return "" }

// Thread states.
const (
	StateOpen   = "open"
	StateClosed = "closed"
	StateMerged = "merged"
)

// Label is a label on a thread or defined in a repository. A thread
// keeps the name and colour; the description belongs to the definition.
type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Description string `json:"description,omitempty"`
}

// Reviewer kinds.
const (
	ReviewerUser = "user"
	ReviewerTeam = "team"
)

// ReviewRequest is one outstanding request for review.
type ReviewRequest struct {
	// Kind is ReviewerUser or ReviewerTeam.
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	// Name is the login, or the team's slug.
	Name string `json:"name"`
}

// File is one changed file of a pull request. It never carries the patch
// (ADR-0008).
type File struct {
	Path         string `json:"path"`
	Status       string `json:"status,omitempty"`
	PreviousPath string `json:"previous_path,omitempty"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
}

// Activity is something that happened to a thread other than someone
// writing on it. It becomes a timeline row.
type Activity struct {
	// Kind is the activity: opened, closed, reopened, merged,
	// head_changed, ready_for_review, converted_to_draft,
	// review_requested, review_request_removed, labeled, unlabeled,
	// assigned, unassigned, edited.
	Kind string `json:"kind"`
	// Subject is what it was about: a label, a reviewer, a commit.
	Subject string `json:"subject,omitempty"`
}

// Thread is a pull request's own fields, the ones every observation of
// it carries.
type Thread struct {
	RepoID int64 `json:"repo_id"`
	Number int   `json:"number"`
	// ThreadKind is a pull request or an issue. Empty is a pull request:
	// every event recorded before issues were has none, and a pull
	// request's payload stays as it was.
	ThreadKind ThreadKind `json:"kind,omitempty"`

	NodeID string `json:"node_id,omitempty"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	// StateReason is why an issue is in its state, lowercased from
	// GitHub (completed, not_planned, duplicate, reopened). A pull
	// request has none.
	StateReason string `json:"state_reason,omitempty"`
	Author      *User  `json:"author,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	Draft       bool   `json:"draft"`
	BaseRef     string `json:"base_ref"`
	BaseSHA     string `json:"base_sha"`
	HeadRef     string `json:"head_ref"`
	HeadSHA     string `json:"head_sha"`

	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
	MergedAt  *time.Time `json:"merged_at,omitempty"`
	MergedBy  *User      `json:"merged_by,omitempty"`
	// HeadChangedAt is when the head commit was pushed, when the source
	// knows it.
	HeadChangedAt *time.Time `json:"head_changed_at,omitempty"`
}

// ThreadKind is what a thread is. A repository numbers its pull requests
// and issues in one sequence, so a number is one or the other.
type ThreadKind string

// The kinds of thread.
const (
	ThreadPull  ThreadKind = "pull"
	ThreadIssue ThreadKind = "issue"
)

// Of returns the thread's kind, a pull request when none is recorded.
func (t *Thread) Of() ThreadKind {
	if t.ThreadKind == "" {
		return ThreadPull
	}
	return t.ThreadKind
}

// IsIssue reports whether the thread is an issue.
func (t *Thread) IsIssue() bool { return t.Of() == ThreadIssue }

// ThreadSynced records a pull request or an issue as a sync read it: complete. Every
// field replaces what is stored, and an empty value means empty, not
// unknown.
//
// It is applied only if it is not older than what is stored: its
// UpdatedAt is later, or equal with an observation that is not earlier.
type ThreadSynced struct {
	Thread

	CommentsCount int `json:"comments_count"`
	Additions     int `json:"additions"`
	Deletions     int `json:"deletions"`
	ChangedFiles  int `json:"changed_files"`

	// Mergeable, ReviewDecision and ChecksState are GitHub's computed
	// answers, in its own words. Empty means it gave none.
	Mergeable      string `json:"mergeable,omitempty"`
	ReviewDecision string `json:"review_decision,omitempty"`
	ChecksState    string `json:"checks_state,omitempty"`

	Labels         []Label         `json:"labels"`
	ReviewRequests []ReviewRequest `json:"review_requests"`
	Assignees      []User          `json:"assignees"`
	Files          []File          `json:"files"`
}

// Kind implements Mutation.
func (*ThreadSynced) Kind() Kind { return KindThreadSynced }

func (m *ThreadSynced) thread() (int64, int) { return m.RepoID, m.Number }
func (m *ThreadSynced) subject() string      { return fmt.Sprintf("thread:%d/%d", m.RepoID, m.Number) }

// normalize puts the sets in a fixed order, so two reads of the same
// state encode to the same bytes and so have the same digest.
func (m *ThreadSynced) normalize() {
	slices.SortFunc(m.Labels, func(a, b Label) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(m.ReviewRequests, func(a, b ReviewRequest) int {
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	slices.SortFunc(m.Assignees, func(a, b User) int { return int(a.ID - b.ID) })
	slices.SortFunc(m.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
}

// ThreadHinted records a pull request as a webhook payload showed it. A
// webhook knows less than a sync does, so the fields a payload may lack
// are pointers, and nil means "leave what is stored".
//
// It is applied under the same rule as ThreadSynced. When it moves the
// head, what was computed for the old head (mergeability, the review
// decision, the checks and the changed files) is cleared until the next
// sync. Its Activity is recorded whether or not it is applied.
type ThreadHinted struct {
	Thread

	CommentsCount *int `json:"comments_count,omitempty"`
	Additions     *int `json:"additions,omitempty"`
	Deletions     *int `json:"deletions,omitempty"`
	ChangedFiles  *int `json:"changed_files,omitempty"`

	// Labels, ReviewRequests and Assignees replace the stored sets when
	// not nil.
	Labels         *[]Label         `json:"labels,omitempty"`
	ReviewRequests *[]ReviewRequest `json:"review_requests,omitempty"`
	Assignees      *[]User          `json:"assignees,omitempty"`

	Activity []Activity `json:"activity,omitempty"`
}

// Kind implements Mutation.
func (*ThreadHinted) Kind() Kind { return KindThreadHinted }

func (m *ThreadHinted) thread() (int64, int) { return m.RepoID, m.Number }
func (*ThreadHinted) subject() string        { return "" }

// Entry kinds.
const (
	EntryComment       = "comment"
	EntryReview        = "review"
	EntryReviewComment = "review_comment"
)

// ReviewDismissed is the state of a review that was dismissed. A
// dismissed review does not come back.
const ReviewDismissed = "DISMISSED"

// Entry is something a person wrote on a thread: an issue comment, a
// review or a review comment.
type Entry struct {
	// Kind is EntryComment, EntryReview or EntryReviewComment.
	Kind string `json:"kind"`
	// ID is GitHub's database id (fullDatabaseId in GraphQL).
	ID     int64  `json:"id"`
	RepoID int64  `json:"repo_id"`
	Number int    `json:"number"`
	NodeID string `json:"node_id,omitempty"`
	Author *User  `json:"author,omitempty"`
	Body   string `json:"body"`
	// State is a review's state.
	State string `json:"state,omitempty"`
	// CommitSHA is the commit a review or review comment was made on.
	CommitSHA string `json:"commit_sha,omitempty"`

	ReviewID     *int64 `json:"review_id,omitempty"`
	InReplyToID  *int64 `json:"in_reply_to_id,omitempty"`
	Path         string `json:"path,omitempty"`
	Side         string `json:"side,omitempty"`
	Line         *int   `json:"line,omitempty"`
	StartLine    *int   `json:"start_line,omitempty"`
	StartSide    string `json:"start_side,omitempty"`
	OriginalLine *int   `json:"original_line,omitempty"`
	DiffHunk     string `json:"diff_hunk,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when it was last edited. A review has no such time on
	// GitHub, and carries the time it was submitted.
	UpdatedAt time.Time `json:"updated_at"`
}

func entrySubject(kind string, id int64) string { return fmt.Sprintf("entry:%s/%d", kind, id) }

// EntryUpserted records an entry as it is now. It is applied only if it
// is not older than what is stored, the entry has not been deleted, and
// it would not bring a dismissed review back.
type EntryUpserted struct {
	Entry Entry `json:"entry"`
}

// Kind implements Mutation.
func (*EntryUpserted) Kind() Kind { return KindEntryUpserted }

func (m *EntryUpserted) thread() (int64, int) { return m.Entry.RepoID, m.Entry.Number }
func (m *EntryUpserted) subject() string      { return entrySubject(m.Entry.Kind, m.Entry.ID) }

// ThreadRemoved records a thread that left its repository: an issue
// deleted, or transferred to another repository. The thread, everything
// written on it and its timeline leave the store. A repository does not
// reuse a number, so a removal is final: a tombstone keeps a late hint
// or sync from bringing the thread back.
type ThreadRemoved struct {
	RepoID int64 `json:"repo_id"`
	Number int   `json:"number"`
	// Reason is why: "deleted" or "transferred".
	Reason string `json:"reason"`
}

// Kind implements Mutation.
func (*ThreadRemoved) Kind() Kind { return KindThreadRemoved }

func (m *ThreadRemoved) thread() (int64, int) { return m.RepoID, m.Number }
func (*ThreadRemoved) subject() string        { return "" }

// EntryDeleted records that an entry was deleted on GitHub. The row is
// emptied and kept as a tombstone, so a late EntryUpserted cannot bring
// the entry back.
type EntryDeleted struct {
	EntryKind string `json:"entry_kind"`
	ID        int64  `json:"id"`
	RepoID    int64  `json:"repo_id"`
	Number    int    `json:"number"`
}

// Kind implements Mutation.
func (*EntryDeleted) Kind() Kind { return KindEntryDeleted }

func (m *EntryDeleted) thread() (int64, int) { return m.RepoID, m.Number }
func (m *EntryDeleted) subject() string      { return entrySubject(m.EntryKind, m.ID) }

// LabelUpserted records a repository's label definition. PreviousName is
// set when the label was renamed.
type LabelUpserted struct {
	RepoID       int64  `json:"repo_id"`
	Label        Label  `json:"label"`
	PreviousName string `json:"previous_name,omitempty"`
}

// Kind implements Mutation.
func (*LabelUpserted) Kind() Kind { return KindLabelUpserted }

func (m *LabelUpserted) thread() (int64, int) { return m.RepoID, 0 }
func (*LabelUpserted) subject() string        { return "" }

// LabelDeleted records that a repository's label was deleted.
type LabelDeleted struct {
	RepoID int64  `json:"repo_id"`
	Name   string `json:"name"`
}

// Kind implements Mutation.
func (*LabelDeleted) Kind() Kind { return KindLabelDeleted }

func (m *LabelDeleted) thread() (int64, int) { return m.RepoID, 0 }
func (*LabelDeleted) subject() string        { return "" }

// Team is an organisation's team.
type Team struct {
	ID      int64  `json:"id"`
	OwnerID int64  `json:"owner_id"`
	Slug    string `json:"slug"`
	Name    string `json:"name,omitempty"`
}

// TeamUpserted records a team as it is now.
type TeamUpserted struct {
	Team Team `json:"team"`
}

// Kind implements Mutation.
func (*TeamUpserted) Kind() Kind { return KindTeamUpserted }

func (*TeamUpserted) thread() (int64, int) { return 0, 0 }
func (*TeamUpserted) subject() string      { return "" }

// TeamDeleted records that a team was deleted.
type TeamDeleted struct {
	ID int64 `json:"id"`
}

// Kind implements Mutation.
func (*TeamDeleted) Kind() Kind { return KindTeamDeleted }

func (*TeamDeleted) thread() (int64, int) { return 0, 0 }
func (*TeamDeleted) subject() string      { return "" }

// TeamMembersSet replaces a team's members, from a full listing.
type TeamMembersSet struct {
	Team    Team   `json:"team"`
	Members []User `json:"members"`
}

// Kind implements Mutation.
func (*TeamMembersSet) Kind() Kind { return KindTeamMembersSet }

func (*TeamMembersSet) thread() (int64, int) { return 0, 0 }
func (m *TeamMembersSet) subject() string    { return fmt.Sprintf("team_members:%d", m.Team.ID) }

// TeamMemberChanged records one person joining or leaving a team.
type TeamMemberChanged struct {
	Team   Team `json:"team"`
	Member User `json:"member"`
	// Removed is true when the person left.
	Removed bool `json:"removed,omitempty"`
}

// Kind implements Mutation.
func (*TeamMemberChanged) Kind() Kind { return KindTeamMemberChanged }

func (*TeamMemberChanged) thread() (int64, int) { return 0, 0 }
func (*TeamMemberChanged) subject() string      { return "" }

// Noted records a delivery lore has no projection for yet, such as an
// issue event. Nothing is applied: the payload is kept in the log so a
// later build can use it.
type Noted struct {
	Event   string          `json:"event"`
	Action  string          `json:"action,omitempty"`
	RepoID  int64           `json:"repo_id,omitempty"`
	Number  int             `json:"number,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Kind implements Mutation.
func (*Noted) Kind() Kind { return KindNoted }

func (m *Noted) thread() (int64, int) { return m.RepoID, m.Number }
func (*Noted) subject() string        { return "" }

// mutations makes an empty mutation of each kind, to decode a stored
// payload into.
var mutations = map[Kind]func() Mutation{
	KindInstallationUpserted: func() Mutation { return new(InstallationUpserted) },
	KindInstallationRemoved:  func() Mutation { return new(InstallationRemoved) },
	KindRepoUpserted:         func() Mutation { return new(RepoUpserted) },
	KindRepoRemoved:          func() Mutation { return new(RepoRemoved) },
	KindRepoPurged:           func() Mutation { return new(RepoPurged) },
	KindThreadSynced:         func() Mutation { return new(ThreadSynced) },
	KindThreadHinted:         func() Mutation { return new(ThreadHinted) },
	KindThreadRemoved:        func() Mutation { return new(ThreadRemoved) },
	KindEntryUpserted:        func() Mutation { return new(EntryUpserted) },
	KindEntryDeleted:         func() Mutation { return new(EntryDeleted) },
	KindLabelUpserted:        func() Mutation { return new(LabelUpserted) },
	KindLabelDeleted:         func() Mutation { return new(LabelDeleted) },
	KindTeamUpserted:         func() Mutation { return new(TeamUpserted) },
	KindTeamDeleted:          func() Mutation { return new(TeamDeleted) },
	KindTeamMembersSet:       func() Mutation { return new(TeamMembersSet) },
	KindTeamMemberChanged:    func() Mutation { return new(TeamMemberChanged) },
	KindNoted:                func() Mutation { return new(Noted) },
}

// decodeMutation turns a stored kind and payload back into a Mutation.
func decodeMutation(kind Kind, payload []byte) (Mutation, error) {
	newMutation, ok := mutations[kind]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	m := newMutation()
	if err := json.Unmarshal(payload, m); err != nil {
		return nil, fmt.Errorf("decode %s payload: %w", kind, err)
	}
	return m, nil
}
