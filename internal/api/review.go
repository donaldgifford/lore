package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// Review is the service behind the review operations. *service.Review
// implements it.
type Review interface {
	Pull(ctx context.Context, p auth.Principal, ref service.PullRef) (*service.Pull, error)
	Diff(ctx context.Context, p auth.Principal, ref service.PullRef) (*service.Diff, error)
	Comments(ctx context.Context, p auth.Principal, ref service.PullRef) ([]store.ReviewComment, error)
	Draft(ctx context.Context, p auth.Principal, ref service.PullRef, headSHA string) (*service.Draft, error)
	SaveDraft(
		ctx context.Context, p auth.Principal, ref service.PullRef, headSHA, body string, comments []store.DraftComment,
	) (*service.Draft, error)
	SetViewed(ctx context.Context, p auth.Principal, ref service.PullRef, headSHA, path string, viewed bool) ([]string, error)
	SubmitReview(ctx context.Context, p auth.Principal, ref service.PullRef, in *service.ReviewInput) (*service.Sent, error)
	Comment(ctx context.Context, p auth.Principal, ref service.PullRef, body, requestID string) (*service.Sent, error)
}

// refusal is the shape every operation's generated problem response
// has.
type refusal interface {
	~struct {
		Body       gen.Problem
		StatusCode int
	}
}

// refuse builds an operation's problem response.
func refuse[T refusal](ctx context.Context, status int, code Code, detail string) T {
	return T(struct {
		Body       gen.Problem
		StatusCode int
	}{Body: problem(ctx, status, code, detail), StatusCode: status})
}

// reviewFailure maps what the review service returns to a status, a
// code and a detail. A pull request that does not exist and one the
// caller may not see answer alike.
func (s *Server) reviewFailure(ctx context.Context, err error) (status int, code Code, detail string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, "there is no such pull request"
	case errors.Is(err, service.ErrInvalid):
		return http.StatusBadRequest, CodeBadRequest, strings.TrimPrefix(err.Error(), service.ErrInvalid.Error()+": ")
	case errors.Is(err, service.ErrNotAPerson):
		return http.StatusForbidden, CodeForbidden, "a review belongs to a person"
	}
	var limited *github.RateLimitedError
	if errors.As(err, &limited) {
		return http.StatusTooManyRequests, CodeRateLimited, "GitHub asked lore to slow down"
	}
	status, code = s.failure(ctx, err)
	return status, code, ""
}

// reviewFor returns the review service, who is asking and the pull
// request they named, or false when the service or the caller is
// missing.
func (s *Server) reviewFor(ctx context.Context, owner, repo string, number int) (Review, auth.Principal, service.PullRef, bool) {
	p, ok := auth.FromContext(ctx)
	return s.review, p, service.PullRef{Owner: owner, Repo: repo, Number: number}, ok && s.review != nil
}

// viewerStates is a person's own review as the API names it.
var viewerStates = map[string]gen.ViewerReviewState{
	store.ReviewApproved:         gen.ViewerReviewStateApproved,
	store.ReviewChangesRequested: gen.ViewerReviewStateChangesRequested,
	store.ReviewCommented:        gen.ViewerReviewStateCommented,
}

// stateOf is a review's state, or "" for none.
func stateOf(r *store.ViewerReview) string {
	if r == nil {
		return ""
	}
	return r.State
}

// GetPull implements getPull.
func (s *Server) GetPull(ctx context.Context, req gen.GetPullRequestObject) (gen.GetPullResponseObject, error) {
	type failed = gen.GetPulldefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	pull, err := review.Pull(ctx, p, ref)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	out := gen.Pull{
		Repository: gen.RepositoryRef{Id: pull.RepoID, Owner: pull.Owner, Name: pull.Repo},
		Number:     pull.Number, Title: pull.Title, Body: pull.Body,
		Author:   gen.Actor{Login: pull.AuthorLogin, Bot: pull.AuthorIsBot},
		IsAuthor: pull.IsAuthor, State: gen.PullState(pull.State), Draft: pull.Draft,
		BaseRef: pull.BaseRef, BaseSha: pull.BaseSHA, HeadRef: pull.HeadRef, HeadSha: pull.HeadSHA,
		Checks: gen.PullChecks(checks(pull.ChecksState)), ReviewDecision: gen.PullReviewDecision(decision(pull.ReviewDecision)),
		Labels:    make([]gen.Label, 0, len(pull.Labels)),
		Additions: pull.Additions, Deletions: pull.Deletions, ChangedFiles: pull.ChangedFiles,
		CreatedAt: pull.CreatedAt.UTC(), LastActivityAt: pull.UpdatedAt.UTC(), Url: pull.URL,
		ViewerCanPush: pull.CanPush, ActionsEnabled: pull.CanAct,
	}
	if pull.HeadChangedAt != nil {
		at := pull.HeadChangedAt.UTC()
		out.HeadChangedAt = &at
	}
	if state, ok := viewerStates[stateOf(pull.Mine)]; ok {
		out.ViewerReview = &gen.ViewerReview{State: state, CommitSha: pull.Mine.CommitSHA, SubmittedAt: pull.Mine.SubmittedAt.UTC()}
	}
	for _, l := range pull.Labels {
		out.Labels = append(out.Labels, gen.Label{Name: l.Name, Color: l.Color})
	}
	return gen.GetPull200JSONResponse(out), nil
}

// GetDiff implements getDiff.
func (s *Server) GetDiff(ctx context.Context, req gen.GetDiffRequestObject) (gen.GetDiffResponseObject, error) {
	type failed = gen.GetDiffdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	diff, err := review.Diff(ctx, p, ref)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	out := gen.Diff{
		BaseSha: diff.BaseSHA, HeadSha: diff.HeadSHA, Patch: diff.Patch, Partial: diff.Partial,
		Omitted: make([]gen.OmittedFile, 0, len(diff.Omitted)), MoreFiles: diff.MoreFiles, Url: diff.URL,
	}
	for _, f := range diff.Omitted {
		out.Omitted = append(out.Omitted, gen.OmittedFile{
			Path: f.Path, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions,
		})
	}
	return gen.GetDiff200JSONResponse(out), nil
}

// positive is n for the API, which leaves out a line that is not known.
func positive(n int) *int {
	if n < 1 {
		return nil
	}
	return &n
}

func sideOrNil(side string) *gen.Side {
	if side == "" {
		return nil
	}
	s := gen.Side(side)
	return &s
}

// ListReviewComments implements listReviewComments.
func (s *Server) ListReviewComments(
	ctx context.Context, req gen.ListReviewCommentsRequestObject,
) (gen.ListReviewCommentsResponseObject, error) {
	type failed = gen.ListReviewCommentsdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	comments, err := review.Comments(ctx, p, ref)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	out := gen.ReviewCommentList{Items: make([]gen.ReviewComment, 0, len(comments))}
	for i := range comments {
		out.Items = append(out.Items, reviewComment(&comments[i]))
	}
	return gen.ListReviewComments200JSONResponse(out), nil
}

// reviewComment is a line comment as the API gives it.
func reviewComment(c *store.ReviewComment) gen.ReviewComment {
	item := gen.ReviewComment{
		Id: c.ID, Author: gen.Actor{Login: c.AuthorLogin, Bot: c.AuthorIsBot}, Body: c.Body,
		Path: c.Path, Side: gen.Side(c.Side), Line: positive(c.Line), StartLine: positive(c.StartLine),
		StartSide: sideOrNil(c.StartSide), OriginalLine: positive(c.OriginalLine),
		CommitSha: c.CommitSHA, DiffHunk: c.DiffHunk, Outdated: c.Line < 1,
		CreatedAt: c.CreatedAt.UTC(), UpdatedAt: c.UpdatedAt.UTC(),
	}
	if c.Side == "" {
		// GitHub leaves the side out of a comment on a whole file.
		item.Side = gen.RIGHT
	}
	if c.InReplyToID != 0 {
		item.InReplyToId = &c.InReplyToID
	}
	return item
}

func draft(d *service.Draft) gen.Draft {
	out := gen.Draft{
		HeadSha: d.HeadSHA, Body: d.Body,
		Comments: make([]gen.DraftComment, 0, len(d.Comments)), Viewed: orEmpty(d.Viewed),
	}
	if !d.UpdatedAt.IsZero() {
		at := d.UpdatedAt.UTC()
		out.UpdatedAt = &at
	}
	for i := range d.Comments {
		c := &d.Comments[i]
		out.Comments = append(out.Comments, gen.DraftComment{
			Id: c.ID, Path: c.Path, Side: gen.Side(c.Side), Line: c.Line,
			StartLine: positive(c.StartLine), StartSide: sideOrNil(c.StartSide), Body: c.Body,
		})
	}
	return out
}

// orEmpty is s, never nil: the API writes an empty list as [].
func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GetDraft implements getDraft.
func (s *Server) GetDraft(ctx context.Context, req gen.GetDraftRequestObject) (gen.GetDraftResponseObject, error) {
	type failed = gen.GetDraftdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	d, err := review.Draft(ctx, p, ref, req.Params.HeadSha)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	return gen.GetDraft200JSONResponse(draft(d)), nil
}

// SaveDraft implements saveDraft.
func (s *Server) SaveDraft(ctx context.Context, req gen.SaveDraftRequestObject) (gen.SaveDraftResponseObject, error) {
	type failed = gen.SaveDraftdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	if req.Body == nil {
		return refuse[failed](ctx, http.StatusBadRequest, CodeBadRequest, "a draft is required"), nil
	}
	comments := make([]store.DraftComment, 0, len(req.Body.Comments))
	for i := range req.Body.Comments {
		c := &req.Body.Comments[i]
		comments = append(comments, store.DraftComment{
			ID: c.Id, Path: c.Path, Side: string(c.Side), Line: c.Line,
			StartLine: val(c.StartLine), StartSide: string(val(c.StartSide)), Body: c.Body,
		})
	}
	d, err := review.SaveDraft(ctx, p, ref, req.Body.HeadSha, req.Body.Body, comments)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	return gen.SaveDraft200JSONResponse(draft(d)), nil
}

// SetViewed implements setViewed.
func (s *Server) SetViewed(ctx context.Context, req gen.SetViewedRequestObject) (gen.SetViewedResponseObject, error) {
	type failed = gen.SetVieweddefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	if req.Body == nil {
		return refuse[failed](ctx, http.StatusBadRequest, CodeBadRequest, "a file is required"), nil
	}
	viewed, err := review.SetViewed(ctx, p, ref, req.Body.HeadSha, req.Body.Path, req.Body.Viewed)
	if err != nil {
		status, code, detail := s.reviewFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	return gen.SetViewed200JSONResponse{HeadSha: req.Body.HeadSha, Viewed: orEmpty(viewed)}, nil
}
