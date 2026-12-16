package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// fakeStatus answers with a report and records who asked for the detail.
type fakeStatus struct {
	report service.Report
	asked  int
}

func (f *fakeStatus) Report() service.Report { return f.report }

func (f *fakeStatus) SyncStatus(context.Context, auth.Principal) ([]service.SyncInstallation, error) {
	f.asked++
	return []service.SyncInstallation{{
		InstallationRepair: store.InstallationRepair{ID: 1, App: "app", Account: "acme"},
		Repos:              []store.BackfillRepo{{ID: 2, Owner: "acme", Name: "api", State: store.BackfillDone}},
	}}, nil
}

// signedInAdmin resolves goodSession to an admin.
type signedInAdmin struct{ fakeAuth }

func (*signedInAdmin) Resolve(context.Context, string) (*auth.Person, error) {
	return auth.NewAdmin(7, "root"), nil
}

func TestGetStatusNeedsNoSession(t *testing.T) {
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.FixedZone("x", 3600))
	fake := &fakeStatus{report: service.Report{State: service.StateDegraded, CheckedAt: at, Components: []service.Component{
		{ID: service.ComponentSync, State: service.StateDegraded, Summary: "work is waiting", At: &at},
	}}}
	rec := do(t, NewServer(&Options{Status: fake}).Handler(), http.MethodGet, BasePath+"/status", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status = %d %s", rec.Code, rec.Body)
	}
	var got gen.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "degraded" || got.CheckedAt == nil || len(got.Components) != 1 || got.Components[0].Id != gen.Sync ||
		got.Components[0].At == nil || got.Components[0].At.Location() != time.UTC {
		t.Errorf("GET /status = %s", rec.Body)
	}
}

func TestGetSyncStatusIsForAdmins(t *testing.T) {
	fake := new(fakeStatus)
	rec := do(t, NewServer(&Options{Auth: new(signedIn), Status: fake}).Handler(), http.MethodGet, BasePath+"/status/sync", goodSession, "")
	if rec.Code != http.StatusForbidden || fake.asked != 0 {
		t.Errorf("GET /status/sync as a person = %d, asked %d times; want 403 and nothing asked", rec.Code, fake.asked)
	}
	rec = do(t, NewServer(&Options{Auth: new(signedInAdmin), Status: fake}).Handler(), http.MethodGet, BasePath+"/status/sync", goodSession, "")
	var got gen.SyncStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(got.Installations) != 1 || got.Installations[0].Repositories[0].Backfill != gen.SyncRepositoryBackfillDone {
		t.Errorf("GET /status/sync as an admin = %d %s", rec.Code, rec.Body)
	}
}
