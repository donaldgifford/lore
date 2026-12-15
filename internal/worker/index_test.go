package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
)

type fakeState struct {
	live store.SearchIndex
	ok   bool
}

func (f *fakeState) LiveSearchIndex(context.Context) (store.SearchIndex, bool, error) {
	return f.live, f.ok, nil
}

type fakeHolder struct {
	have map[string]bool
	err  error
}

func (f fakeHolder) Exists(_ context.Context, uid string) (bool, error) { return f.have[uid], f.err }

func TestRebuildReason(t *testing.T) {
	current := store.SearchIndex{Suffix: "a", Version: search.Version}
	older := store.SearchIndex{Suffix: "a", Version: search.Version - 1}
	newer := store.SearchIndex{Suffix: "a", Version: search.Version + 1}
	both := map[string]bool{"threads_a": true, "entries_a": true}
	tests := []struct {
		name   string
		state  fakeState
		holder fakeHolder
		want   string
		err    bool
	}{
		{"none live", fakeState{}, fakeHolder{}, "no live index", false},
		{"older", fakeState{older, true}, fakeHolder{have: both}, "built by an older version", false},
		{"newer is left alone", fakeState{newer, true}, fakeHolder{have: both}, "", false},
		{"emptied volume", fakeState{current, true}, fakeHolder{have: map[string]bool{"threads_a": true}}, "missing from Meilisearch", false},
		{"current and there", fakeState{current, true}, fakeHolder{have: both}, "", false},
		{"unreachable starts nothing", fakeState{current, true}, fakeHolder{err: errors.New("down")}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := rebuildReason(t.Context(), &tt.state, tt.holder)
			if got != tt.want || (err != nil) != tt.err {
				t.Errorf("rebuildReason() = %q, %v; want %q, error %v", got, err, tt.want, tt.err)
			}
		})
	}
}
