package fakegithub

import (
	"strconv"
)

// GraphQL field names the answers repeat.
const (
	keyRepository  = "repository"
	keyPullRequest = "pullRequest"
	keyNodes       = "nodes"
	keyPageInfo    = "pageInfo"
	keyIssue       = "issue"
	// errNotFound is the type of GitHub's GraphQL error for a node that
	// does not exist or cannot be seen.
	errNotFound = "NOT_FOUND"
)

// connection is a GraphQL connection read by its nodes.
type connection[T any] struct {
	Nodes []T `json:"nodes"`
}

// total is a GraphQL connection read by its count.
type total struct {
	TotalCount int `json:"totalCount"`
}

// repoRef is the repository a pull request belongs to.
type repoRef struct {
	DatabaseID int64    `json:"databaseId"`
	Name       string   `json:"name"`
	Owner      ownerRef `json:"owner"`
}

type ownerRef struct {
	Login string `json:"login"`
}

func newRepoRef(repo *Repo) repoRef {
	return repoRef{DatabaseID: repo.ID, Name: repo.Name, Owner: ownerRef{Login: repo.Owner}}
}

// prNode is a pull request as every GraphQL operation returns it.
type prNode struct {
	ID                 string                        `json:"id"`
	FullDatabaseID     string                        `json:"fullDatabaseId"`
	Number             int                           `json:"number"`
	Title              string                        `json:"title"`
	Body               string                        `json:"body"`
	State              string                        `json:"state"`
	IsDraft            bool                          `json:"isDraft"`
	Locked             bool                          `json:"locked"`
	CreatedAt          string                        `json:"createdAt"`
	UpdatedAt          string                        `json:"updatedAt"`
	ClosedAt           any                           `json:"closedAt"`
	MergedAt           any                           `json:"mergedAt"`
	Author             any                           `json:"author"`
	MergedBy           any                           `json:"mergedBy"`
	BaseRefName        string                        `json:"baseRefName"`
	BaseRefOid         string                        `json:"baseRefOid"`
	HeadRefName        string                        `json:"headRefName"`
	HeadRefOid         string                        `json:"headRefOid"`
	Additions          int                           `json:"additions"`
	Deletions          int                           `json:"deletions"`
	ChangedFiles       int                           `json:"changedFiles"`
	TotalCommentsCount int                           `json:"totalCommentsCount"`
	Mergeable          string                        `json:"mergeable"`
	ReviewDecision     any                           `json:"reviewDecision"`
	Labels             connection[labelNode]         `json:"labels"`
	Assignees          connection[assigneeNode]      `json:"assignees"`
	ReviewRequests     connection[reviewRequestNode] `json:"reviewRequests"`
	LatestReviews      connection[reviewNode]        `json:"latestReviews"`
	Comments           total                         `json:"comments"`
	Reviews            total                         `json:"reviews"`
	Commits            connection[commitNode]        `json:"commits"`
	Files              filesConnection               `json:"files"`
	Repository         repoRef                       `json:"repository"`
}

type labelNode struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description any    `json:"description"`
}

type assigneeNode struct {
	DatabaseID int64  `json:"databaseId"`
	Login      string `json:"login"`
	Name       any    `json:"name"`
	AvatarURL  string `json:"avatarUrl"`
}

type reviewRequestNode struct {
	RequestedReviewer reviewerNode `json:"requestedReviewer"`
}

// reviewerNode is a requested reviewer: a User with its login or a Team
// with its slug.
type reviewerNode struct {
	Typename   string `json:"__typename"`
	DatabaseID int64  `json:"databaseId"`
	Login      string `json:"login,omitempty"`
	Slug       string `json:"slug,omitempty"`
}

type reviewNode struct {
	ID             string   `json:"id"`
	FullDatabaseID string   `json:"fullDatabaseId"`
	State          string   `json:"state"`
	Body           string   `json:"body"`
	SubmittedAt    any      `json:"submittedAt"`
	Author         any      `json:"author"`
	Commit         *oidNode `json:"commit"`
}

type oidNode struct {
	Oid string `json:"oid"`
}

type commitNode struct {
	Commit headCommit `json:"commit"`
}

type headCommit struct {
	Oid               string      `json:"oid"`
	CommittedDate     string      `json:"committedDate"`
	StatusCheckRollup *rollupNode `json:"statusCheckRollup"`
}

type rollupNode struct {
	State string `json:"state"`
}

type fileNode struct {
	Path       string `json:"path"`
	Additions  int    `json:"additions"`
	Deletions  int    `json:"deletions"`
	ChangeType string `json:"changeType"`
}

type filesConnection struct {
	Nodes    []fileNode `json:"nodes"`
	PageInfo pageInfo   `json:"pageInfo"`
}

func avatarURL(u User) string {
	return "https://avatars.githubusercontent.com/u/" + strconv.FormatInt(u.ID, 10) + "?v=4"
}

// actorNode is a GraphQL Actor: a User, which has a name, or a Bot, which
// has none. A zero User is a deleted account, which GitHub writes as
// null.
func actorNode(u User) any {
	if u.Login == "" {
		return nil
	}
	typ := userType(u)
	node := map[string]any{"__typename": typ, keyLogin: u.Login, "avatarUrl": avatarURL(u), "databaseId": u.ID}
	if typ == TypeUser {
		node[keyName] = stringOrNil(u.Name)
	}
	return node
}

// filesPage is one page of a pull request's files.
func filesPage(pr *PR, page window) filesConnection {
	nodes := make([]fileNode, 0, page.hi-page.lo)
	for i := range pr.Files[page.lo:page.hi] {
		f := &pr.Files[page.lo+i]
		nodes = append(nodes, fileNode{Path: f.Path, Additions: f.Additions, Deletions: f.Deletions, ChangeType: f.Status})
	}
	return filesConnection{Nodes: nodes, PageInfo: page.pageInfo()}
}

func reviewNodes(reviews []*Review) []reviewNode {
	nodes := make([]reviewNode, 0, len(reviews))
	for _, rv := range reviews {
		node := reviewNode{
			ID: nodeID(rv.NodeID, "PRR_", rv.ID), FullDatabaseID: strconv.FormatInt(rv.ID, 10),
			State: rv.State, Body: rv.Body, SubmittedAt: timeOrNil(&rv.SubmittedAt), Author: actorNode(rv.Author),
		}
		if rv.CommitSHA != "" {
			node.Commit = &oidNode{Oid: rv.CommitSHA}
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func reviewRequestNodes(pr *PR) []reviewRequestNode {
	nodes := make([]reviewRequestNode, 0, len(pr.RequestedUsers)+len(pr.RequestedTeams))
	for _, u := range pr.RequestedUsers {
		nodes = append(nodes, reviewRequestNode{reviewerNode{Typename: TypeUser, DatabaseID: u.ID, Login: u.Login}})
	}
	for i := range pr.RequestedTeams {
		t := &pr.RequestedTeams[i]
		nodes = append(nodes, reviewRequestNode{reviewerNode{Typename: "Team", DatabaseID: t.ID, Slug: t.Slug}})
	}
	return nodes
}

// prNodeLocked is pr as GraphQL returns it, with the first page of its
// files. s.mu is held.
func (s *Server) prNodeLocked(repo *Repo, pr *PR) *prNode {
	node := &prNode{
		ID: pr.nodeID(), FullDatabaseID: strconv.FormatInt(pr.databaseID(), 10), Number: pr.Number,
		Title: pr.Title, Body: pr.Body, State: pr.state(), IsDraft: pr.Draft, Locked: pr.Locked,
		CreatedAt: formatTime(pr.CreatedAt), UpdatedAt: formatTime(pr.UpdatedAt),
		ClosedAt: timeOrNil(pr.ClosedAt), MergedAt: timeOrNil(pr.MergedAt),
		Author:      actorNode(pr.Author),
		BaseRefName: pr.BaseRef, BaseRefOid: pr.BaseSHA, HeadRefName: pr.HeadRef, HeadRefOid: pr.HeadSHA,
		Additions: pr.Additions, Deletions: pr.Deletions, ChangedFiles: len(pr.Files),
		TotalCommentsCount: len(pr.Comments) + len(pr.ReviewComments),
		Mergeable:          orDefault(pr.Mergeable, MergeableUnknown),
		ReviewDecision:     stringOrNil(pr.ReviewDecision),
		Comments:           total{TotalCount: len(pr.Comments)},
		Reviews:            total{TotalCount: len(pr.visibleReviews())},
		Repository:         newRepoRef(repo),
	}
	if pr.MergedBy != nil {
		node.MergedBy = actorNode(*pr.MergedBy)
	}
	node.Labels.Nodes = make([]labelNode, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		node.Labels.Nodes = append(node.Labels.Nodes, labelNode{Name: l.Name, Color: l.Color, Description: stringOrNil(l.Description)})
	}
	node.Assignees.Nodes = make([]assigneeNode, 0, len(pr.Assignees))
	for _, u := range pr.Assignees {
		node.Assignees.Nodes = append(node.Assignees.Nodes,
			assigneeNode{DatabaseID: u.ID, Login: u.Login, Name: stringOrNil(u.Name), AvatarURL: avatarURL(u)})
	}
	node.ReviewRequests.Nodes = reviewRequestNodes(pr)
	node.LatestReviews.Nodes = reviewNodes(pr.latestReviews())

	head := headCommit{Oid: pr.HeadSHA, CommittedDate: formatTime(pr.HeadCommittedAt)}
	if pr.ChecksState != "" {
		head.StatusCheckRollup = &rollupNode{State: pr.ChecksState}
	}
	node.Commits.Nodes = []commitNode{{Commit: head}}

	first := window{hi: min(s.filesPageSize, len(pr.Files)), limit: len(pr.Files)}
	node.Files = filesPage(pr, first)
	return node
}
