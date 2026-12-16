package fakegithub

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// JSON keys the REST answers and the webhook payloads repeat.
const (
	keyAction      = "action"
	keyBody        = "body"
	keyColor       = "color"
	keyCommitID    = "commit_id"
	keyCreatedAt   = "created_at"
	keyFrom        = "from"
	keyFullName    = "full_name"
	keyLogin       = "login"
	keyMessage     = "message"
	keyName        = "name"
	keyNodeID      = "node_id"
	keyNumber      = "number"
	keyPrivate     = "private"
	keySlug        = "slug"
	keyState       = "state"
	keyStatus      = "status"
	keyTitle       = "title"
	keyType        = "type"
	keyUpdatedAt   = "updated_at"
	keyUser        = "user"
	keyDescription = "description"
	keyHTMLURL     = "html_url"
	keyIssues      = "issues"
)

// formatTime is t as GitHub writes a timestamp: RFC 3339 in UTC.
func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// timeOrNil is t in GitHub's format, or nil for no time.
func timeOrNil(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return formatTime(*t)
}

// intOrNil is n, or nil for zero.
func intOrNil(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// stringOrNil is s, or nil when empty.
func stringOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// userJSON is an account as the REST API and the webhooks write it, with
// the avatar GraphQL reports for it; a zero User is a deleted account,
// which GitHub writes as null.
func userJSON(u User) any {
	if u.Login == "" {
		return nil
	}
	return map[string]any{keyLogin: u.Login, "id": u.ID, keyType: userType(u), "avatar_url": avatarURL(u)}
}

func usersJSON(users []User) []any {
	out := make([]any, 0, len(users))
	for _, u := range users {
		out = append(out, userJSON(u))
	}
	return out
}

func repoJSON(r *Repo) map[string]any {
	return map[string]any{
		"id": r.ID, keyName: r.Name, keyFullName: r.FullName(), keyPrivate: r.Private,
		"archived": r.Archived, "fork": r.Fork, "default_branch": r.DefaultBranch,
		"owner": map[string]any{keyLogin: r.Owner, "id": r.OwnerID, keyType: orDefault(r.OwnerType, TypeOrganization)},
	}
}

func labelJSON(l Label) map[string]any {
	return map[string]any{keyName: l.Name, keyColor: l.Color, keyDescription: stringOrNil(l.Description)}
}

func teamJSON(t *Team) map[string]any {
	return map[string]any{"id": t.ID, keySlug: t.Slug, keyName: t.Name}
}

func commentJSON(c *Comment) map[string]any {
	return map[string]any{
		"id": c.ID, keyNodeID: nodeID(c.NodeID, "IC_", c.ID), keyUser: userJSON(c.Author), keyBody: c.Body,
		keyCreatedAt: formatTime(c.CreatedAt), keyUpdatedAt: formatTime(c.UpdatedAt),
	}
}

// reviewJSON is a review as the REST API writes it. A webhook payload
// carries the same object with its state in lower case.
func reviewJSON(rv *Review) map[string]any {
	return map[string]any{
		"id": rv.ID, keyNodeID: nodeID(rv.NodeID, "PRR_", rv.ID), keyUser: userJSON(rv.Author), keyBody: rv.Body,
		keyState: rv.State, keyCommitID: rv.CommitSHA, "submitted_at": timeOrNil(&rv.SubmittedAt),
	}
}

func reviewCommentJSON(c *ReviewComment) map[string]any {
	m := map[string]any{
		"id": c.ID, keyNodeID: nodeID(c.NodeID, "PRRC_", c.ID), "pull_request_review_id": c.ReviewID,
		keyUser: userJSON(c.Author), keyBody: c.Body, "path": c.Path,
		"side": stringOrNil(c.Side), "start_side": stringOrNil(c.StartSide),
		"line": intOrNil(c.Line), "start_line": intOrNil(c.StartLine), "original_line": c.OriginalLine,
		"diff_hunk": c.DiffHunk, keyCommitID: c.CommitSHA,
		keyCreatedAt: formatTime(c.CreatedAt), keyUpdatedAt: formatTime(c.UpdatedAt),
	}
	if c.InReplyToID != 0 {
		m["in_reply_to_id"] = c.InReplyToID
	}
	return m
}

// entries pages a pull request's listing and writes each entry with
// toJSON.
func entries[T any](s *Server, w http.ResponseWriter, r *http.Request, items []T, toJSON func(*T) map[string]any) {
	page := pageOf(s, w, r, items)
	out := make([]map[string]any, 0, len(page))
	for i := range page {
		out = append(out, toJSON(&page[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// repoEntriesLocked serves the listings under one pull request:
// /repos/{owner}/{repo}/issues/{n}/comments, .../pulls/{n}/reviews and
// .../pulls/{n}/comments. rest is the path after /repos/. s.mu is held.
func (s *Server) repoEntriesLocked(w http.ResponseWriter, r *http.Request, tok *Mint, rest string) {
	if s.secondaryLocked(w, SecondaryREST) {
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 5 {
		notFound(w)
		return
	}
	number, err := strconv.Atoi(parts[3])
	repo := s.repoByNameLocked(tok, parts[0], parts[1])
	if err != nil || repo == nil {
		notFound(w)
		return
	}
	pr, ok := s.pulls[pullKey{repoID: repo.ID, number: number}]
	if is, isIssue := s.issues[pullKey{repoID: repo.ID, number: number}]; !ok && isIssue && parts[2]+"/"+parts[4] == "issues/comments" {
		entries(s, w, r, is.Comments, commentJSON)
		return
	}
	if !ok {
		notFound(w)
		return
	}
	switch parts[2] + "/" + parts[4] {
	case "issues/comments":
		entries(s, w, r, pr.Comments, commentJSON)
	case "pulls/reviews":
		entries(s, w, r, pr.visibleReviews(), func(rv **Review) map[string]any { return reviewJSON(*rv) })
	case "pulls/comments":
		entries(s, w, r, pr.ReviewComments, reviewCommentJSON)
	default:
		notFound(w)
	}
}

// orgTeamsLocked serves /orgs/{org}/teams and
// /orgs/{org}/teams/{slug}/members. rest is the path after /orgs/. An
// organisation with no teams lists none. s.mu is held.
func (s *Server) orgTeamsLocked(w http.ResponseWriter, r *http.Request, rest string) {
	if s.secondaryLocked(w, SecondaryREST) {
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "teams" {
		notFound(w)
		return
	}
	teams := make([]Team, 0, len(s.teams))
	for i := range s.teams {
		if strings.EqualFold(s.teams[i].Org, parts[0]) {
			teams = append(teams, s.teams[i])
		}
	}
	switch {
	case len(parts) == 2:
		entries(s, w, r, teams, teamJSON)
	case len(parts) == 4 && parts[3] == "members":
		for i := range teams {
			if strings.EqualFold(teams[i].Slug, parts[2]) {
				writeJSON(w, http.StatusOK, usersJSON(pageOf(s, w, r, teams[i].Members)))
				return
			}
		}
		notFound(w)
	default:
		notFound(w)
	}
}
