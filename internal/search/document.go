package search

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	Dirs           []string `json:"dirs"`
	ReviewDecision string   `json:"review_decision"`
	Checks         string   `json:"checks"`
	// JiraKeys is filled by DESIGN-0002, and empty until then.
	JiraKeys  []string `json:"jira_keys"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
	ClosedAt  int64    `json:"closed_at"`
	// Digest is of the document's own content (see digest).
	Digest string `json:"digest"`
}

// ThreadID is the id of a thread's document, <repo_id>-<number>.
func ThreadID(repoID int64, number int) string {
	return strconv.FormatInt(repoID, 10) + "-" + strconv.Itoa(number)
}

// ThreadDoc builds a thread's document. Lists are sorted, paths
// included, so the same thread always gives the same document, and the
// same digest.
func ThreadDoc(t *Thread) ThreadDocument {
	d := ThreadDocument{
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
		Dirs:           Dirs(t.Paths),
		ReviewDecision: t.ReviewDecision,
		Checks:         t.Checks,
		JiraKeys:       []string{},
		CreatedAt:      unix(&t.CreatedAt),
		UpdatedAt:      unix(&t.UpdatedAt),
		ClosedAt:       unix(t.ClosedAt),
	}
	d.Digest = digest(&d)
	return d
}

// Dirs is every directory above the files in paths, sorted:
// charts/lore/values.yaml gives charts and charts/lore. It is what makes
// path: an exact filter on a directory (IMPL-0002 question 10); on a
// file, path: is an exact filter on paths.
func Dirs(paths []string) []string {
	var dirs []string
	for _, p := range paths {
		for i := range len(p) {
			if p[i] == '/' && i > 0 {
				dirs = append(dirs, p[:i])
			}
		}
	}
	return sorted(dirs)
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

// MaxEntryPaths is how many of its thread's paths an entry's copy holds,
// in path order; it holds all of their directories. A pull request at GitHub's limit of 3,000 files with 500
// comments would otherwise send 45 MB on every change (INV-0002). Text
// search on the rest still finds the thread.
const MaxEntryPaths = 300

// Entry is what the index is built from for one comment, review or
// review comment that has a body.
type Entry struct {
	// Kind is "comment", "review" or "review_comment". ID is GitHub's,
	// unique within its kind.
	Kind      string
	ID        int64
	Author    string
	Body      string
	CreatedAt time.Time
}

// EntryDocument is one document of the entries index: the entry, and a
// copy of its thread's fields so that a filter on the thread narrows a
// search of comments (IMPL-0002 question 2). A change to the thread
// rewrites every entry of it.
type EntryDocument struct {
	ID        string `json:"id"`
	RepoID    int64  `json:"repo_id"`
	Number    int    `json:"number"`
	EntryKind string `json:"entry_kind"`
	Commenter string `json:"commenter"`
	Body      string `json:"body"`
	CreatedAt int64  `json:"created_at"`

	// The copy of the thread.
	Title          string   `json:"title"`
	Kind           string   `json:"kind"`
	State          string   `json:"state"`
	IsDraft        bool     `json:"is_draft"`
	Labels         []string `json:"labels"`
	Author         string   `json:"author"`
	AuthorIsBot    bool     `json:"author_is_bot"`
	Assignees      []string `json:"assignees"`
	Paths          []string `json:"paths"`
	Dirs           []string `json:"dirs"`
	ReviewDecision string   `json:"review_decision"`
	Checks         string   `json:"checks"`

	// Digest is of the document's own content (see digest).
	Digest string `json:"digest"`
}

// EntryID is the id of an entry's document, <kind>-<id>.
func EntryID(kind string, id int64) string { return kind + "-" + strconv.FormatInt(id, 10) }

// EntryDoc builds the document of an entry of thread t.
func EntryDoc(t *Thread, e *Entry) EntryDocument {
	paths := sorted(t.Paths)
	if len(paths) > MaxEntryPaths {
		paths = paths[:MaxEntryPaths]
	}
	d := EntryDocument{
		ID:             EntryID(e.Kind, e.ID),
		RepoID:         t.RepoID,
		Number:         t.Number,
		EntryKind:      e.Kind,
		Commenter:      e.Author,
		Body:           e.Body,
		CreatedAt:      unix(&e.CreatedAt),
		Title:          t.Title,
		Kind:           t.Kind,
		State:          t.State,
		IsDraft:        t.Draft,
		Labels:         sorted(t.Labels),
		Author:         t.Author,
		AuthorIsBot:    t.AuthorIsBot,
		Assignees:      sorted(t.Assignees),
		Paths:          paths,
		Dirs:           Dirs(t.Paths),
		ReviewDecision: t.ReviewDecision,
		Checks:         t.Checks,
	}
	d.Digest = digest(&d)
	return d
}

// digest is the SHA-256 of a document's JSON, taken while its own
// digest is still empty: what the nightly check compares with the store
// in place of every field (Phase 8). A document is a plain struct of
// sorted lists, so one content is one JSON string, and marshalling it
// cannot fail.
func digest(doc any) string {
	raw, err := json.Marshal(doc)
	if err != nil {
		panic("search: marshal a document: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Chunks splits docs into runs whose JSON is at most maxBytes each, so a
// write is limited by size and not only by count (a pull request with
// thousands of files is a large document). A document larger than
// maxBytes is a run of its own.
func Chunks[D any](docs []D, maxBytes int) [][]D {
	var (
		out  [][]D
		size int
	)
	cur := make([]D, 0, len(docs))
	for i := range docs {
		raw, err := json.Marshal(&docs[i])
		if err != nil {
			panic("search: marshal a document: " + err.Error())
		}
		if len(cur) > 0 && size+len(raw) > maxBytes {
			out = append(out, cur)
			cur, size = make([]D, 0, len(docs)-i), 0
		}
		cur = append(cur, docs[i])
		size += len(raw) + 1
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}
