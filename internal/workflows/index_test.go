package workflows

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
)

func indexEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	return newEnv(t)
}

func TestIndexBatchEndsWhenNothingWaits(t *testing.T) {
	env := indexEnv(t)
	claims := []int{200, 50, 0}
	calls := 0
	env.OnActivity(WriteIndexBatchActivity, mock.Anything).
		Return(func(context.Context) (IndexBatchResult, error) {
			n := claims[calls]
			calls++
			return IndexBatchResult{Claimed: n}, nil
		})
	env.ExecuteWorkflow(IndexBatchName)
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("IndexBatch did not end cleanly: %v", env.GetWorkflowError())
	}
	if calls != 3 {
		t.Errorf("WriteIndexBatch ran %d times, want until a batch claimed nothing (3)", calls)
	}
}

func TestReindexAllBuildsThenGoesLive(t *testing.T) {
	env := indexEnv(t)
	var suffix string
	env.OnActivity(BeginReindexActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, s string) error { suffix = s; return nil })
	pages := []ReindexPageResult{
		{Next: IndexCursor{RepoID: 1, Number: 200}, Threads: 200},
		{Next: IndexCursor{RepoID: 2, Number: 7}, Threads: 30, Done: true},
	}
	var cursors []IndexCursor
	env.OnActivity(ReindexPageActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, in *ReindexInput) (ReindexPageResult, error) {
			cursors = append(cursors, in.After)
			p := pages[len(cursors)-1]
			return p, nil
		})
	var live string
	env.OnActivity(GoLiveActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, s string) (int64, error) { live = s; return 3, nil })

	env.ExecuteWorkflow(ReindexAllName, &ReindexInput{})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("ReindexAll did not end cleanly: %v", env.GetWorkflowError())
	}
	if suffix == "" || live != suffix {
		t.Errorf("began %q and made %q live, want one pair", suffix, live)
	}
	if len(cursors) != 2 || cursors[0] != (IndexCursor{}) || cursors[1] != (IndexCursor{RepoID: 1, Number: 200}) {
		t.Errorf("pages started at %v, want the start and then where the first ended", cursors)
	}
}

func TestReindexAllResumes(t *testing.T) {
	env := indexEnv(t)
	env.OnActivity(BeginReindexActivity, mock.Anything, mock.Anything).
		Return(func(context.Context, string) error { t.Error("a resumed rebuild began a new pair"); return nil })
	env.OnActivity(ReindexPageActivity, mock.Anything, mock.Anything).
		Return(func(_ context.Context, in *ReindexInput) (ReindexPageResult, error) {
			if in.Suffix != "b1" || in.After != (IndexCursor{RepoID: 9, Number: 1}) {
				t.Errorf("page of %+v, want b1 from 9/1", in)
			}
			return ReindexPageResult{Done: true, Next: in.After}, nil
		})
	env.OnActivity(GoLiveActivity, mock.Anything, mock.Anything).Return(int64(0), nil)
	env.ExecuteWorkflow(ReindexAllName, &ReindexInput{Suffix: "b1", After: IndexCursor{RepoID: 9, Number: 1}})
	if env.GetWorkflowError() != nil {
		t.Fatal(env.GetWorkflowError())
	}
}
