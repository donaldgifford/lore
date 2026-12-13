package fakegithub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Review events, as the REST API takes them.
const (
	EventApprove        = "APPROVE"
	EventRequestChanges = "REQUEST_CHANGES"
	EventComment        = "COMMENT"
)

// What GitHub says when it will not take a review or a comment.
const (
	UnprocessableMessage = "Unprocessable Entity"
	OwnPullApprove       = "Can not approve your own pull request"
	OwnPullRequest       = "Can not request changes on your own pull request"
	NoSuchCommit         = "Commit_id is not part of the pull request"
	BodyNeeded           = "Body can't be blank"
)

// Written is one thing a person's token wrote.
type Written struct {
	// Login is whose token it was.
	Login  string
	Method string
	Path   string
	// Body is the JSON that was sent.
	Body json.RawMessage
}

// Written returns what people's tokens wrote and GitHub took, oldest
// first. A write GitHub refused is in Writes and not here.
func (s *Server) Written() []Written {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.written)
}

// RefuseWrites makes GitHub answer every write by login's token with a
// 403 carrying message, as it does for someone an organisation's rules
// keep out. An empty message lets them write again.
func (s *Server) RefuseWrites(login, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if message == "" {
		delete(s.writeRefusals, login)
		return
	}
	s.writeRefusals[login] = message
}

// reviewInput is the body of POST .../pulls/{n}/reviews.
type reviewInput struct {
	CommitID string `json:"commit_id"`
	Body     string `json:"body"`
	Event    string `json:"event"`
	Comments []struct {
		Path      string `json:"path"`
		Body      string `json:"body"`
		Line      int    `json:"line"`
		Side      string `json:"side"`
		StartLine int    `json:"start_line"`
		StartSide string `json:"start_side"`
	} `json:"comments"`
}

func unprocessable(w http.ResponseWriter, why string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{keyMessage: UnprocessableMessage, "errors": []string{why}})
}

// userWriteLocked serves what a person's token writes: a review of a
// pull request (POST /repos/{owner}/{repo}/pulls/{n}/reviews) and a
// comment on its conversation (POST .../issues/{n}/comments). rest is
// the path after /repos/. s.mu is held.
func (s *Server) userWriteLocked(w http.ResponseWriter, r *http.Request, p *Person, rest string) {
	raw, pr, kind := s.writeTargetLocked(w, r, p, rest)
	if pr == nil {
		return
	}
	var taken bool
	if kind == "reviews" {
		taken = s.reviewLocked(w, p, pr, raw)
	} else {
		taken = s.commentLocked(w, p, pr, raw)
	}
	if taken {
		s.written = append(s.written, Written{Login: p.Login, Method: r.Method, Path: reposPrefix + rest, Body: raw})
	}
}

// writeTargetLocked reads a write and finds the pull request it is for.
// It has answered when the pull request is nil.
func (s *Server) writeTargetLocked(w http.ResponseWriter, r *http.Request, p *Person, rest string) (json.RawMessage, *PR, string) {
	parts := strings.Split(rest, "/")
	isReview := len(parts) == 5 && parts[2] == "pulls" && parts[4] == "reviews"
	isComment := len(parts) == 5 && parts[2] == keyIssues && parts[4] == "comments"
	if r.Method != http.MethodPost || (!isReview && !isComment) {
		notFound(w)
		return nil, nil, ""
	}
	if s.secondaryLocked(w, SecondaryWrites) {
		return nil, nil, ""
	}
	repo := s.repoForPersonLocked(p, parts[0], parts[1])
	number, err := strconv.Atoi(parts[3])
	if repo == nil || err != nil {
		notFound(w)
		return nil, nil, ""
	}
	pr, ok := s.pulls[pullKey{repoID: repo.ID, number: number}]
	if !ok {
		notFound(w)
		return nil, nil, ""
	}
	if why, refused := s.writeRefusals[p.Login]; refused {
		writeJSON(w, http.StatusForbidden, message(why))
		return nil, nil, ""
	}
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, message("Problems parsing JSON"))
		return nil, nil, ""
	}
	return raw, pr, parts[4]
}

// reviewState is the state a review event leaves a review in, or "".
func reviewState(event string) string {
	switch event {
	case EventApprove:
		return ReviewApproved
	case EventRequestChanges:
		return ReviewChangesRequested
	case EventComment:
		return ReviewCommented
	}
	return ""
}

// refuseReview says why GitHub will not take a review, or "".
func refuseReview(p *Person, pr *PR, in *reviewInput) string {
	own := pr.Author.ID != 0 && pr.Author.ID == p.ID
	switch {
	case reviewState(in.Event) == "":
		return "Event is not one of APPROVE, REQUEST_CHANGES, COMMENT"
	case own && in.Event == EventApprove:
		return OwnPullApprove
	case own && in.Event == EventRequestChanges:
		return OwnPullRequest
	case in.CommitID != "" && in.CommitID != pr.HeadSHA:
		return NoSuchCommit
	case in.Event == EventRequestChanges && in.Body == "",
		in.Event == EventComment && in.Body == "" && len(in.Comments) == 0:
		return BodyNeeded
	}
	return ""
}

// reviewLocked takes a review: it joins the pull request with its line
// comments, and whoever wrote it is no longer asked for one.
func (s *Server) reviewLocked(w http.ResponseWriter, p *Person, pr *PR, raw json.RawMessage) bool {
	var in reviewInput
	if err := json.Unmarshal(raw, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, message("Problems parsing JSON"))
		return false
	}
	if why := refuseReview(p, pr, &in); why != "" {
		unprocessable(w, why)
		return false
	}
	now := time.Now().UTC().Truncate(time.Second)
	s.wroteIDs++
	review := Review{
		ID: 9_000_000 + s.wroteIDs, Author: p.User, State: reviewState(in.Event),
		Body: in.Body, CommitSHA: pr.HeadSHA, SubmittedAt: now,
	}
	pr.Reviews = append(pr.Reviews, review)
	for i := range in.Comments {
		c := &in.Comments[i]
		s.wroteIDs++
		pr.ReviewComments = append(pr.ReviewComments, ReviewComment{
			ID: 9_000_000 + s.wroteIDs, ReviewID: review.ID, Author: p.User, Body: c.Body, Path: c.Path,
			Side: orDefault(c.Side, "RIGHT"), StartSide: c.StartSide, CommitSHA: pr.HeadSHA,
			Line: c.Line, StartLine: c.StartLine, OriginalLine: c.Line, CreatedAt: now, UpdatedAt: now,
		})
	}
	pr.RequestedUsers = slices.DeleteFunc(pr.RequestedUsers, func(u User) bool { return u.ID == p.ID })
	pr.UpdatedAt = now
	writeJSON(w, http.StatusOK, map[string]any{
		"id": review.ID, keyNodeID: nodeID("", "PRR_", review.ID), keyState: review.State, keyBody: review.Body,
		keyCommitID: review.CommitSHA, "submitted_at": now.Format(time.RFC3339),
		keyHTMLURL: fmt.Sprintf("%s#pullrequestreview-%d", s.pullURLLocked(pr), review.ID),
		keyUser:    map[string]any{keyLogin: p.Login, "id": p.ID},
	})
	return true
}

// commentLocked takes a comment on the pull request's conversation.
func (s *Server) commentLocked(w http.ResponseWriter, p *Person, pr *PR, raw json.RawMessage) bool {
	var in struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, message("Problems parsing JSON"))
		return false
	}
	if strings.TrimSpace(in.Body) == "" {
		unprocessable(w, BodyNeeded)
		return false
	}
	now := time.Now().UTC().Truncate(time.Second)
	s.wroteIDs++
	c := Comment{ID: 9_000_000 + s.wroteIDs, Author: p.User, Body: in.Body, CreatedAt: now, UpdatedAt: now}
	pr.Comments = append(pr.Comments, c)
	pr.UpdatedAt = now
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": c.ID, keyNodeID: nodeID("", "IC_", c.ID), keyBody: c.Body, keyCreatedAt: now.Format(time.RFC3339),
		keyHTMLURL: fmt.Sprintf("%s#issuecomment-%d", s.pullURLLocked(pr), c.ID),
		keyUser:    map[string]any{keyLogin: p.Login, "id": p.ID},
	})
	return true
}

// pullURLLocked is the pull request's page on GitHub.
func (s *Server) pullURLLocked(pr *PR) string {
	for i := range s.repos {
		if repo := &s.repos[i]; repo.ID == pr.RepoID {
			return fmt.Sprintf("https://github.com/%s/%s/pull/%d", repo.Owner, repo.Name, pr.Number)
		}
	}
	return ""
}
