package activities

import (
	"context"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/workflows"
)

// AcquireBudget sends acquire to an installation's InstallationWorkflow,
// starting the workflow if it is not running. Workflow code cannot send
// an Update that starts its target, so workflows reach the budget
// through this activity. The same UpdateID returns the first attempt's
// answer, so a retried activity never takes a second lease.
func (a *Activities) AcquireBudget(ctx context.Context, in *workflows.AcquireInput) (*workflows.AcquireResult, error) {
	id := workflows.InstallationWorkflowID(in.InstallationID)
	c := a.start.Client

	start := c.NewWithStartWorkflowOperation(client.StartWorkflowOptions{
		ID:                       id,
		TaskQueue:                a.start.TaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		Priority:                 workflows.TaskPriority(workflows.ClassLive, in.InstallationID),
	}, workflows.InstallationWorkflowName, &workflows.InstallationWorkflowInput{InstallationID: in.InstallationID})

	handle, err := c.UpdateWithStartWorkflow(ctx, client.UpdateWithStartWorkflowOptions{
		StartWorkflowOperation: start,
		UpdateOptions: client.UpdateWorkflowOptions{
			UpdateID:     in.UpdateID,
			UpdateName:   workflows.AcquireUpdate,
			Args:         []any{&in.Request},
			WaitForStage: client.WorkflowUpdateStageCompleted,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("acquire on %s: %w", id, err)
	}
	var res workflows.AcquireResult
	if err := handle.Get(ctx, &res); err != nil {
		return nil, fmt.Errorf("acquire on %s: %w", id, err)
	}
	return &res, nil
}

// ReadRateLimit reads GET /rate_limit with the installation's token. The
// call costs nothing.
func (a *Activities) ReadRateLimit(ctx context.Context, in *workflows.ReadRateLimitInput) (*workflows.Readings, error) {
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil {
		return nil, err
	}
	if gone {
		return nil, fmt.Errorf("installation %d is gone or suspended", in.InstallationID)
	}
	r, err := inst.client.RateLimit(ctx)
	if err != nil {
		var u workflows.Usage
		if _, err := a.settle(in.InstallationID, nil, &u, err); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("read rate limit of installation %d: %w", in.InstallationID, err)
	}
	return readings(*r), nil
}
