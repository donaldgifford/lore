package fakegithub

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// The GraphQL operations over issues.
const (
	// OpIssue reads one issue.
	OpIssue = "Issue"
	// OpIssues pages a repository's issues, most recently updated first.
	OpIssues = "Issues"
)

// Issue state reasons, as GraphQL gives them.
const (
	ReasonCompleted  = "COMPLETED"
	ReasonNotPlanned = "NOT_PLANNED"
	ReasonReopened   = "REOPENED"
)

// Issue is one issue. A repository numbers its issues and pull requests
// in one sequence: the fake does not check that a number is used once.
type Issue struct {
	// RepoID and Number identify the issue.
	RepoID int64
	Number int
	// NodeID is the GraphQL id and DatabaseID the REST one. Left zero,
	// they are derived from RepoID and Number.
	NodeID     string
	DatabaseID int64
	Title      string
	Body       string
	// State is StateOpen or StateClosed; empty means open. StateReason
	// is one of the Reason constants, or empty for none.
	State       string
	StateReason string
	Locked      bool
	// Author is who opened it; a zero User is a deleted account.
	Author    User
	CreatedAt time.Time
	UpdatedAt time.Time
	ClosedAt  *time.Time
	Labels    []Label
	Assignees []User
	// Comments are served oldest first, in the order given.
	Comments []Comment
}

func (is *Issue) key() pullKey   { return pullKey{repoID: is.RepoID, number: is.Number} }
func (is *Issue) state() string  { return orDefault(is.State, StateOpen) }
func (is *Issue) nodeID() string { return nodeID(is.NodeID, "I_", is.databaseID()) }

func (is *Issue) databaseID() int64 {
	if is.DatabaseID != 0 {
		return is.DatabaseID
	}
	return is.RepoID*100_000 + int64(is.Number)
}

// cloneIssue is a copy of is that shares nothing with it.
func cloneIssue(is *Issue) *Issue {
	c := *is
	c.ClosedAt = clonePtr(is.ClosedAt)
	c.Labels = slices.Clone(is.Labels)
	c.Assignees = slices.Clone(is.Assignees)
	c.Comments = slices.Clone(is.Comments)
	return &c
}

// SetIssues replaces every issue.
func (s *Server) SetIssues(issues ...Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues = make(map[pullKey]*Issue, len(issues))
	for i := range issues {
		s.issues[issues[i].key()] = cloneIssue(&issues[i])
	}
}

// PutIssue inserts an issue, or replaces the one with its RepoID and
// Number.
//
//nolint:gocritic // is is taken by value because the fake keeps its own copy, like SetIssues.
func (s *Server) PutIssue(is Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues[is.key()] = cloneIssue(&is)
}

// UpdateIssue changes one issue in place: fn runs under the fake's lock,
// so it must not call the Server. It reports whether the issue exists.
func (s *Server) UpdateIssue(repoID int64, number int, fn func(*Issue)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	is, ok := s.issues[pullKey{repoID: repoID, number: number}]
	if ok {
		fn(is)
	}
	return ok
}

// DeleteIssue removes an issue, as deleting or transferring it does.
func (s *Server) DeleteIssue(repoID int64, number int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.issues, pullKey{repoID: repoID, number: number})
}

// GetIssue returns a copy of one issue.
func (s *Server) GetIssue(repoID int64, number int) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	is, ok := s.issues[pullKey{repoID: repoID, number: number}]
	if !ok {
		return Issue{}, false
	}
	return *cloneIssue(is), true
}

// issuesOfLocked are a repository's issues in the states asked for (all
// when none), most recently updated first. s.mu is held.
func (s *Server) issuesOfLocked(repoID int64, states []string) []*Issue {
	var out []*Issue
	for _, is := range s.issues {
		if is.RepoID == repoID && (len(states) == 0 || slices.Contains(states, is.state())) {
			out = append(out, is)
		}
	}
	slices.SortFunc(out, func(a, b *Issue) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(b.Number, a.Number))
	})
	return out
}

// issueNode is an issue as GraphQL returns it.
type issueNode struct {
	ID          string `json:"id"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	StateReason any    `json:"stateReason"`
	Locked      bool   `json:"locked"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	ClosedAt    any    `json:"closedAt"`
	Author      any    `json:"author"`
	Labels      struct {
		Nodes []labelNode `json:"nodes"`
	} `json:"labels"`
	Assignees struct {
		Nodes []assigneeNode `json:"nodes"`
	} `json:"assignees"`
	Comments   total   `json:"comments"`
	Repository repoRef `json:"repository"`
}

func newIssueNode(repo *Repo, is *Issue) *issueNode {
	node := &issueNode{
		ID: is.nodeID(), Number: is.Number, Title: is.Title, Body: is.Body,
		State: is.state(), StateReason: stringOrNil(is.StateReason), Locked: is.Locked,
		CreatedAt: formatTime(is.CreatedAt), UpdatedAt: formatTime(is.UpdatedAt), ClosedAt: timeOrNil(is.ClosedAt),
		Author: actorNode(is.Author), Comments: total{TotalCount: len(is.Comments)}, Repository: newRepoRef(repo),
	}
	node.Labels.Nodes = make([]labelNode, 0, len(is.Labels))
	for _, l := range is.Labels {
		node.Labels.Nodes = append(node.Labels.Nodes, labelNode{Name: l.Name, Color: l.Color, Description: stringOrNil(l.Description)})
	}
	node.Assignees.Nodes = make([]assigneeNode, 0, len(is.Assignees))
	for _, u := range is.Assignees {
		node.Assignees.Nodes = append(node.Assignees.Nodes,
			assigneeNode{DatabaseID: u.ID, Login: u.Login, Name: stringOrNil(u.Name), AvatarURL: avatarURL(u)})
	}
	return node
}

// issueLocked answers Issue: one issue, or null when the repository has
// none with that number. s.mu is held.
func (s *Server) issueLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	repo := s.repositoryLocked(w, tok, vars)
	if repo == nil {
		return
	}
	is, ok := s.issues[pullKey{repoID: repo.ID, number: vars.Number}]
	if !ok {
		s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{keyIssue: nil}}, graphqlError{
			Type: errNotFound, Path: []string{keyRepository, keyIssue},
			Message: fmt.Sprintf("Could not resolve to an Issue with the number of %d.", vars.Number),
		})
		return
	}
	s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{keyIssue: newIssueNode(repo, is)}})
}

// issuesLocked answers Issues: a page of a repository's issues in the
// states asked for, most recently updated first. s.mu is held.
func (s *Server) issuesLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	repo := s.repositoryLocked(w, tok, vars)
	if repo == nil {
		return
	}
	issues := s.issuesOfLocked(repo.ID, vars.States)
	page, ok := s.windowLocked(w, tok, vars, vars.First, len(issues), len(issues))
	if !ok {
		return
	}
	nodes := make([]*issueNode, 0, page.hi-page.lo)
	for _, is := range issues[page.lo:page.hi] {
		nodes = append(nodes, newIssueNode(repo, is))
	}
	s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{
		"issues": map[string]any{keyNodes: nodes, keyPageInfo: page.pageInfo()},
	}})
}
