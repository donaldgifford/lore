package visibility

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/store"
)

type fakeAccess struct{ state store.AccessState }

func (f *fakeAccess) Access(context.Context, int64) (store.AccessState, error) { return f.state, nil }
func (*fakeAccess) BeginAccessRefresh(context.Context, int64) error            { return nil }
func (*fakeAccess) ReplaceAccess(context.Context, int64, time.Time, []store.RepoAccess) error {
	return nil
}

// downTokens fails every call, as GitHub being unreachable would.
type downTokens struct{}

func (downTokens) Do(context.Context, int64, func(context.Context, *user.Client) error) error {
	return errors.New("connection refused")
}
func (downTokens) Revoke(context.Context, int64) error { return nil }

type recorded struct {
	mu        sync.Mutex
	lookups   []string
	refreshes []string
}

func (r *recorded) VisibilityLookup(result string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups = append(r.lookups, result)
}

func (r *recorded) VisibilityRefresh(mode, outcome string, _ time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refreshes = append(r.refreshes, mode+"/"+outcome)
}

func TestCacheRecordsLookupsAndRefreshes(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const maxAge = time.Hour
	tests := []struct {
		name          string
		state         store.AccessState
		wantLookup    string
		wantRefreshes []string
	}{
		{name: "young", state: store.AccessState{Known: true, RefreshedAt: now.Add(-time.Minute)}, wantLookup: LookupFresh},
		{
			name: "past half its age", state: store.AccessState{Known: true, RefreshedAt: now.Add(-40 * time.Minute)},
			wantLookup: LookupBackground, wantRefreshes: []string{"background/failed"},
		},
		{
			name: "never listed", state: store.AccessState{},
			wantLookup: LookupBlocking, wantRefreshes: []string{"blocking/failed"},
		},
		{
			name: "marked stale", state: store.AccessState{Known: true, RefreshedAt: now, Stale: true},
			wantLookup: LookupBlocking, wantRefreshes: []string{"blocking/failed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := new(recorded)
			c := New(&Options{
				Store: &fakeAccess{state: tt.state}, Tokens: downTokens{}, MaxAge: maxAge,
				Metrics: m, Now: func() time.Time { return now },
			})
			_ = c.Ensure(t.Context(), 7)
			c.Close()
			if !slices.Equal(m.lookups, []string{tt.wantLookup}) {
				t.Errorf("lookups = %v, want [%s]", m.lookups, tt.wantLookup)
			}
			if !slices.Equal(m.refreshes, tt.wantRefreshes) {
				t.Errorf("refreshes = %v, want %v", m.refreshes, tt.wantRefreshes)
			}
		})
	}
}
