package workflows

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// errStub is what a stub activity returns when a test forgot to mock it.
var errStub = errors.New("activity not mocked")

// newEnv is a test environment with every workflow registered, and a
// stub for each activity the tests mock: the environment only mocks an
// activity it knows by name.
func newEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	suite.SetLogger(log.NewStructuredLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	env := suite.NewTestWorkflowEnvironment()
	Register(env)
	for name, fn := range map[string]any{
		AcquireBudgetActivity:   func(context.Context, *AcquireInput) (*AcquireResult, error) { return nil, errStub },
		ReadRateLimitActivity:   func(context.Context, *ReadRateLimitInput) (*Readings, error) { return nil, errStub },
		SyncThreadOnceActivity:  func(context.Context, *SyncThreadRequest) (*SyncThreadResult, error) { return nil, errStub },
		BackfillPageActivity:    func(context.Context, *BackfillInput) (*BackfillResult, error) { return nil, errStub },
		WriteIndexBatchActivity: func(context.Context) (IndexBatchResult, error) { return IndexBatchResult{}, errStub },
		BeginReindexActivity:    func(context.Context, string) error { return errStub },
		ReindexPageActivity:     func(context.Context, *ReindexInput) (ReindexPageResult, error) { return ReindexPageResult{}, errStub },
		GoLiveActivity:          func(context.Context, string) (int64, error) { return 0, errStub },
	} {
		env.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: name})
	}
	return env
}

type registry map[string]bool

func (r registry) RegisterWorkflowWithOptions(_ any, o workflow.RegisterOptions) { r[o.Name] = true }

func TestRegister(t *testing.T) {
	got := make(registry)
	Register(got)
	for _, name := range []string{
		InstallationWorkflowName, SyncThreadName, ScopeWorkflowName, BackfillRepoName,
		RepairWorkflowName, RepairInstallationName, MaintenanceWorkflowName,
		IndexBatchName, ReindexAllName, VerifyIndexName,
	} {
		if !got[name] {
			t.Errorf("Register() did not register %s", name)
		}
	}
}
