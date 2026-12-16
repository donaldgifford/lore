package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

// fakeOutbox offers its rows once to each drain and keeps the ones send
// refused.
type fakeOutbox struct {
	mu    sync.Mutex
	rows  []store.OutboxRow
	heads map[string][]int
	err   error
	// index is whether index rows wait.
	index bool
}

func (f *fakeOutbox) IndexWaiting(context.Context) (bool, error) { return f.index, nil }

func (f *fakeOutbox) add(t *testing.T, kind store.OutboxKind, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, store.OutboxRow{
		ID: int64(len(f.rows) + 1), Kind: kind, Payload: raw, CreatedAt: time.Unix(1700000000, 0),
	})
}

func (f *fakeOutbox) DrainOutbox(ctx context.Context, _ int, send func(context.Context, *store.OutboxRow) error) (int, error) {
	f.mu.Lock()
	if f.err != nil {
		f.mu.Unlock()
		return 0, f.err
	}
	rows := f.rows
	f.rows = nil
	f.mu.Unlock()
	sent := 0
	var kept []store.OutboxRow
	for i := range rows {
		if send(ctx, &rows[i]) != nil {
			kept = append(kept, rows[i])
			continue
		}
		sent++
	}
	f.mu.Lock()
	f.rows = append(kept, f.rows...)
	f.mu.Unlock()
	return sent, nil
}

func (f *fakeOutbox) OpenThreadsByHead(_ context.Context, _ int64, sha string) ([]int, error) {
	return f.heads[sha], nil
}

func (f *fakeOutbox) pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rows)
}

// fakeWork records what it was asked to start.
type fakeWork struct {
	mu         sync.Mutex
	threads    []store.ThreadRef
	hints      []workflows.Hint
	reconciled []int64
	err        error
	// batches is how many times IndexBatch was started.
	batches int
}

func (f *fakeWork) IndexBatch(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches++
	return nil
}

func (f *fakeWork) SyncThread(_ context.Context, ref store.ThreadRef, hint *workflows.Hint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.threads = append(f.threads, ref)
	f.hints = append(f.hints, *hint)
	return nil
}

func (f *fakeWork) Reconcile(_ context.Context, installationID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.reconciled = append(f.reconciled, installationID)
	return nil
}

func (f *fakeWork) synced() []store.ThreadRef {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.threads)
}

func TestDrain(t *testing.T) {
	outbox := &fakeOutbox{heads: map[string][]int{"abc": {4, 9}}}
	thread := store.ThreadRef{InstallationID: 7, RepoID: 1, Owner: "acme", Repo: "api", Number: 2}
	outbox.add(t, store.OutboxSyncThread, map[string]any{
		"installation_id": 7, "repo_id": 1, "owner": "acme", "repo": "api", "number": 2, "delivery_id": "d-1",
	})
	outbox.add(t, store.OutboxSyncHead, store.HeadRef{InstallationID: 7, RepoID: 1, Owner: "acme", Repo: "api", SHA: "abc"})
	outbox.add(t, store.OutboxSyncHead, store.HeadRef{InstallationID: 7, RepoID: 1, Owner: "acme", Repo: "api", SHA: "nobody's head"})
	outbox.add(t, store.OutboxReconcileInstallation, store.InstallationRef{InstallationID: 7})
	outbox.add(t, store.OutboxKind("from the future"), struct{}{})
	work := new(fakeWork)

	NewDispatcher(outbox, work, nil, 0).Drain(t.Context())

	want := []store.ThreadRef{thread, thread, thread}
	want[1].Number, want[2].Number = 4, 9
	if got := work.synced(); !slices.Equal(got, want) {
		t.Errorf("threads hinted = %+v, want %+v", got, want)
	}
	if h := work.hints[0]; h.DeliveryID != "d-1" || h.Deliveries != 1 {
		t.Errorf("first hint = %+v, want it to carry delivery d-1", h)
	}
	for _, h := range work.hints {
		if h.Class != workflows.ClassLive || h.Deep || !h.At.Equal(time.Unix(1700000000, 0)) {
			t.Errorf("hint = %+v, want a live one dated when the work was asked for", h)
		}
	}
	if !slices.Equal(work.reconciled, []int64{7}) {
		t.Errorf("installations reconciled = %v, want [7]", work.reconciled)
	}
	if got := outbox.pending(); got != 1 {
		t.Errorf("items left in the outbox = %d, want 1: the kind nobody knows", got)
	}
}

// TestDrainKeepsWhatTemporalRefuses: an item that could not be handed on
// stays in the outbox, and so does everything when the outbox itself
// cannot be read.
func TestDrainKeepsWhatTemporalRefuses(t *testing.T) {
	outbox := new(fakeOutbox)
	outbox.add(t, store.OutboxSyncThread, store.ThreadRef{RepoID: 1, Number: 2})
	work := &fakeWork{err: errors.New("temporal is down")}
	d := NewDispatcher(outbox, work, nil, 0)

	d.Drain(t.Context())
	if got := outbox.pending(); got != 1 {
		t.Fatalf("items left after a refused send = %d, want 1", got)
	}

	outbox.err = errors.New("postgres is down")
	d.Drain(t.Context())
	outbox.err, work.err = nil, nil
	d.Drain(t.Context())
	if got := outbox.pending(); got != 0 || len(work.synced()) != 1 {
		t.Errorf("after recovery: %d items left and %d threads hinted, want 0 and 1", got, len(work.synced()))
	}
}

// TestRun: a Wake drains at once, and Run ends with its context.
func TestRun(t *testing.T) {
	outbox := new(fakeOutbox)
	work := new(fakeWork)
	d := NewDispatcher(outbox, work, nil, time.Hour)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	outbox.add(t, store.OutboxSyncThread, store.ThreadRef{RepoID: 1, Number: 2})
	deadline := time.Now().Add(10 * time.Second)
	for len(work.synced()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Wake() did not cause a drain")
		}
		d.Wake()
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run() = %v, want nil when its context ends", err)
	}
}

func TestDrainStartsIndexBatchWhileRowsWait(t *testing.T) {
	outbox, work := new(fakeOutbox), new(fakeWork)
	d := NewDispatcher(outbox, work, nil, 0)
	d.Drain(t.Context())
	if work.batches != 0 {
		t.Errorf("IndexBatch started %d times with no index rows, want none", work.batches)
	}
	outbox.index = true
	d.Drain(t.Context())
	if work.batches != 1 {
		t.Errorf("IndexBatch started %d times with index rows waiting, want once", work.batches)
	}
}
