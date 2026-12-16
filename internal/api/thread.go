package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// Threads is the service behind the thread page. *service.Threads
// implements it.
type Threads interface {
	Thread(ctx context.Context, p auth.Principal, ref service.PullRef) (*service.Thread, error)
	Entries(ctx context.Context, p auth.Principal, ref service.PullRef, q service.EntriesQuery) (*service.EntryPage, error)
}

// threadFailure maps what the threads service returns to a status, a
// code and a detail. A thread that does not exist and one the caller may
// not see answer alike.
func (s *Server) threadFailure(ctx context.Context, err error) (status int, code Code, detail string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, "there is no such thread"
	case errors.Is(err, service.ErrInvalid):
		return http.StatusBadRequest, CodeBadRequest, strings.TrimPrefix(err.Error(), service.ErrInvalid.Error()+": ")
	}
	status, code = s.failure(ctx, err)
	return status, code, ""
}

func (s *Server) threadsFor(ctx context.Context, owner, repo string, number int) (Threads, auth.Principal, service.PullRef, bool) {
	p, ok := auth.FromContext(ctx)
	return s.threads, p, service.PullRef{Owner: owner, Repo: repo, Number: number}, ok && s.threads != nil
}

// GetThread implements getThread.
func (s *Server) GetThread(ctx context.Context, req gen.GetThreadRequestObject) (gen.GetThreadResponseObject, error) {
	type failed = gen.GetThreaddefaultApplicationProblemPlusJSONResponse
	threads, p, ref, ok := s.threadsFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	t, err := threads.Thread(ctx, p, ref)
	if err != nil {
		status, code, detail := s.threadFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	out := gen.Thread{
		Repository: gen.RepositoryRef{Id: t.RepoID, Owner: t.Owner, Name: t.Repo},
		Number:     t.Number, Kind: gen.ThreadKind(t.Kind), Title: t.Title, Body: t.Body,
		BodiesStored: t.BodiesStored, Author: gen.Actor{Login: t.AuthorLogin, Bot: t.AuthorIsBot},
		State: gen.ThreadState(t.State), Draft: t.Draft, Comments: t.CommentsCount,
		Labels: make([]gen.Label, 0, len(t.Labels)), Assignees: make([]gen.Actor, 0, len(t.Assignees)),
		CreatedAt: t.CreatedAt.UTC(), LastActivityAt: t.UpdatedAt.UTC(), Url: t.URL,
		ClosedAt: utcOrNil(t.ClosedAt), MergedAt: utcOrNil(t.MergedAt),
	}
	if t.StateReason != "" {
		out.StateReason = &t.StateReason
	}
	for _, l := range t.Labels {
		out.Labels = append(out.Labels, gen.Label{Name: l.Name, Color: l.Color})
	}
	for _, a := range t.Assignees {
		out.Assignees = append(out.Assignees, gen.Actor{Login: a.Login, Bot: a.Bot})
	}
	return gen.GetThread200JSONResponse(out), nil
}

// ListEntries implements listEntries.
func (s *Server) ListEntries(ctx context.Context, req gen.ListEntriesRequestObject) (gen.ListEntriesResponseObject, error) {
	type failed = gen.ListEntriesdefaultApplicationProblemPlusJSONResponse
	threads, p, ref, ok := s.threadsFor(ctx, req.Owner, req.Repo, req.Number)
	if !ok {
		return refuse[failed](ctx, http.StatusServiceUnavailable, CodeUnavailable, ""), nil
	}
	q := service.EntriesQuery{PageToken: val(req.Params.PageToken), At: val(req.Params.At), Limit: val(req.Params.Limit)}
	page, err := threads.Entries(ctx, p, ref, q)
	if err != nil {
		status, code, detail := s.threadFailure(ctx, err)
		return refuse[failed](ctx, status, code, detail), nil
	}
	out := gen.EntryPage{Items: make([]gen.Entry, 0, len(page.Entries))}
	for i := range page.Entries {
		out.Items = append(out.Items, entry(&page.Entries[i]))
	}
	if page.Next != "" {
		out.NextPageToken = &page.Next
	}
	if page.Previous != "" {
		out.PreviousPageToken = &page.Previous
	}
	return gen.ListEntries200JSONResponse(out), nil
}

// entry is one item of a conversation as the API gives it.
func entry(e *service.Entry) gen.Entry {
	out := gen.Entry{Id: e.ID, Kind: gen.EntryKind(e.Kind), At: e.At.UTC()}
	if e.AuthorLogin != "" {
		out.Author = &gen.Actor{Login: e.AuthorLogin, Bot: e.AuthorIsBot}
	}
	switch e.Kind {
	case service.EntryEvent:
		out.Event = &e.Event
		if e.Subject != "" {
			out.Subject = &e.Subject
		}
		return out
	case service.EntryReview:
		state := gen.EntryReviewState(strings.ToLower(e.ReviewState))
		if state.Valid() {
			out.ReviewState = &state
		}
		comments := make([]gen.ReviewComment, 0, len(e.Comments))
		for i := range e.Comments {
			comments = append(comments, reviewComment(&e.Comments[i]))
		}
		out.Comments = &comments
	case service.EntryReviewComment:
		c := reviewComment(e.ReviewComment)
		out.ReviewComment = &c
	}
	out.Body = &e.Body
	return out
}

// utcOrNil is t in UTC, or nil when it is not known.
func utcOrNil(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
