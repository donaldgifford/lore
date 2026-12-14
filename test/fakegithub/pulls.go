package fakegithub

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Pull request states, as GraphQL names them. A webhook payload and the
// REST API say "open" or "closed" with a merged flag instead.
const (
	StateOpen   = "OPEN"
	StateClosed = "CLOSED"
	StateMerged = "MERGED"
)

// Review states, as GraphQL and the REST API name them. A webhook payload
// carries them in lower case.
const (
	ReviewApproved         = "APPROVED"
	ReviewChangesRequested = "CHANGES_REQUESTED"
	ReviewCommented        = "COMMENTED"
	ReviewDismissed        = "DISMISSED"
	ReviewPending          = "PENDING"
)

// Mergeable states.
const (
	MergeableYes      = "MERGEABLE"
	MergeableConflict = "CONFLICTING"
	MergeableUnknown  = "UNKNOWN"
)

// PR is one pull request in a repository the fake serves.
type PR struct {
	// RepoID and Number identify the pull request.
	RepoID int64
	Number int
	// NodeID is the GraphQL id and DatabaseID the REST one. Left zero,
	// they are derived from RepoID and Number.
	NodeID     string
	DatabaseID int64
	Title      string
	Body       string
	// State is StateOpen, StateClosed or StateMerged; empty means open.
	State  string
	Draft  bool
	Locked bool
	// Author is who opened it; a zero User is a deleted account, which
	// GitHub reports as null.
	Author   User
	MergedBy *User
	BaseRef  string
	BaseSHA  string
	HeadRef  string
	HeadSHA  string
	// HeadCommittedAt is the head commit's committed date.
	HeadCommittedAt time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ClosedAt        *time.Time
	MergedAt        *time.Time
	Additions       int
	Deletions       int
	// Mergeable is MergeableYes, MergeableConflict or MergeableUnknown;
	// empty means unknown.
	Mergeable string
	// ReviewDecision is "", APPROVED, CHANGES_REQUESTED or
	// REVIEW_REQUIRED; empty is reported as null.
	ReviewDecision string
	// ChecksState is the head commit's statusCheckRollup state (SUCCESS,
	// FAILURE, PENDING, ERROR or EXPECTED); empty is a commit with no
	// checks, whose rollup is null.
	ChecksState    string
	Labels         []Label
	Assignees      []User
	RequestedUsers []User
	RequestedTeams []Team
	// Files are the changed files; changedFiles is their number.
	Files []File
	// DiffTooLarge makes GitHub refuse the diff media type for the pull
	// request, as it does past its size limits. The files listing still
	// answers.
	DiffTooLarge bool
	// Reviews, Comments and ReviewComments are served oldest first, in
	// the order given.
	Reviews        []Review
	Comments       []Comment
	ReviewComments []ReviewComment
}

// Label is a repository label.
type Label struct {
	Name        string
	Color       string
	Description string
}

// Team is an organisation's team.
type Team struct {
	ID int64
	// Org is the organisation's login.
	Org     string
	Slug    string
	Name    string
	Members []User
}

// File is one changed file of a pull request.
type File struct {
	Path string
	// Status is GraphQL's changeType: ADDED, MODIFIED, DELETED, RENAMED,
	// COPIED or CHANGED.
	Status string
	// PreviousPath is the path a renamed file had.
	PreviousPath string
	Additions    int
	Deletions    int
	// Patch is the file's hunks, from the first "@@" line. Empty is a
	// file GitHub gives no patch for: a binary, or one too large.
	Patch string
}

// Review is one review of a pull request.
type Review struct {
	ID int64
	// NodeID is derived from ID when empty.
	NodeID string
	Author User
	// State is one of the Review constants. A pending review is its
	// author's alone: the fake leaves it out of every listing and count,
	// as GitHub does for an installation token.
	State       string
	Body        string
	CommitSHA   string
	SubmittedAt time.Time
}

// Comment is one issue comment on a pull request's conversation.
type Comment struct {
	ID int64
	// NodeID is derived from ID when empty.
	NodeID    string
	Author    User
	Body      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ReviewComment is one comment on a pull request's diff.
type ReviewComment struct {
	ID int64
	// NodeID is derived from ID when empty.
	NodeID string
	// ReviewID is the review the comment belongs to and InReplyToID the
	// comment it answers; zero is none.
	ReviewID    int64
	InReplyToID int64
	Author      User
	Body        string
	Path        string
	// Side and StartSide are "LEFT" or "RIGHT"; StartSide is empty for a
	// comment on one line.
	Side      string
	StartSide string
	DiffHunk  string
	CommitSHA string
	// Line is zero for an outdated comment and StartLine for a comment on
	// one line; both are then reported as null.
	Line         int
	StartLine    int
	OriginalLine int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// pullKey identifies a pull request.
type pullKey struct {
	repoID int64
	number int
}

func (pr *PR) key() pullKey { return pullKey{repoID: pr.RepoID, number: pr.Number} }

// state is the pull request's state, open by default.
func (pr *PR) state() string { return orDefault(pr.State, StateOpen) }

// restState is the state a webhook payload and the REST API report.
func (pr *PR) restState() string {
	if pr.state() == StateOpen {
		return "open"
	}
	return "closed"
}

// databaseID is DatabaseID, or an id derived from the repository and the
// number.
func (pr *PR) databaseID() int64 {
	if pr.DatabaseID != 0 {
		return pr.DatabaseID
	}
	return pr.RepoID*1_000_000 + int64(pr.Number)
}

func (pr *PR) nodeID() string {
	return nodeID(pr.NodeID, "PR_", pr.databaseID())
}

// visibleReviews are the reviews an installation token sees: all but the
// pending ones.
func (pr *PR) visibleReviews() []*Review {
	out := make([]*Review, 0, len(pr.Reviews))
	for i := range pr.Reviews {
		if pr.Reviews[i].State != ReviewPending {
			out = append(out, &pr.Reviews[i])
		}
	}
	return out
}

// latestReviews is the latest visible review of each author, oldest
// first.
func (pr *PR) latestReviews() []*Review {
	reviews := pr.visibleReviews()
	slices.SortStableFunc(reviews, func(a, b *Review) int { return a.SubmittedAt.Compare(b.SubmittedAt) })
	latest := make(map[string]int, len(reviews))
	for i, rv := range reviews {
		latest[strings.ToLower(rv.Author.Login)] = i
	}
	out := make([]*Review, 0, len(latest))
	for i, rv := range reviews {
		if latest[strings.ToLower(rv.Author.Login)] == i {
			out = append(out, rv)
		}
	}
	return out
}

// nodeID is an explicit GraphQL node id, or one made of a prefix and the
// database id.
func nodeID(explicit, prefix string, id int64) string {
	if explicit != "" {
		return explicit
	}
	return prefix + strconv.FormatInt(id, 10)
}

// userType is a user's type; see User.Type.
func userType(u User) string {
	switch {
	case u.Type != "":
		return u.Type
	case strings.HasSuffix(u.Login, "[bot]"):
		return TypeBot
	}
	return TypeUser
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

func cloneTeams(teams []Team) []Team {
	out := slices.Clone(teams)
	for i := range out {
		out[i].Members = slices.Clone(out[i].Members)
	}
	return out
}

// clonePR is a copy of pr that shares nothing with it.
func clonePR(pr *PR) *PR {
	c := *pr
	c.MergedBy = clonePtr(pr.MergedBy)
	c.ClosedAt = clonePtr(pr.ClosedAt)
	c.MergedAt = clonePtr(pr.MergedAt)
	c.Labels = slices.Clone(pr.Labels)
	c.Assignees = slices.Clone(pr.Assignees)
	c.RequestedUsers = slices.Clone(pr.RequestedUsers)
	c.RequestedTeams = cloneTeams(pr.RequestedTeams)
	c.Files = slices.Clone(pr.Files)
	c.Reviews = slices.Clone(pr.Reviews)
	c.Comments = slices.Clone(pr.Comments)
	c.ReviewComments = slices.Clone(pr.ReviewComments)
	return &c
}

// SetPulls replaces every pull request.
func (s *Server) SetPulls(prs ...PR) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls = make(map[pullKey]*PR, len(prs))
	for i := range prs {
		s.pulls[prs[i].key()] = clonePR(&prs[i])
	}
}

// PutPull inserts a pull request, or replaces the one with its RepoID and
// Number.
//
//nolint:gocritic // pr is taken by value because the fake keeps its own copy, like SetPulls.
func (s *Server) PutPull(pr PR) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls[pr.key()] = clonePR(&pr)
}

// UpdatePull changes one pull request in place: fn runs under the fake's
// lock, so it must not call the Server. It reports whether the pull
// request exists; fn is not called when it does not.
func (s *Server) UpdatePull(repoID int64, number int, fn func(*PR)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := pullKey{repoID: repoID, number: number}
	pr, ok := s.pulls[key]
	if !ok {
		return false
	}
	fn(pr)
	if pr.key() != key {
		delete(s.pulls, key)
		s.pulls[pr.key()] = pr
	}
	return true
}

// Pull returns a copy of one pull request.
func (s *Server) Pull(repoID int64, number int) (PR, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pr, ok := s.pulls[pullKey{repoID: repoID, number: number}]
	if !ok {
		return PR{}, false
	}
	return *clonePR(pr), true
}

// SetTeams replaces every organisation's teams.
func (s *Server) SetTeams(teams ...Team) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.teams = cloneTeams(teams)
}

// pullsOfLocked is a repository's pull requests in one of states (in any
// state when there are none), most recently updated first. s.mu is held.
func (s *Server) pullsOfLocked(repoID int64, states []string) []*PR {
	var out []*PR
	for key, pr := range s.pulls {
		if key.repoID == repoID && (len(states) == 0 || slices.Contains(states, pr.state())) {
			out = append(out, pr)
		}
	}
	slices.SortFunc(out, func(a, b *PR) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(b.Number, a.Number))
	})
	return out
}

// PullRef names a pull request.
type PullRef struct {
	RepoID int64
	Number int
}

// ReviewRequested is GitHub's answer to the search
// `is:pr is:open draft:false review-requested:<login>`: the open pull
// requests, drafts aside, whose review is requested from the person or
// from a team they are a member of. It is the list lore's "needs my
// review" is held to. The order is by repository and number.
func (s *Server) ReviewRequested(login string) []PullRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	member := make(map[int64]bool)
	for i := range s.teams {
		if slices.ContainsFunc(s.teams[i].Members, func(u User) bool { return strings.EqualFold(u.Login, login) }) {
			member[s.teams[i].ID] = true
		}
	}
	var out []PullRef
	for key, pr := range s.pulls {
		if (pr.State != "" && pr.State != StateOpen) || pr.Draft {
			continue
		}
		asked := slices.ContainsFunc(pr.RequestedUsers, func(u User) bool { return strings.EqualFold(u.Login, login) }) ||
			slices.ContainsFunc(pr.RequestedTeams, func(t Team) bool { return member[t.ID] })
		if asked {
			out = append(out, PullRef{RepoID: key.repoID, Number: key.number})
		}
	}
	slices.SortFunc(out, func(a, b PullRef) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.Number, b.Number))
	})
	return out
}
