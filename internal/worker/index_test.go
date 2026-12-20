package worker

import (
	"context"
	"errors"
	"testing"
	"time"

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

type rebuilt []time.Time

func (r *rebuilt) IndexRebuilt(at time.Time) { *r = append(*r, at) }

func TestReadingTheLivePairRecordsItsBuildTime(t *testing.T) {
	built := time.Date(2026, 12, 17, 15, 39, 18, 0, time.UTC)
	tests := []struct {
		name  string
		state fakeState
		want  []time.Time
	}{
		{"a built live pair", fakeState{store.SearchIndex{Suffix: "a", BuiltAt: &built}, true}, []time.Time{built}},
		{"no live pair", fakeState{}, nil},
		{"a live pair with no build time", fakeState{store.SearchIndex{Suffix: "a"}, true}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got rebuilt
			st := recordingState{IndexState: &tt.state, rec: &got}
			if _, _, err := st.LiveSearchIndex(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) || (len(got) == 1 && !got[0].Equal(tt.want[0])) {
				t.Errorf("recorded %v, want %v", got, tt.want)
			}
		})
	}
	// With no recorder, reading still works.
	if _, ok, err := (recordingState{IndexState: &fakeState{store.SearchIndex{BuiltAt: &built}, true}}).LiveSearchIndex(
		t.Context(),
	); !ok ||
		err != nil {
		t.Errorf("LiveSearchIndex() with no recorder = %v, %v", ok, err)
	}
}
