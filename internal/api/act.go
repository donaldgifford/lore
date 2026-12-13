package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// actionFailure is the problem an action that failed answers with.
// GitHub's refusal is passed on as GitHub's, in its words (ADR-0005);
// everything else is what the review reads answer.
func (s *Server) actionFailure(ctx context.Context, err error) gen.Problem {
	var (
		moved   *service.HeadMovedError
		refused *service.RefusedError
	)
	switch {
	case errors.Is(err, service.ErrActionsOff):
		return problem(ctx, http.StatusForbidden, CodeForbidden, "actions are turned off: lore is read only here")
	case errors.As(err, &moved):
		p := problem(ctx, http.StatusConflict, CodeHeadMoved,
			"the pull request has new commits since the one you were shown, so it was not approved")
		p.HeadSha, p.ChangesUrl = &moved.Head, &moved.URL
		return p
	case errors.As(err, &refused):
		return problem(ctx, refused.Status, CodeGitHubRefused, refused.Message)
	}
	status, code, detail := s.reviewFailure(ctx, err)
	return problem(ctx, status, code, detail)
}

// failed builds an operation's problem response from a problem.
func failed[T refusal](p gen.Problem) T { //nolint:gocritic // hugeParam: a response is built from the value
	return T(struct {
		Body       gen.Problem
		StatusCode int
	}{Body: p, StatusCode: p.Status})
}

func sent(out *service.Sent) gen.Sent {
	res := gen.Sent{Id: out.ID, Url: out.URL, At: out.At.UTC()}
	if out.State != "" {
		res.State = &out.State
	}
	return res
}

// SubmitReview implements submitReview.
func (s *Server) SubmitReview(ctx context.Context, req gen.SubmitReviewRequestObject) (gen.SubmitReviewResponseObject, error) {
	type refused = gen.SubmitReviewdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[refused](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	if req.Body == nil {
		return refuse[refused](ctx, http.StatusBadRequest, CodeBadRequest, "a review is required"), nil
	}
	in := &service.ReviewInput{
		HeadSHA: req.Body.HeadSha, Event: string(req.Body.Event), Body: req.Body.Body,
		Comments: make([]store.DraftComment, 0, len(req.Body.Comments)), RequestID: requestIDFrom(ctx),
	}
	for i := range req.Body.Comments {
		c := &req.Body.Comments[i]
		in.Comments = append(in.Comments, store.DraftComment{
			ID: c.Id, Path: c.Path, Side: string(c.Side), Line: c.Line,
			StartLine: val(c.StartLine), StartSide: string(val(c.StartSide)), Body: c.Body,
		})
	}
	out, err := review.SubmitReview(ctx, p, ref, in)
	if err != nil {
		return failed[refused](s.actionFailure(ctx, err)), nil
	}
	return gen.SubmitReview201JSONResponse(sent(out)), nil
}

// Comment implements comment.
func (s *Server) Comment(ctx context.Context, req gen.CommentRequestObject) (gen.CommentResponseObject, error) {
	type refused = gen.CommentdefaultApplicationProblemPlusJSONResponse
	review, p, ref, ok := s.reviewFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[refused](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	if req.Body == nil {
		return refuse[refused](ctx, http.StatusBadRequest, CodeBadRequest, "a comment is required"), nil
	}
	out, err := review.Comment(ctx, p, ref, req.Body.Body, requestIDFrom(ctx))
	if err != nil {
		return failed[refused](s.actionFailure(ctx, err)), nil
	}
	return gen.Comment201JSONResponse(sent(out)), nil
}
