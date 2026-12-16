package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

var (
	statusNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	errAway   = errors.New("away")
)

// healthyStore answers as a store of a lore that is caught up.
type healthyStore struct {
	pingErr   error
	delivery  time.Time
	waiting   map[store.OutboxKind]time.Time
	repairs   []store.InstallationRepair
	repos     []store.BackfillRepo
	live      bool
	repairErr error
}

func newHealthyStore() *healthyStore {
	repaired := statusNow.Add(-10 * time.Minute)
	done := statusNow.Add(-48 * time.Hour)
	return &healthyStore{
		delivery: statusNow.Add(-time.Minute),
		waiting:  map[store.OutboxKind]time.Time{},
		repairs:  []store.InstallationRepair{{ID: 1, App: "app", Account: "acme", LastRepairAt: &repaired}},
		repos:    []store.BackfillRepo{{ID: 10, InstallationID: 1, Owner: "acme", Name: "api", State: store.BackfillDone, DoneAt: &done}},
		live:     true,
	}
}

func (f *healthyStore) Ping(context.Context) error { return f.pingErr }

func (f *healthyStore) LatestDelivery(context.Context) (time.Time, bool, error) {
	return f.delivery, !f.delivery.IsZero(), nil
}

func (f *healthyStore) OldestWaiting(_ context.Context, kinds ...store.OutboxKind) (time.Time, bool, error) {
	var oldest time.Time
	for _, k := range kinds {
		if at, ok := f.waiting[k]; ok && (oldest.IsZero() || at.Before(oldest)) {
			oldest = at
		}
	}
	return oldest, !oldest.IsZero(), nil
}

func (f *healthyStore) InstallationRepairs(context.Context) ([]store.InstallationRepair, error) {
	return f.repairs, f.repairErr
}

func (f *healthyStore) BackfillRepos(context.Context) ([]store.BackfillRepo, error) {
	return f.repos, nil
}

func (f *healthyStore) LiveSearchIndex(context.Context) (store.SearchIndex, bool, error) {
	built := statusNow.Add(-time.Hour)
	return store.SearchIndex{Suffix: "a", BuiltAt: &built}, f.live, nil
}

// healthyTemporal answers as a Temporal with a worker polling.
type healthyTemporal struct {
	healthErr error
	poll      time.Time
	budget    Budget
	budgetErr error
	check     IndexCheck
}

func newHealthyTemporal() *healthyTemporal {
	return &healthyTemporal{
		poll:   statusNow.Add(-5 * time.Second),
		budget: Budget{Resources: []ResourceBudget{{Name: "core", Limit: 5000, Remaining: 4000, Reset: statusNow.Add(time.Hour)}}},
		check:  IndexCheck{At: statusNow.Add(-6 * time.Hour)},
	}
}

func (f *healthyTemporal) CheckHealth(context.Context) error { return f.healthErr }

func (f *healthyTemporal) LastPoll(context.Context) (time.Time, bool, error) {
	return f.poll, !f.poll.IsZero(), nil
}

func (f *healthyTemporal) Budget(context.Context, int64) (Budget, error) {
	return f.budget, f.budgetErr
}

func (f *healthyTemporal) LastIndexCheck(context.Context) (IndexCheck, bool, error) {
	return f.check, true, nil
}

type sealCheck struct{ err error }

func (s sealCheck) Check(context.Context) error { return s.err }

func newTestStatus(st *healthyStore, tc *healthyTemporal, sc *sealCheck) *Status {
	return NewStatus(&StatusOptions{
		Reader: st, Temporal: tc, Sealer: sc, SearchEnabled: true, RepairEvery: time.Hour,
		Now: func() time.Time { return statusNow },
	})
}

func states(r *Report) map[ComponentID]State {
	out := map[ComponentID]State{}
	for _, c := range r.Components {
		out[c.ID] = c.State
	}
	return out
}

func TestStatusIsUnknownBeforeTheFirstRefresh(t *testing.T) {
	s := newTestStatus(newHealthyStore(), newHealthyTemporal(), &sealCheck{})
	r := s.Report()
	if r.State != StateUnknown || !r.CheckedAt.IsZero() || len(r.Components) != 11 {
		t.Fatalf("Report() = %+v, want 11 components, unknown, never checked", r)
	}
	for _, c := range r.Components {
		if c.State != StateUnknown {
			t.Errorf("%s = %s before the first refresh, want unknown", c.ID, c.State)
		}
	}
}

func TestStatusAllWell(t *testing.T) {
	s := newTestStatus(newHealthyStore(), newHealthyTemporal(), &sealCheck{})
	s.Refresh(t.Context())
	r := s.Report()
	for id, st := range states(&r) {
		if st != StateOperational {
			t.Errorf("%s = %s, want operational", id, st)
		}
	}
	if r.State != StateOperational || !r.CheckedAt.Equal(statusNow) {
		t.Errorf("Report() = %s at %v, want operational at %v", r.State, r.CheckedAt, statusNow)
	}
}

// TestEachComponentOnItsOwn breaks one thing at a time: exactly the
// components that depend on it change.
func TestEachComponentOnItsOwn(t *testing.T) {
	tests := []struct {
		name    string
		breakIt func(*healthyStore, *healthyTemporal, *sealCheck)
		want    map[ComponentID]State
	}{
		{"postgres", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) { st.pingErr = errAway }, map[ComponentID]State{
			ComponentPostgres: StateDown, ComponentWebhooks: StateUnknown, ComponentSync: StateUnknown, ComponentRepair: StateUnknown,
			ComponentBackfill: StateUnknown, ComponentSearch: StateUnknown, ComponentBudget: StateUnknown,
		}},
		{"temporal", func(_ *healthyStore, tc *healthyTemporal, _ *sealCheck) { tc.healthErr = errAway }, map[ComponentID]State{
			ComponentTemporal: StateDown, ComponentWorkers: StateUnknown, ComponentBudget: StateUnknown,
		}},
		{"workers", func(_ *healthyStore, tc *healthyTemporal, _ *sealCheck) { tc.poll = statusNow.Add(-10 * time.Minute) }, map[ComponentID]State{
			ComponentWorkers: StateDown,
		}},
		{"webhooks", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) { st.delivery = statusNow.Add(-30 * time.Hour) }, map[ComponentID]State{
			ComponentWebhooks: StateDegraded,
		}},
		{"sync slow", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) {
			st.waiting[store.OutboxSyncThread] = statusNow.Add(-20 * time.Minute)
		}, map[ComponentID]State{ComponentSync: StateDegraded}},
		{"sync stuck", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) {
			st.waiting[store.OutboxSyncHead] = statusNow.Add(-2 * time.Hour)
		}, map[ComponentID]State{ComponentSync: StateDown}},
		{"repair failed", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) { st.repairs[0].LastRepairError = "boom" }, map[ComponentID]State{
			ComponentRepair: StateDegraded,
		}},
		{"repair late", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) {
			late := statusNow.Add(-4 * time.Hour)
			st.repairs[0].LastRepairAt = &late
		}, map[ComponentID]State{ComponentRepair: StateDegraded}},
		{"backfill", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) { st.repos[0].State = store.BackfillRunning }, map[ComponentID]State{
			ComponentBackfill: StateDegraded,
		}},
		{"budget", func(_ *healthyStore, tc *healthyTemporal, _ *sealCheck) { tc.budget.Resources[0].Remaining = 10 }, map[ComponentID]State{
			ComponentBudget: StateDegraded,
		}},
		{"budget unread", func(_ *healthyStore, tc *healthyTemporal, _ *sealCheck) { tc.budgetErr = errAway }, map[ComponentID]State{
			ComponentBudget: StateUnknown,
		}},
		{"openbao", func(_ *healthyStore, _ *healthyTemporal, sc *sealCheck) { sc.err = errAway }, map[ComponentID]State{
			ComponentOpenBao: StateDown,
		}},
		{"no index", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) { st.live = false }, map[ComponentID]State{
			ComponentSearch: StateDown,
		}},
		{"index lag", func(st *healthyStore, _ *healthyTemporal, _ *sealCheck) {
			st.waiting[store.OutboxIndex] = statusNow.Add(-10 * time.Minute)
		}, map[ComponentID]State{ComponentSearch: StateDegraded}},
		{"index differs", func(_ *healthyStore, tc *healthyTemporal, _ *sealCheck) { tc.check.Unexpected = 3 }, map[ComponentID]State{
			ComponentSearch: StateDegraded,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, tc, sc := newHealthyStore(), newHealthyTemporal(), &sealCheck{}
			tt.breakIt(st, tc, sc)
			s := newTestStatus(st, tc, sc)
			s.Refresh(t.Context())
			r := s.Report()
			for id, got := range states(&r) {
				want, changed := tt.want[id]
				if !changed {
					want = StateOperational
				}
				if got != want {
					t.Errorf("%s = %s, want %s", id, got, want)
				}
			}
		})
	}
}

func TestOverall(t *testing.T) {
	c := func(states ...State) []Component {
		out := make([]Component, len(states))
		for i, s := range states {
			out[i] = Component{State: s}
		}
		return out
	}
	tests := []struct {
		in   []Component
		want State
	}{
		{c(StateOperational, StateUnknown), StateOperational},
		{c(StateOperational, StateDegraded, StateUnknown), StateDegraded},
		{c(StateDegraded, StateDown), StateDown},
		{c(StateUnknown, StateUnknown), StateUnknown},
	}
	for _, tt := range tests {
		if got := overall(tt.in); got != tt.want {
			t.Errorf("overall(%v) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestStatusLeavesOutWhatLoreRunsWithout(t *testing.T) {
	s := NewStatus(&StatusOptions{Reader: newHealthyStore()})
	r := s.Report()
	for _, c := range r.Components {
		switch c.ID {
		case ComponentTemporal, ComponentWorkers, ComponentBudget, ComponentOpenBao, ComponentSearch:
			t.Errorf("%s is listed for a lore without it", c.ID)
		default:
		}
	}
}

func TestSyncStatusIsForAdmins(t *testing.T) {
	s := newTestStatus(newHealthyStore(), newHealthyTemporal(), &sealCheck{})
	if _, err := s.SyncStatus(t.Context(), searcher{repos: []int64{10}}); !errors.Is(err, ErrAdminOnly) {
		t.Errorf("SyncStatus() for a person = %v, want ErrAdminOnly", err)
	}
	ins, err := s.SyncStatus(t.Context(), admin{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) != 1 || len(ins[0].Repos) != 1 || ins[0].Budget == nil || ins[0].Budget.Resources[0].Remaining != 4000 {
		t.Errorf("SyncStatus() = %+v, want acme with its repository and budget", ins)
	}
}

type admin struct{ searcher }

func (admin) Admin() bool { return true }
