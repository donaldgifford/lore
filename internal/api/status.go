package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
)

// StatusReporter is the status. *service.Status implements it.
type StatusReporter interface {
	// Report is the last report computed: it reads nothing.
	Report() service.Report
	SyncStatus(ctx context.Context, p auth.Principal) ([]service.SyncInstallation, error)
}

// GetStatus answers from the last report, without a session, and asks
// nothing of the store: it answers while Postgres is down.
func (s *Server) GetStatus(context.Context, gen.GetStatusRequestObject) (gen.GetStatusResponseObject, error) {
	if s.status == nil {
		return gen.GetStatus200JSONResponse{State: gen.Unknown, Components: []gen.StatusComponent{}}, nil
	}
	return gen.GetStatus200JSONResponse(statusReport(s.status.Report())), nil
}

func statusReport(r service.Report) gen.Status {
	out := gen.Status{State: gen.ComponentState(r.State), Components: make([]gen.StatusComponent, len(r.Components))}
	if !r.CheckedAt.IsZero() {
		at := r.CheckedAt.UTC()
		out.CheckedAt = &at
	}
	for i := range r.Components {
		c := &r.Components[i]
		out.Components[i] = gen.StatusComponent{
			Id: gen.StatusComponentId(c.ID), State: gen.ComponentState(c.State), Summary: c.Summary, At: utc(c.At),
		}
	}
	return out
}

// GetSyncStatus is each installation and repository, for an admin.
func (s *Server) GetSyncStatus(ctx context.Context, _ gen.GetSyncStatusRequestObject) (gen.GetSyncStatusResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.GetSyncStatusResponseObject, error) {
		return gen.GetSyncStatusdefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, detail), StatusCode: status}, nil
	}
	p, ok := auth.FromContext(ctx)
	if !ok {
		return fail(http.StatusUnauthorized, CodeUnauthenticated, "")
	}
	if !p.Admin() {
		return fail(http.StatusForbidden, CodeForbidden, "the sync status is for admins")
	}
	if s.status == nil {
		return fail(http.StatusServiceUnavailable, CodeUnavailable, "")
	}
	ins, err := s.status.SyncStatus(ctx, p)
	switch {
	case errors.Is(err, service.ErrAdminOnly):
		return fail(http.StatusForbidden, CodeForbidden, "the sync status is for admins")
	case err != nil:
		return nil, err
	}
	out := gen.SyncStatus{Installations: make([]gen.SyncInstallation, len(ins))}
	for i := range ins {
		out.Installations[i] = syncInstallation(&ins[i])
	}
	return gen.GetSyncStatus200JSONResponse(out), nil
}

func syncInstallation(in *service.SyncInstallation) gen.SyncInstallation {
	out := gen.SyncInstallation{
		Id: in.ID, App: in.App, Account: in.Account, RepairedThrough: utc(in.RepairedThrough), LastRepairAt: utc(in.LastRepairAt),
		LastRepairError: in.LastRepairError, Repositories: make([]gen.SyncRepository, len(in.Repos)),
	}
	if b := in.Budget; b != nil {
		budget := gen.Budget{Resources: make([]gen.ResourceBudget, len(b.Resources))}
		for i, r := range b.Resources {
			budget.Resources[i] = gen.ResourceBudget{
				Name:      gen.ResourceBudgetName(r.Name),
				Limit:     r.Limit,
				Remaining: r.Remaining,
				ResetAt:   r.Reset.UTC(),
			}
		}
		if !b.RetryAt.IsZero() {
			budget.RetryAt = utc(&b.RetryAt)
		}
		out.Budget = &budget
	}
	for i := range in.Repos {
		r := &in.Repos[i]
		out.Repositories[i] = gen.SyncRepository{
			Repository: gen.RepositoryRef{Id: r.ID, Owner: r.Owner, Name: r.Name}, Backfill: gen.SyncRepositoryBackfill(r.State),
			BackfillStartedAt: utc(r.StartedAt), BackfillDoneAt: utc(r.DoneAt),
		}
	}
	return out
}

// utc is a time in UTC, or nil.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
