package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
)

// Searcher is the service behind search. *service.Search implements it.
type Searcher interface {
	Enabled() bool
	Search(ctx context.Context, p auth.Principal, req *service.SearchRequest) (service.SearchResult, error)
}

// Search's problem codes.
const (
	CodeSearchDisabled    Code = "search_disabled"
	CodeSearchUnavailable Code = "search_unavailable"
)

// searchFailure maps what the search service returns to a status and a
// code.
func (s *Server) searchFailure(ctx context.Context, err error) (status int, code Code, detail string) {
	var qe *service.QueryError
	switch {
	case errors.As(err, &qe):
		return http.StatusBadRequest, CodeBadRequest, qe.Error()
	case errors.Is(err, service.ErrQueryTooLong), errors.Is(err, service.ErrBadSearch):
		return http.StatusBadRequest, CodeBadRequest, err.Error()
	case errors.Is(err, service.ErrBadPageToken):
		return http.StatusBadRequest, CodeBadRequest, "page_token is not one this API issued"
	case errors.Is(err, service.ErrSearchDisabled):
		return http.StatusNotImplemented, CodeSearchDisabled, "search is not enabled on this lore"
	case errors.Is(err, service.ErrSearchUnavailable):
		return http.StatusServiceUnavailable, CodeSearchUnavailable, "search is not answering; try again shortly"
	case errors.Is(err, service.ErrTooManySearches):
		return http.StatusTooManyRequests, CodeRateLimited, "too many searches at once"
	}
	status, code = s.failure(ctx, err)
	return status, code, ""
}

// Search implements search.
func (s *Server) Search(ctx context.Context, req gen.SearchRequestObject) (gen.SearchResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.SearchResponseObject, error) {
		return gen.SearchdefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, detail), StatusCode: status}, nil
	}
	p, ok := auth.FromContext(ctx)
	if !ok {
		return fail(http.StatusUnauthorized, CodeUnauthenticated, "")
	}
	if s.search == nil || !s.search.Enabled() {
		return fail(s.searchFailure(ctx, service.ErrSearchDisabled))
	}
	in := service.SearchIn(val(req.Params.In))
	res, err := s.search.Search(ctx, p, &service.SearchRequest{
		Q: req.Params.Q, In: in, Sort: service.SearchSort(val(req.Params.Sort)),
		PageToken: val(req.Params.PageToken), Limit: val(req.Params.Limit),
	})
	if err != nil {
		return fail(s.searchFailure(ctx, err))
	}
	if in == "" {
		in = service.InThreads
	}
	return gen.Search200JSONResponse(searchResult(&res, in)), nil
}

func searchResult(res *service.SearchResult, in service.SearchIn) gen.SearchResult {
	out := gen.SearchResult{
		Query: searchQuery(&res.Query), In: gen.SearchResultIn(in),
		ThreadsTotal: res.ThreadsTotal, CommentsTotal: res.CommentsTotal, Facets: searchFacets(&res.Facets),
	}
	if res.Next != "" {
		out.NextPageToken = &res.Next
	}
	switch in {
	case service.InComments:
		hits := make([]gen.CommentHit, 0, len(res.Comments))
		for i := range res.Comments {
			hits = append(hits, commentHit(&res.Comments[i]))
		}
		out.Comments = &hits
	default:
		hits := make([]gen.ThreadHit, 0, len(res.Threads))
		for i := range res.Threads {
			hits = append(hits, threadHit(&res.Threads[i]))
		}
		out.Threads = &hits
	}
	return out
}

func searchQuery(q *service.Query) gen.SearchQuery {
	out := gen.SearchQuery{Text: q.Text(), Filters: []gen.SearchFilter{}, Refs: []gen.SearchRef{}}
	for _, t := range q.Terms {
		if t.Prefix != "" {
			out.Filters = append(out.Filters, gen.SearchFilter{Prefix: t.Prefix, Value: t.Value, Negated: t.Negated})
		}
	}
	for _, r := range q.Refs {
		ref := gen.SearchRef{Number: r.Number}
		if r.Owner != "" {
			ref.Owner, ref.Name = &r.Owner, &r.Name
		}
		out.Refs = append(out.Refs, ref)
	}
	return out
}

func segments(in []service.Segment) []gen.Segment {
	out := make([]gen.Segment, 0, len(in))
	for _, s := range in {
		out = append(out, gen.Segment{Text: s.Text, Mark: s.Mark})
	}
	return out
}

func threadHit(h *service.ThreadHit) gen.ThreadHit {
	hit := gen.ThreadHit{
		Repository: gen.RepositoryRef{Id: h.RepoID, Owner: h.Owner, Name: h.Repo},
		Number:     h.Number, Kind: gen.ThreadHitKind(h.Kind), Title: h.Title,
		Author: gen.Actor{Login: h.AuthorLogin, Bot: h.AuthorIsBot},
		State:  gen.ThreadHitState(h.State), Draft: h.Draft,
		Checks: gen.ThreadHitChecks(checks(h.ChecksState)), ReviewDecision: gen.ThreadHitReviewDecision(decision(h.ReviewDecision)),
		Labels:    make([]gen.Label, 0, len(h.Labels)),
		Additions: h.Additions, Deletions: h.Deletions, ChangedFiles: h.ChangedFiles,
		HeadSha: h.HeadSHA, CreatedAt: h.CreatedAt.UTC(), LastActivityAt: h.UpdatedAt.UTC(),
		TitleSegments: segments(h.TitleSegments), Snippet: segments(h.Snippet), Named: h.Named,
	}
	if len(hit.TitleSegments) == 0 {
		hit.TitleSegments = []gen.Segment{{Text: h.Title}}
	}
	for _, l := range h.Labels {
		hit.Labels = append(hit.Labels, gen.Label{Name: l.Name, Color: l.Color})
	}
	return hit
}

func commentHit(h *service.CommentHit) gen.CommentHit {
	return gen.CommentHit{
		Id:          h.Kind + "-" + strconv.FormatInt(h.ID, 10),
		Repository:  gen.RepositoryRef{Id: h.RepoID, Owner: h.Owner, Name: h.Repo},
		Number:      h.Number,
		ThreadTitle: h.ThreadTitle, ThreadState: gen.CommentHitThreadState(h.ThreadState),
		ThreadKind: gen.CommentHitThreadKind(h.ThreadKind),
		Author:     gen.Actor{Login: h.AuthorLogin, Bot: h.AuthorIsBot},
		CreatedAt:  h.CreatedAt.UTC(), Snippet: segments(h.Snippet),
	}
}

func searchFacets(f *service.Facets) gen.SearchFacets {
	counts := func(in []service.FacetValue) []gen.FacetCount {
		out := make([]gen.FacetCount, 0, len(in))
		for _, v := range in {
			out = append(out, gen.FacetCount{Value: v.Value, Count: v.Count})
		}
		return out
	}
	out := gen.SearchFacets{
		Kind: counts(f.Kind), State: counts(f.State), Bot: counts(f.Bot), Author: counts(f.Author), Label: counts(f.Label),
		Repository: make([]gen.RepositoryFacet, 0, len(f.Repo)),
	}
	for _, r := range f.Repo {
		out.Repository = append(out.Repository, gen.RepositoryFacet{
			Repository: gen.RepositoryRef{Id: r.ID, Owner: r.Owner, Name: r.Name}, Count: r.Count,
		})
	}
	return out
}
