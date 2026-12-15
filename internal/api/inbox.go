package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// Inbox is the service behind the inbox operations. *service.Inbox
// implements it.
type Inbox interface {
	Counts(ctx context.Context, p auth.Principal, f service.Filter) ([]service.ViewCount, error)
	View(ctx context.Context, p auth.Principal, view store.InboxView, f service.Filter, token string, limit int) (service.Page, error)
	Repositories(ctx context.Context, p auth.Principal, view store.InboxView) ([]store.InboxRepository, error)
}

// GitHub's computed answers, as the projections keep them, and what the
// API calls them. Anything else, an answer not yet known included, is
// "none".
var (
	checksOf = map[string]string{
		"SUCCESS":  "passing",
		"FAILURE":  "failing",
		"ERROR":    "failing",
		"PENDING":  "pending",
		"EXPECTED": "pending",
	}
	decisionOf = map[string]string{
		gitHubApproved:      "approved",
		"CHANGES_REQUESTED": "changes_requested",
		"REVIEW_REQUIRED":   "review_required",
	}
)

const (
	none = "none"
	// gitHubApproved is GitHub's name for an approving review and for a
	// pull request with the approvals it needs.
	gitHubApproved = "APPROVED"
)

// checks is the API's word for a check rollup state.
func checks(state string) string {
	if c, ok := checksOf[state]; ok {
		return c
	}
	return none
}

// decision is the API's word for a review decision.
func decision(d string) string {
	if c, ok := decisionOf[d]; ok {
		return c
	}
	return none
}

// val is what an optional parameter holds, or the zero value.
func val[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// inboxFailure maps what the inbox service returns to a status and a
// code.
func (s *Server) inboxFailure(ctx context.Context, err error) (status int, code Code, detail string) {
	switch {
	case errors.Is(err, service.ErrUnknownView):
		return http.StatusNotFound, CodeNotFound, "there is no such view"
	case errors.Is(err, service.ErrBadPageToken):
		return http.StatusBadRequest, CodeBadRequest, "page_token is not one this API issued"
	case errors.Is(err, service.ErrNotAPerson):
		return http.StatusForbidden, CodeForbidden, "an inbox belongs to a person"
	}
	status, code = s.failure(ctx, err)
	return status, code, ""
}

// inboxFilter is the narrowing a request asks for, or false when its
// author is not a kind there is: an inbox that ignored it would show
// what the caller asked to leave out.
func inboxFilter(owner, repo *string, author string) (service.Filter, bool) {
	f := service.Filter{Owner: val(owner), Repo: val(repo), Author: store.AuthorKind(author)}
	switch f.Author {
	case "", store.AuthorPeople, store.AuthorBots:
		return f, true
	}
	return service.Filter{}, false
}

const badAuthor = "author is people or bots"

// inboxFor returns the inbox service and who is asking, or false when
// either is missing.
func (s *Server) inboxFor(ctx context.Context) (Inbox, auth.Principal, bool) {
	p, ok := auth.FromContext(ctx)
	return s.inbox, p, ok && s.inbox != nil
}

// GetInbox implements getInbox.
func (s *Server) GetInbox(ctx context.Context, req gen.GetInboxRequestObject) (gen.GetInboxResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.GetInboxResponseObject, error) {
		return gen.GetInboxdefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, detail), StatusCode: status}, nil
	}
	inbox, p, ok := s.inboxFor(ctx)
	if !ok {
		return fail(http.StatusServiceUnavailable, CodeUnavailable, "")
	}
	filter, ok := inboxFilter(req.Params.Owner, req.Params.Repo, string(val(req.Params.Author)))
	if !ok {
		return fail(http.StatusBadRequest, CodeBadRequest, badAuthor)
	}
	counts, err := inbox.Counts(ctx, p, filter)
	if err != nil {
		return fail(s.inboxFailure(ctx, err))
	}
	out := gen.Inbox{Views: make([]gen.InboxView, 0, len(counts))}
	for _, c := range counts {
		out.Views = append(out.Views, gen.InboxView{Id: string(c.View), Count: c.Count})
	}
	return gen.GetInbox200JSONResponse(out), nil
}

// ListView implements listView.
func (s *Server) ListView(ctx context.Context, req gen.ListViewRequestObject) (gen.ListViewResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.ListViewResponseObject, error) {
		return gen.ListViewdefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, detail), StatusCode: status}, nil
	}
	inbox, p, ok := s.inboxFor(ctx)
	if !ok {
		return fail(http.StatusServiceUnavailable, CodeUnavailable, "")
	}
	filter, ok := inboxFilter(req.Params.Owner, req.Params.Repo, string(val(req.Params.Author)))
	if !ok {
		return fail(http.StatusBadRequest, CodeBadRequest, badAuthor)
	}
	page, err := inbox.View(ctx, p, store.InboxView(req.View), filter, val(req.Params.PageToken), val(req.Params.Limit))
	if err != nil {
		return fail(s.inboxFailure(ctx, err))
	}
	out := gen.InboxPage{Items: make([]gen.InboxRow, 0, len(page.Rows))}
	for i := range page.Rows {
		out.Items = append(out.Items, inboxRow(&page.Rows[i]))
	}
	if page.Next != "" {
		out.NextPageToken = &page.Next
	}
	return gen.ListView200JSONResponse(out), nil
}

// ListViewRepositories implements listViewRepositories.
func (s *Server) ListViewRepositories(
	ctx context.Context, req gen.ListViewRepositoriesRequestObject,
) (gen.ListViewRepositoriesResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.ListViewRepositoriesResponseObject, error) {
		return gen.ListViewRepositoriesdefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, detail), StatusCode: status}, nil
	}
	inbox, p, ok := s.inboxFor(ctx)
	if !ok {
		return fail(http.StatusServiceUnavailable, CodeUnavailable, "")
	}
	repos, err := inbox.Repositories(ctx, p, store.InboxView(req.View))
	if err != nil {
		return fail(s.inboxFailure(ctx, err))
	}
	out := gen.InboxRepositories{Items: make([]gen.InboxRepository, 0, len(repos))}
	for i := range repos {
		r := &repos[i]
		out.Items = append(out.Items, gen.InboxRepository{
			Repository: gen.RepositoryRef{Id: r.RepoID, Owner: r.Owner, Name: r.Repo}, People: r.People, Bots: r.Bots,
		})
	}
	return gen.ListViewRepositories200JSONResponse(out), nil
}

func inboxRow(r *service.Row) gen.InboxRow {
	row := gen.InboxRow{
		Repository: gen.RepositoryRef{Id: r.RepoID, Owner: r.Owner, Name: r.Repo},
		Number:     r.Number, Title: r.Title,
		Author: gen.Actor{Login: r.AuthorLogin, Bot: r.AuthorIsBot},
		State:  gen.InboxRowState(r.State), Draft: r.Draft,
		Checks: gen.InboxRowChecks(checks(r.ChecksState)), ReviewDecision: gen.InboxRowReviewDecision(decision(r.ReviewDecision)),
		Labels:    make([]gen.Label, 0, len(r.Labels)),
		Additions: r.Additions, Deletions: r.Deletions, ChangedFiles: r.ChangedFiles,
		HeadSha: r.HeadSHA, LastActivityAt: r.UpdatedAt.UTC(), Reason: r.Reason,
	}
	for _, l := range r.Labels {
		row.Labels = append(row.Labels, gen.Label{Name: l.Name, Color: l.Color})
	}
	return row
}
