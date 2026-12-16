package main

import (
	"context"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/workflows"
)

// temporalStatus is what the status page asks of Temporal
// (service.TemporalStatus): whether it answers, whether a worker polls,
// an installation's budget, and the last nightly check of the index. It
// only reads. It lives here, not in dispatch, so that nothing the worker
// imports reaches package service, and through it act.
type temporalStatus struct {
	Client    client.Client
	TaskQueue string
}

// CheckHealth asks the frontend whether it is serving.
func (s *temporalStatus) CheckHealth(ctx context.Context) error {
	_, err := s.Client.CheckHealth(ctx, &client.CheckHealthRequest{})
	return err
}

// LastPoll is when a worker last polled the task queue for workflow
// tasks.
func (s *temporalStatus) LastPoll(ctx context.Context) (time.Time, bool, error) {
	res, err := s.Client.DescribeTaskQueue(ctx, s.TaskQueue, enumspb.TASK_QUEUE_TYPE_WORKFLOW)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("describe the task queue: %w", err)
	}
	var last time.Time
	for _, p := range res.GetPollers() {
		if at := p.GetLastAccessTime().AsTime(); at.After(last) {
			last = at
		}
	}
	return last, !last.IsZero(), nil
}

// Budget asks an installation's workflow for its budget, with the query
// it already answers.
func (s *temporalStatus) Budget(ctx context.Context, installationID int64) (service.Budget, error) {
	v, err := s.Client.QueryWorkflow(ctx, workflows.InstallationWorkflowID(installationID), "", workflows.StateQuery)
	if err != nil {
		return service.Budget{}, fmt.Errorf("query the installation's budget: %w", err)
	}
	var st workflows.BudgetState
	if err := v.Get(&st); err != nil {
		return service.Budget{}, fmt.Errorf("read the installation's budget: %w", err)
	}
	out := service.Budget{RetryAt: st.RetryAt}
	for _, name := range workflows.TrackedResources {
		if r := st.Resources[name]; r != nil {
			out.Resources = append(out.Resources, service.ResourceBudget{Name: name, Limit: r.Limit, Remaining: r.Remaining, Reset: r.Reset})
		}
	}
	return out, nil
}

// LastIndexCheck is the result of the newest nightly check of the
// search index that has finished.
func (s *temporalStatus) LastIndexCheck(ctx context.Context) (service.IndexCheck, bool, error) {
	desc, err := s.Client.ScheduleClient().GetHandle(ctx, workflows.VerifyIndexScheduleID).Describe(ctx)
	if err != nil {
		return service.IndexCheck{}, false, fmt.Errorf("describe the nightly check: %w", err)
	}
	recent := desc.Info.RecentActions
	for i := len(recent) - 1; i >= 0; i-- {
		started := recent[i].StartWorkflowResult
		if started == nil {
			continue
		}
		run := s.Client.GetWorkflow(ctx, started.WorkflowID, started.FirstExecutionRunID)
		info, err := s.Client.DescribeWorkflowExecution(ctx, started.WorkflowID, started.FirstExecutionRunID)
		if err != nil {
			return service.IndexCheck{}, false, fmt.Errorf("describe a nightly check: %w", err)
		}
		if info.GetWorkflowExecutionInfo().GetStatus() != enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED {
			continue
		}
		var res workflows.VerifyIndexResult
		if err := run.Get(ctx, &res); err != nil {
			return service.IndexCheck{}, false, fmt.Errorf("read a nightly check: %w", err)
		}
		at := info.GetWorkflowExecutionInfo().GetCloseTime().AsTime()
		return service.IndexCheck{At: at, Unexpected: res.Unexpected}, true, nil
	}
	return service.IndexCheck{}, false, nil
}

var _ service.TemporalStatus = (*temporalStatus)(nil)
