package search

import (
	"slices"
	"strconv"
	"time"
)

// Thread is what the index is built from for one pull request or issue:
// the fields of the store's thread that a search can match or filter on.
type Thread struct {
	RepoID int64
	Number int
	// Kind is "pull" or "issue", and State "open", "closed" or "merged".
	Kind  string
	State string
	Draft bool
	Title string
	// Body is empty when the store keeps no bodies.
	Body        string
	Author      string
	AuthorIsBot bool
	Labels      []string
	Assignees   []string
	// Paths are the files a pull request changes; an issue has none.
	Paths []string
	// ReviewDecision and Checks are a pull request's, and empty on an
	// issue.
	ReviewDecision string
	Checks         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ClosedAt       *time.Time
}

// ThreadDocument is one document of the threads index. The JSON names
// are the index's schema. Times are Unix seconds, so they sort and
// filter as numbers; a time that is not set is 0.
type ThreadDocument struct {
	ID             string   `json:"id"`
	RepoID         int64    `json:"repo_id"`
	Number         int      `json:"number"`
	Kind           string   `json:"kind"`
	State          string   `json:"state"`
	IsDraft        bool     `json:"is_draft"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Author         string   `json:"author"`
	AuthorIsBot    bool     `json:"author_is_bot"`
	Labels         []string `json:"labels"`
	Assignees      []string `json:"assignees"`
	Paths          []string `json:"paths"`
	ReviewDecision string   `json:"review_decision"`
	Checks         string   `json:"checks"`
	// JiraKeys is filled by DESIGN-0002, and empty until then.
	JiraKeys  []string `json:"jira_keys"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
	ClosedAt  int64    `json:"closed_at"`
}

// ThreadID is the id of a thread's document, <repo_id>-<number>.
func ThreadID(repoID int64, number int) string {
	return strconv.FormatInt(repoID, 10) + "-" + strconv.Itoa(number)
}

// ThreadDoc builds a thread's document. Lists are sorted, paths
// included, so the same thread always gives the same document.
func ThreadDoc(t *Thread) ThreadDocument {
	return ThreadDocument{
		ID:             ThreadID(t.RepoID, t.Number),
		RepoID:         t.RepoID,
		Number:         t.Number,
		Kind:           t.Kind,
		State:          t.State,
		IsDraft:        t.Draft,
		Title:          t.Title,
		Body:           t.Body,
		Author:         t.Author,
		AuthorIsBot:    t.AuthorIsBot,
		Labels:         sorted(t.Labels),
		Assignees:      sorted(t.Assignees),
		Paths:          sorted(t.Paths),
		ReviewDecision: t.ReviewDecision,
		Checks:         t.Checks,
		JiraKeys:       []string{},
		CreatedAt:      unix(&t.CreatedAt),
		UpdatedAt:      unix(&t.UpdatedAt),
		ClosedAt:       unix(t.ClosedAt),
	}
}

// sorted is a sorted copy of s without repeats, never nil, so an empty
// list is [] in the document.
func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		return []string{}
	}
	return out
}

func unix(t *time.Time) int64 {
	if t == nil || t.IsZero() {
		return 0
	}
	return t.Unix()
}
