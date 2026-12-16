package read

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
)

// pullFields is everything a sync needs of one pull request, in one
// query: its own fields, its sets, the latest review of each reviewer,
// what GitHub computes (mergeability, the review decision, the checks'
// roll-up) and the first page of its changed files.
const pullFields = `
fragment actor on Actor {
  __typename
  login
  avatarUrl
  ... on User { databaseId name }
  ... on Bot { databaseId }
  ... on Organization { databaseId }
  ... on Mannequin { databaseId }
}
fragment pull on PullRequest {
  id
  number
  title
  body
  state
  isDraft
  locked
  createdAt
  updatedAt
  closedAt
  mergedAt
  author { ...actor }
  mergedBy { ...actor }
  baseRefName
  baseRefOid
  headRefName
  headRefOid
  additions
  deletions
  changedFiles
  totalCommentsCount
  mergeable
  reviewDecision
  labels(first: 100) { nodes { name color description } }
  assignees(first: 100) { nodes { databaseId login name avatarUrl } }
  reviewRequests(first: 100) {
    nodes {
      requestedReviewer {
        __typename
        ... on User { databaseId login }
        ... on Bot { databaseId login }
        ... on Mannequin { databaseId login }
        ... on Team { databaseId slug }
      }
    }
  }
  latestReviews(first: 100) {
    nodes { id fullDatabaseId state body submittedAt author { ...actor } commit { oid } }
  }
  comments { totalCount }
  reviews { totalCount }
  commits(last: 1) { nodes { commit { oid committedDate statusCheckRollup { state } } } }
  files(first: ` + filesPage + `) {
    nodes { path additions deletions changeType }
    pageInfo { hasNextPage endCursor }
  }
  repository { databaseId name owner { login } }
}`

// issueFields is everything a sync needs of one issue: its own fields,
// why it was closed, its labels and assignees, and how many comments it
// has. It shares the actor fragment with pullFields.
const issueFields = `
fragment issue on Issue {
  id
  number
  title
  body
  state
  stateReason
  locked
  createdAt
  updatedAt
  closedAt
  author { ...actor }
  labels(first: 100) { nodes { name color description } }
  assignees(first: 100) { nodes { databaseId login name avatarUrl } }
  comments { totalCount }
  repository { databaseId name owner { login } }
}`

// actorFragment is the actor fragment alone, for queries without a pull
// request.
const actorFragment = `
fragment actor on Actor {
  __typename
  login
  avatarUrl
  ... on User { databaseId name }
  ... on Bot { databaseId }
  ... on Organization { databaseId }
  ... on Mannequin { databaseId }
}`

// filesPage is how many changed files the pull request query carries. A
// pull request with more has the rest read with ThreadFiles.
const filesPage = "100"

const (
	threadQuery = `query Thread($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { pullRequest(number: $number) { ...pull } }
  rateLimit { cost remaining resetAt }
}` + pullFields

	issueQuery = `query Issue($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issue(number: $number) { ...issue } }
  rateLimit { cost remaining resetAt }
}` + issueFields + actorFragment

	issuesQuery = `query Issues($owner: String!, $name: String!, $states: [IssueState!], $first: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    issues(states: $states, first: $first, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes { ...issue }
      pageInfo { hasNextPage endCursor }
    }
  }
  rateLimit { cost remaining resetAt }
}` + issueFields + actorFragment

	threadFilesQuery = `query ThreadFiles($owner: String!, $name: String!, $number: Int!, $after: String!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      files(first: ` + filesPage + `, after: $after) {
        nodes { path additions deletions changeType }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
  rateLimit { cost remaining resetAt }
}`

	pullsQuery = `query Pulls($owner: String!, $name: String!, $states: [PullRequestState!], $first: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: $states, first: $first, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes { ...pull }
      pageInfo { hasNextPage endCursor }
    }
  }
  rateLimit { cost remaining resetAt }
}` + pullFields

	updatedThreadsQuery = `query UpdatedThreads($q: String!, $first: Int!, $after: String) {
  search(type: ISSUE, query: $q, first: $first, after: $after) {
    issueCount
    pageInfo { hasNextPage endCursor }
    nodes {
      __typename
      ... on PullRequest { number updatedAt repository { databaseId name owner { login } } }
      ... on Issue { number updatedAt repository { databaseId name owner { login } } }
    }
  }
  rateLimit { cost remaining resetAt }
}`
)

// Cost is what GitHub charged for a GraphQL call and what is left.
type Cost struct {
	Cost      int       `json:"cost"`
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

// Page says whether a listing has more, and the cursor to ask with.
type Page struct {
	HasNext   bool   `json:"hasNextPage"`
	EndCursor string `json:"endCursor"`
}

// RepoRef names a repository.
type RepoRef struct {
	ID    int64
	Owner string
	Name  string
}

// Snapshot is one pull request as a query read it.
type Snapshot struct {
	Repo RepoRef
	// Thread is the pull request, complete but for changed files beyond
	// the first page when MoreFiles says there are some.
	Thread *store.ThreadSynced
	// Reviews is the latest submitted review of each reviewer.
	Reviews []store.Entry
	// Comments and ReviewCount are how many comments and reviews the
	// pull request has, so a backfill can skip listing none.
	Comments    int
	ReviewCount int
	// MoreFiles is where the changed files continue.
	MoreFiles Page
}

type actorNode struct {
	Typename   string `json:"__typename"`
	Login      string `json:"login"`
	AvatarURL  string `json:"avatarUrl"`
	DatabaseID int64  `json:"databaseId"`
	Name       string `json:"name"`
}

// user returns the actor as the store records it. An actor GitHub gives
// no id for keeps its login and is not recorded as an account.
func (a *actorNode) user() *store.User {
	if a == nil || a.Login == "" {
		return nil
	}
	return &store.User{ID: a.DatabaseID, Login: a.Login, Name: a.Name, AvatarURL: a.AvatarURL, Type: a.Typename}
}

type fileNode struct {
	Path       string `json:"path"`
	Additions  int    `json:"additions"`
	Deletions  int    `json:"deletions"`
	ChangeType string `json:"changeType"`
}

// statuses maps GraphQL's change types to the words the REST API and the
// store use.
var statuses = map[string]string{
	"ADDED":    "added",
	"DELETED":  "removed",
	"MODIFIED": "modified",
	"RENAMED":  "renamed",
	"COPIED":   "copied",
	"CHANGED":  "changed",
}

func (f *fileNode) file() store.File {
	status, ok := statuses[f.ChangeType]
	if !ok {
		status = strings.ToLower(f.ChangeType)
	}
	return store.File{Path: f.Path, Status: status, Additions: f.Additions, Deletions: f.Deletions}
}

type filesNode struct {
	Nodes    []fileNode `json:"nodes"`
	PageInfo Page       `json:"pageInfo"`
}

func (f *filesNode) files() []store.File {
	out := make([]store.File, 0, len(f.Nodes))
	for i := range f.Nodes {
		out = append(out, f.Nodes[i].file())
	}
	return out
}

type repoNode struct {
	DatabaseID int64  `json:"databaseId"`
	Name       string `json:"name"`
	Owner      struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (r *repoNode) ref() RepoRef {
	return RepoRef{ID: r.DatabaseID, Owner: r.Owner.Login, Name: r.Name}
}

type pullNode struct {
	ID                 string     `json:"id"`
	Number             int        `json:"number"`
	Title              string     `json:"title"`
	Body               string     `json:"body"`
	State              string     `json:"state"`
	IsDraft            bool       `json:"isDraft"`
	Locked             bool       `json:"locked"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	ClosedAt           *time.Time `json:"closedAt"`
	MergedAt           *time.Time `json:"mergedAt"`
	Author             *actorNode `json:"author"`
	MergedBy           *actorNode `json:"mergedBy"`
	BaseRefName        string     `json:"baseRefName"`
	BaseRefOid         string     `json:"baseRefOid"`
	HeadRefName        string     `json:"headRefName"`
	HeadRefOid         string     `json:"headRefOid"`
	Additions          int        `json:"additions"`
	Deletions          int        `json:"deletions"`
	ChangedFiles       int        `json:"changedFiles"`
	TotalCommentsCount int        `json:"totalCommentsCount"`
	Mergeable          string     `json:"mergeable"`
	ReviewDecision     *string    `json:"reviewDecision"`
	Labels             struct {
		Nodes []struct {
			Name        string  `json:"name"`
			Color       string  `json:"color"`
			Description *string `json:"description"`
		} `json:"nodes"`
	} `json:"labels"`
	Assignees struct {
		Nodes []struct {
			DatabaseID int64  `json:"databaseId"`
			Login      string `json:"login"`
			Name       string `json:"name"`
			AvatarURL  string `json:"avatarUrl"`
		} `json:"nodes"`
	} `json:"assignees"`
	ReviewRequests struct {
		Nodes []struct {
			RequestedReviewer *struct {
				Typename   string `json:"__typename"`
				DatabaseID int64  `json:"databaseId"`
				Login      string `json:"login"`
				Slug       string `json:"slug"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	LatestReviews struct {
		Nodes []struct {
			ID             string     `json:"id"`
			FullDatabaseID string     `json:"fullDatabaseId"`
			State          string     `json:"state"`
			Body           string     `json:"body"`
			SubmittedAt    *time.Time `json:"submittedAt"`
			Author         *actorNode `json:"author"`
			Commit         *struct {
				Oid string `json:"oid"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"latestReviews"`
	Comments struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
	Reviews struct {
		TotalCount int `json:"totalCount"`
	} `json:"reviews"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				Oid               string     `json:"oid"`
				CommittedDate     *time.Time `json:"committedDate"`
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	Files      *filesNode `json:"files"`
	Repository repoNode   `json:"repository"`
}

// snapshot turns a pull request node into the store's mutation.
func (p *pullNode) snapshot() (Snapshot, error) {
	repo := p.Repository.ref()
	t := &store.ThreadSynced{
		Thread: store.Thread{
			RepoID:    repo.ID,
			Number:    p.Number,
			NodeID:    p.ID,
			Title:     p.Title,
			Body:      p.Body,
			State:     strings.ToLower(p.State),
			Author:    p.Author.user(),
			Locked:    p.Locked,
			Draft:     p.IsDraft,
			BaseRef:   p.BaseRefName,
			BaseSHA:   p.BaseRefOid,
			HeadRef:   p.HeadRefName,
			HeadSHA:   p.HeadRefOid,
			CreatedAt: p.CreatedAt,
			UpdatedAt: p.UpdatedAt,
			ClosedAt:  p.ClosedAt,
			MergedAt:  p.MergedAt,
			MergedBy:  p.MergedBy.user(),
		},
		CommentsCount:  p.TotalCommentsCount,
		Additions:      p.Additions,
		Deletions:      p.Deletions,
		ChangedFiles:   p.ChangedFiles,
		Mergeable:      p.Mergeable,
		Labels:         make([]store.Label, 0, len(p.Labels.Nodes)),
		ReviewRequests: make([]store.ReviewRequest, 0, len(p.ReviewRequests.Nodes)),
		Assignees:      make([]store.User, 0, len(p.Assignees.Nodes)),
		Files:          []store.File{},
	}
	if p.ReviewDecision != nil {
		t.ReviewDecision = *p.ReviewDecision
	}
	// The head commit carries the checks' roll-up and when it was made.
	if len(p.Commits.Nodes) > 0 {
		head := &p.Commits.Nodes[0].Commit
		if head.Oid == p.HeadRefOid {
			t.HeadChangedAt = head.CommittedDate
			if head.StatusCheckRollup != nil {
				t.ChecksState = head.StatusCheckRollup.State
			}
		}
	}
	for _, l := range p.Labels.Nodes {
		wl := wire.Label{Name: l.Name, Color: l.Color, Description: l.Description}
		t.Labels = append(t.Labels, wl.Store())
	}
	for _, a := range p.Assignees.Nodes {
		t.Assignees = append(t.Assignees, store.User{ID: a.DatabaseID, Login: a.Login, Name: a.Name, AvatarURL: a.AvatarURL})
	}
	for _, r := range p.ReviewRequests.Nodes {
		rr := r.RequestedReviewer
		if rr == nil || rr.DatabaseID == 0 {
			continue
		}
		if rr.Typename == "Team" {
			t.ReviewRequests = append(t.ReviewRequests, store.ReviewRequest{Kind: store.ReviewerTeam, ID: rr.DatabaseID, Name: rr.Slug})
			continue
		}
		t.ReviewRequests = append(t.ReviewRequests, store.ReviewRequest{Kind: store.ReviewerUser, ID: rr.DatabaseID, Name: rr.Login})
	}

	snap := Snapshot{Repo: repo, Thread: t, Comments: p.Comments.TotalCount, ReviewCount: p.Reviews.TotalCount}
	if p.Files != nil {
		t.Files = p.Files.files()
		snap.MoreFiles = p.Files.PageInfo
	}

	reviews, err := p.latestReviews(repo)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Reviews = reviews
	return snap, nil
}

// latestReviews is the latest submitted review of each reviewer.
func (p *pullNode) latestReviews(repo RepoRef) ([]store.Entry, error) {
	var out []store.Entry
	for _, r := range p.LatestReviews.Nodes {
		if r.SubmittedAt == nil {
			continue
		}
		id, err := strconv.ParseInt(r.FullDatabaseID, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("review %s of %s/%s#%d has database id %q: %w",
				r.ID, repo.Owner, repo.Name, p.Number, r.FullDatabaseID, err)
		}
		entry := store.Entry{
			Kind:      store.EntryReview,
			ID:        id,
			RepoID:    repo.ID,
			Number:    p.Number,
			NodeID:    r.ID,
			Author:    r.Author.user(),
			Body:      r.Body,
			State:     wire.ReviewState(r.State),
			CreatedAt: *r.SubmittedAt,
			UpdatedAt: *r.SubmittedAt,
		}
		if r.Commit != nil {
			entry.CommitSHA = r.Commit.Oid
		}
		out = append(out, entry)
	}
	return out, nil
}

// threadMissing reports whether a query found the repository but not the
// thread: GitHub answers NOT_FOUND for a number that is not a pull
// request (an issue's, say) or not an issue, with the repository
// resolved. A repository it cannot resolve is the caller's ErrNotFound.
func threadMissing(err error, repoFound bool) bool {
	return repoFound && errors.Is(err, github.ErrNotFound)
}

func vars(owner, name string, number int) map[string]any {
	return map[string]any{"owner": owner, "name": name, "number": number}
}

// Thread reads one pull request. It returns a nil snapshot, and no
// error, for a pull request that does not exist; a repository that is
// gone or hidden from the installation is github.ErrNotFound.
func (c *Client) Thread(ctx context.Context, owner, name string, number int) (*Snapshot, Cost, error) {
	var out struct {
		Repository *struct {
			PullRequest *pullNode `json:"pullRequest"`
		} `json:"repository"`
		RateLimit Cost `json:"rateLimit"`
	}
	err := c.gh.GraphQL(ctx, threadQuery, vars(owner, name, number), &out)
	c.spent(out.RateLimit)
	if threadMissing(err, out.Repository != nil) {
		return nil, out.RateLimit, nil
	}
	if err != nil {
		return nil, out.RateLimit, fmt.Errorf("read %s/%s#%d: %w", owner, name, number, err)
	}
	if out.Repository == nil || out.Repository.PullRequest == nil {
		return nil, out.RateLimit, nil
	}
	snap, err := out.Repository.PullRequest.snapshot()
	if err != nil {
		return nil, out.RateLimit, err
	}
	return &snap, out.RateLimit, nil
}

// issueNode is an issue as issueFields reads it.
type issueNode struct {
	ID          string     `json:"id"`
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	State       string     `json:"state"`
	StateReason *string    `json:"stateReason"`
	Locked      bool       `json:"locked"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	ClosedAt    *time.Time `json:"closedAt"`
	Author      *actorNode `json:"author"`
	Labels      struct {
		Nodes []struct {
			Name        string  `json:"name"`
			Color       string  `json:"color"`
			Description *string `json:"description"`
		} `json:"nodes"`
	} `json:"labels"`
	Assignees struct {
		Nodes []struct {
			DatabaseID int64  `json:"databaseId"`
			Login      string `json:"login"`
			Name       string `json:"name"`
			AvatarURL  string `json:"avatarUrl"`
		} `json:"nodes"`
	} `json:"assignees"`
	Comments struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
	Repository repoNode `json:"repository"`
}

// snapshot turns an issue node into the store's mutation. An issue's
// comment count is its conversation; it has no reviews and no files.
func (n *issueNode) snapshot() Snapshot {
	repo := n.Repository.ref()
	t := &store.ThreadSynced{
		Thread: store.Thread{
			RepoID:     repo.ID,
			Number:     n.Number,
			ThreadKind: store.ThreadIssue,
			NodeID:     n.ID,
			Title:      n.Title,
			Body:       n.Body,
			State:      strings.ToLower(n.State),
			Author:     n.Author.user(),
			Locked:     n.Locked,
			CreatedAt:  n.CreatedAt,
			UpdatedAt:  n.UpdatedAt,
			ClosedAt:   n.ClosedAt,
		},
		CommentsCount: n.Comments.TotalCount,
		Labels:        make([]store.Label, 0, len(n.Labels.Nodes)),
		Assignees:     make([]store.User, 0, len(n.Assignees.Nodes)),
	}
	if n.StateReason != nil {
		t.StateReason = strings.ToLower(*n.StateReason)
	}
	for _, l := range n.Labels.Nodes {
		wl := wire.Label{Name: l.Name, Color: l.Color, Description: l.Description}
		t.Labels = append(t.Labels, wl.Store())
	}
	for _, a := range n.Assignees.Nodes {
		t.Assignees = append(t.Assignees, store.User{ID: a.DatabaseID, Login: a.Login, Name: a.Name, AvatarURL: a.AvatarURL})
	}
	return Snapshot{Repo: repo, Thread: t, Comments: n.Comments.TotalCount}
}

// Issue reads one issue. It returns a nil snapshot, and no error, for an
// issue that does not exist, was deleted or was transferred away; a
// repository that is gone or hidden from the installation is
// github.ErrNotFound.
func (c *Client) Issue(ctx context.Context, owner, name string, number int) (*Snapshot, Cost, error) {
	var out struct {
		Repository *struct {
			Issue *issueNode `json:"issue"`
		} `json:"repository"`
		RateLimit Cost `json:"rateLimit"`
	}
	err := c.gh.GraphQL(ctx, issueQuery, vars(owner, name, number), &out)
	c.spent(out.RateLimit)
	if threadMissing(err, out.Repository != nil) {
		return nil, out.RateLimit, nil
	}
	if err != nil {
		return nil, out.RateLimit, fmt.Errorf("read issue %s/%s#%d: %w", owner, name, number, err)
	}
	if out.Repository == nil || out.Repository.Issue == nil {
		return nil, out.RateLimit, nil
	}
	// A transferred issue answers from its new repository: here it is
	// gone.
	snap := out.Repository.Issue.snapshot()
	if snap.Repo.Owner != "" && (!strings.EqualFold(snap.Repo.Owner, owner) || !strings.EqualFold(snap.Repo.Name, name)) {
		return nil, out.RateLimit, nil
	}
	return &snap, out.RateLimit, nil
}

// listVars is the variables of a repository's pull request or issue
// listing: every state when states is empty.
func listVars(owner, name string, states []string, first int, after string) map[string]any {
	v := map[string]any{"owner": owner, "name": name, "first": first, "after": cursor(after)}
	if len(states) > 0 {
		v["states"] = states
	}
	return v
}

// Issue states, as Issues filters by them.
const (
	IssueOpen   = "OPEN"
	IssueClosed = "CLOSED"
)

// Issues reads one page of a repository's issues in the given states
// (all of them when states is empty), most recently updated first.
// GitHub's issues connection holds no pull requests.
func (c *Client) Issues(
	ctx context.Context, owner, name string, states []string, first int, after string,
) ([]Snapshot, Page, Cost, error) {
	var out struct {
		Repository *struct {
			Issues struct {
				Nodes    []issueNode `json:"nodes"`
				PageInfo Page        `json:"pageInfo"`
			} `json:"issues"`
		} `json:"repository"`
		RateLimit Cost `json:"rateLimit"`
	}
	v := listVars(owner, name, states, first, after)
	err := c.gh.GraphQL(ctx, issuesQuery, v, &out)
	c.spent(out.RateLimit)
	if err != nil {
		return nil, Page{}, out.RateLimit, fmt.Errorf("list issues of %s/%s: %w", owner, name, err)
	}
	if out.Repository == nil {
		return nil, Page{}, out.RateLimit, nil
	}
	nodes := out.Repository.Issues.Nodes
	snaps := make([]Snapshot, 0, len(nodes))
	for i := range nodes {
		snaps = append(snaps, nodes[i].snapshot())
	}
	return snaps, out.Repository.Issues.PageInfo, out.RateLimit, nil
}

// ThreadFiles reads the page of a pull request's changed files after a
// cursor.
func (c *Client) ThreadFiles(ctx context.Context, owner, name string, number int, after string) ([]store.File, Page, Cost, error) {
	var out struct {
		Repository *struct {
			PullRequest *struct {
				Files *filesNode `json:"files"`
			} `json:"pullRequest"`
		} `json:"repository"`
		RateLimit Cost `json:"rateLimit"`
	}
	v := vars(owner, name, number)
	v["after"] = after
	err := c.gh.GraphQL(ctx, threadFilesQuery, v, &out)
	c.spent(out.RateLimit)
	if err != nil {
		return nil, Page{}, out.RateLimit, fmt.Errorf("read files of %s/%s#%d: %w", owner, name, number, err)
	}
	if out.Repository == nil || out.Repository.PullRequest == nil || out.Repository.PullRequest.Files == nil {
		return nil, Page{}, out.RateLimit, nil
	}
	files := out.Repository.PullRequest.Files
	return files.files(), files.PageInfo, out.RateLimit, nil
}

// Pull request states, as Pulls filters by them.
const (
	PullOpen   = "OPEN"
	PullClosed = "CLOSED"
	PullMerged = "MERGED"
)

// Pulls reads one page of a repository's pull requests in the given
// states (all of them when states is empty), most recently updated
// first. after is the cursor of the page before, empty for the first.
func (c *Client) Pulls(
	ctx context.Context, owner, name string, states []string, first int, after string,
) ([]Snapshot, Page, Cost, error) {
	var out struct {
		Repository *struct {
			PullRequests struct {
				Nodes    []pullNode `json:"nodes"`
				PageInfo Page       `json:"pageInfo"`
			} `json:"pullRequests"`
		} `json:"repository"`
		RateLimit Cost `json:"rateLimit"`
	}
	v := listVars(owner, name, states, first, after)
	err := c.gh.GraphQL(ctx, pullsQuery, v, &out)
	c.spent(out.RateLimit)
	if err != nil {
		return nil, Page{}, out.RateLimit, fmt.Errorf("list pull requests of %s/%s: %w", owner, name, err)
	}
	if out.Repository == nil {
		return nil, Page{}, out.RateLimit, nil
	}
	nodes := out.Repository.PullRequests.Nodes
	snaps := make([]Snapshot, 0, len(nodes))
	for i := range nodes {
		snap, err := nodes[i].snapshot()
		if err != nil {
			return nil, Page{}, out.RateLimit, err
		}
		snaps = append(snaps, snap)
	}
	return snaps, out.Repository.PullRequests.PageInfo, out.RateLimit, nil
}

// Updated is a pull request a search found, with when GitHub last
// changed it.
type Updated struct {
	Repo      RepoRef
	Number    int
	UpdatedAt time.Time
	// Issue is true for an issue, false for a pull request.
	Issue bool
}

// SearchResult is one page of a search.
type SearchResult struct {
	// Total is how many results the query has. GitHub serves only the
	// first 1,000 of them, whatever the paging.
	Total   int
	Threads []Updated
	Page    Page
}

// UpdatedThreads reads one page of a search for pull requests. q is a
// GitHub search query; the caller bounds it with an updated: range small
// enough that Total stays within what GitHub will serve.
func (c *Client) UpdatedThreads(ctx context.Context, q string, first int, after string) (SearchResult, Cost, error) {
	var out struct {
		Search struct {
			IssueCount int  `json:"issueCount"`
			PageInfo   Page `json:"pageInfo"`
			Nodes      []struct {
				Typename   string    `json:"__typename"`
				Number     int       `json:"number"`
				UpdatedAt  time.Time `json:"updatedAt"`
				Repository repoNode  `json:"repository"`
			} `json:"nodes"`
		} `json:"search"`
		RateLimit Cost `json:"rateLimit"`
	}
	v := map[string]any{"q": q, "first": first, "after": cursor(after)}
	err := c.gh.GraphQL(ctx, updatedThreadsQuery, v, &out)
	c.spent(out.RateLimit)
	if err != nil {
		return SearchResult{}, out.RateLimit, fmt.Errorf("search %q: %w", q, err)
	}
	res := SearchResult{Total: out.Search.IssueCount, Page: out.Search.PageInfo}
	for i := range out.Search.Nodes {
		n := &out.Search.Nodes[i]
		// A result that is neither decodes as an empty node.
		if n.Number == 0 {
			continue
		}
		res.Threads = append(res.Threads, Updated{
			Repo: n.Repository.ref(), Number: n.Number, UpdatedAt: n.UpdatedAt, Issue: n.Typename == "Issue",
		})
	}
	return res, out.RateLimit, nil
}

// cursor is a GraphQL cursor variable: null for the first page.
func cursor(after string) any {
	if after == "" {
		return nil
	}
	return after
}
