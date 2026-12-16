package workflows

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
)

// syncEnv is a test environment with SyncThread registered and a budget
// that always grants.
func syncEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	env := newEnv(t)
	env.OnActivity(AcquireBudgetActivity, mock.Anything, mock.Anything).
		Return(&AcquireResult{Granted: true, LeaseID: "lease"}, nil)
	env.OnSignalExternalWorkflow(mock.Anything, InstallationWorkflowID(7), "", ReportSignal, mock.Anything).Return(nil)
	return env
}

var threadInput = SyncThreadInput{InstallationID: 7, RepoID: 1, Number: 2, Debounce: 5 * time.Second}

func hintAfter(env *testsuite.TestWorkflowEnvironment, d time.Duration, h *Hint) {
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(HintSignal, h) }, d)
}

// TestSyncThreadCollapsesABurst: hints that arrive within the debounce
// are answered by one read, at the most urgent class among them.
func TestSyncThreadCollapsesABurst(t *testing.T) {
	env := syncEnv(t)
	var reqs []SyncThreadRequest
	env.OnActivity(SyncThreadOnceActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, req *SyncThreadRequest) (*SyncThreadResult, error) {
			reqs = append(reqs, *req)
			return &SyncThreadResult{Outcome: "applied"}, nil
		})

	hintAfter(env, 0, &Hint{Class: ClassRepair, Deep: true, At: t0.Add(time.Second)})
	for i := 1; i <= 4; i++ {
		hintAfter(env, time.Duration(i)*time.Second, &Hint{
			Class: ClassLive, At: t0.Add(time.Duration(i) * time.Minute),
			DeliveryID: fmt.Sprintf("d%d", i), Deliveries: 1,
		})
	}
	env.ExecuteWorkflow(SyncThreadName, &threadInput)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("SyncThread() = %v", err)
	}
	if len(reqs) != 1 {
		t.Fatalf("SyncThreadOnce ran %d times for five hints, want 1", len(reqs))
	}
	want := SyncThreadRequest{
		InstallationID: 7, RepoID: 1, Number: 2, Class: ClassLive, Deep: true, HintedAt: t0.Add(time.Second),
		DeliveryID: "d1", Deliveries: 4,
	}
	if !reflect.DeepEqual(reqs[0], want) {
		t.Errorf("SyncThreadOnce request = %+v, want %+v", reqs[0], want)
	}
}

// TestSyncThreadReadsAgainAfterALateHint: a hint that arrives while the
// read is running is not answered by it.
func TestSyncThreadReadsAgainAfterALateHint(t *testing.T) {
	env := syncEnv(t)
	calls := 0
	env.OnActivity(SyncThreadOnceActivity, mock.Anything, mock.Anything).
		Return(func(context.Context, *SyncThreadRequest) (*SyncThreadResult, error) {
			calls++
			return &SyncThreadResult{Outcome: "applied"}, nil
		}).After(2 * time.Second)

	hintAfter(env, 0, &Hint{Class: ClassLive})
	// The debounce ends at 5s and the read takes until 7s.
	hintAfter(env, 6*time.Second, &Hint{Class: ClassLive})
	env.ExecuteWorkflow(SyncThreadName, &threadInput)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("SyncThread() = %v", err)
	}
	if calls != 2 {
		t.Errorf("SyncThreadOnce ran %d times, want 2: the late hint needs its own read", calls)
	}
}

// TestSyncThreadKeepsTrying: being asked to slow down, an activity that
// fails, and mergeability GitHub has not computed yet all leave the hint
// pending, and it is answered in the end.
func TestSyncThreadKeepsTrying(t *testing.T) {
	env := syncEnv(t)
	results := []struct {
		res *SyncThreadResult
		err error
	}{
		{res: &SyncThreadResult{Usage: Usage{RetryAt: t0.Add(time.Minute)}}},
		{err: errors.New("github: transient error")},
		{res: &SyncThreadResult{Outcome: "applied", Recheck: true}},
		{res: &SyncThreadResult{Outcome: "unchanged"}},
	}
	calls := 0
	env.OnActivity(SyncThreadOnceActivity, mock.Anything, mock.Anything).
		Return(func(context.Context, *SyncThreadRequest) (*SyncThreadResult, error) {
			r := results[min(calls, len(results)-1)]
			calls++
			if r.err != nil {
				// One attempt is enough here: the workflow's own retry
				// is what is under test.
				return nil, temporal.NewApplicationErrorWithOptions(r.err.Error(), "Transient",
					temporal.ApplicationErrorOptions{NextRetryDelay: time.Hour})
			}
			return r.res, nil
		})

	in := threadInput
	in.Pending = &Hint{Class: ClassLive, At: t0}
	env.ExecuteWorkflow(SyncThreadName, &in)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("SyncThread() = %v", err)
	}
	if calls < len(results) {
		t.Errorf("SyncThreadOnce ran %d times, want at least %d", calls, len(results))
	}
}

func TestSyncThreadEnds(t *testing.T) {
	permanent := temporal.NewNonRetryableApplicationError("github: token permissions refused", "Permanent", nil)
	tests := []struct {
		name    string
		res     *SyncThreadResult
		err     error
		wantErr bool
	}{
		{name: "gone", res: &SyncThreadResult{Gone: true}},
		{name: "permanent error", err: permanent, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := syncEnv(t)
			calls := 0
			env.OnActivity(SyncThreadOnceActivity, mock.Anything, mock.Anything).
				Return(func(context.Context, *SyncThreadRequest) (*SyncThreadResult, error) {
					calls++
					return tt.res, tt.err
				})
			in := threadInput
			in.Pending = &Hint{Class: ClassLive}
			env.ExecuteWorkflow(SyncThreadName, &in)

			if err := env.GetWorkflowError(); (err != nil) != tt.wantErr {
				t.Errorf("SyncThread() = %v, wantErr %v", err, tt.wantErr)
			}
			if calls != 1 {
				t.Errorf("SyncThreadOnce ran %d times, want 1", calls)
			}
		})
	}
}

// TestSyncThreadWithNoHintEnds: started with nothing to do, it ends
// without asking for a lease.
func TestSyncThreadWithNoHintEnds(t *testing.T) {
	env := newEnv(t)
	env.ExecuteWorkflow(SyncThreadName, &threadInput)
	if err := env.GetWorkflowError(); err != nil {
		t.Errorf("SyncThread() = %v", err)
	}
}

// TestBackfillRepoPagesUntilDone: a page at a time, each under a
// backfill lease, until the activity says the backfill is finished.
func TestBackfillRepoPagesUntilDone(t *testing.T) {
	env := newEnv(t)
	var classes []Class
	env.OnActivity(AcquireBudgetActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, in *AcquireInput) (*AcquireResult, error) {
			classes = append(classes, in.Request.Class)
			return &AcquireResult{Granted: true, LeaseID: "lease"}, nil
		})
	env.OnSignalExternalWorkflow(mock.Anything, InstallationWorkflowID(7), "", ReportSignal, mock.Anything).Return(nil)
	pages := 0
	env.OnActivity(BackfillPageActivity, mock.Anything, mock.Anything).
		Return(func(context.Context, *BackfillInput) (*BackfillResult, error) {
			pages++
			return &BackfillResult{Threads: 20, Done: pages == 3}, nil
		})

	env.ExecuteWorkflow(BackfillRepoName, &BackfillInput{InstallationID: 7, RepoID: 1})

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("BackfillRepo() = %v", err)
	}
	if pages != 3 {
		t.Errorf("BackfillPage ran %d times, want 3", pages)
	}
	for _, c := range classes {
		if c != ClassBackfill {
			t.Errorf("lease class = %s, want backfill", c)
		}
	}
}

// TestInstallationWorkflow: the budget reads the rate limit when first
// asked, grants against it, and ends once it has been idle.
func TestInstallationWorkflow(t *testing.T) {
	env := newEnv(t)
	reads := 0
	env.OnActivity(ReadRateLimitActivity, mock.Anything, mock.Anything).
		Return(func(context.Context, *ReadRateLimitInput) (*Readings, error) {
			reads++
			reset := env.Now().Add(time.Hour)
			return &Readings{ObservedAt: env.Now(), Resources: map[string]Reading{
				ResourceCore:    {Limit: 5000, Remaining: 5000, Reset: reset},
				ResourceGraphQL: {Limit: 5000, Remaining: 2000, Reset: reset},
			}}, nil
		})

	answers := make(map[string]*AcquireResult)
	acquire := func(id string, class Class) {
		env.UpdateWorkflow(AcquireUpdate, id, &testsuite.TestUpdateCallback{
			OnAccept: func() {},
			OnReject: func(err error) { t.Errorf("acquire %s rejected: %v", id, err) },
			OnComplete: func(res any, err error) {
				if err != nil {
					t.Errorf("acquire %s: %v", id, err)
					return
				}
				got, ok := res.(*AcquireResult)
				if !ok {
					t.Errorf("acquire %s answered %T, want *AcquireResult", id, res)
					return
				}
				answers[id] = got
			},
		}, &AcquireRequest{Holder: id, Class: class, Cost: costSync})
	}
	env.RegisterDelayedCallback(func() { acquire("first", ClassLive) }, 0)
	env.RegisterDelayedCallback(func() {
		acquire("urgent", ClassLive)
		acquire("backfill", ClassBackfill)
	}, time.Minute)
	env.RegisterDelayedCallback(func() {
		for _, a := range answers {
			if a.Granted {
				env.SignalWorkflow(ReportSignal, &Report{LeaseID: a.LeaseID})
			}
		}
	}, 90*time.Second)

	env.ExecuteWorkflow(InstallationWorkflowName, &InstallationWorkflowInput{InstallationID: 7})

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("InstallationWorkflow() = %v, want it to end idle", err)
	}
	// Once when first asked, and once more ten minutes on because it was
	// asked again in between. After that nobody asks, and it stops.
	if reads != 2 {
		t.Errorf("ReadRateLimit ran %d times, want 2", reads)
	}
	for id, want := range map[string]bool{"first": true, "urgent": true, "backfill": false} {
		got, ok := answers[id]
		if !ok || got.Granted != want {
			t.Errorf("acquire %s = %+v, want granted %v with 40%% of the GraphQL budget left", id, got, want)
		}
	}
}
