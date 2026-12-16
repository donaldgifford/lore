package dispatch

import (
	"context"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

// Starter starts and signals lore's workflows. The outbox Dispatcher
// uses it, and so does the repair loop, which hints the threads it finds
// stale.
type Starter struct {
	// Client is the Temporal client.
	Client client.Client
	// TaskQueue is the queue the worker polls.
	TaskQueue string
	// Debounce is sync.debounce: how long a SyncThread waits for a burst
	// of hints to settle.
	Debounce time.Duration
}

// SyncThread hints a thread's SyncThread, starting it if it is not
// running. Any number of hints while it runs still make one workflow.
func (s *Starter) SyncThread(ctx context.Context, ref store.ThreadRef, hint *workflows.Hint) error {
	id := workflows.SyncThreadID(ref.RepoID, ref.Number)
	_, err := s.Client.SignalWithStartWorkflow(ctx, id, workflows.HintSignal, hint,
		client.StartWorkflowOptions{
			TaskQueue: s.TaskQueue,
			Priority:  workflows.TaskPriority(hint.Class, ref.InstallationID),
		},
		workflows.SyncThreadName, &workflows.SyncThreadInput{
			InstallationID: ref.InstallationID, RepoID: ref.RepoID, Number: ref.Number, Debounce: s.Debounce,
		})
	if err != nil {
		return fmt.Errorf("signal %s: %w", id, err)
	}
	return nil
}

// Acted hints a thread someone has just acted on through lore. The api
// role calls it: it cannot write the log, so it asks the worker to read
// the thread at once and record what it finds as the action's
// (ADR-0005).
func (s *Starter) Acted(ctx context.Context, ref store.ThreadRef) error {
	return s.SyncThread(ctx, ref, &workflows.Hint{Class: workflows.ClassLive, At: time.Now(), Acted: true})
}

// Reconcile nudges an installation's ScopeWorkflow, starting it if it is
// not running.
func (s *Starter) Reconcile(ctx context.Context, installationID int64) error {
	id := workflows.ScopeWorkflowID(installationID)
	_, err := s.Client.SignalWithStartWorkflow(ctx, id, workflows.ReconcileSignal, nil,
		client.StartWorkflowOptions{
			TaskQueue: s.TaskQueue,
			Priority:  workflows.TaskPriority(workflows.ClassRepair, installationID),
		},
		workflows.ScopeWorkflowName, &workflows.ScopeInput{InstallationID: installationID})
	if err != nil {
		return fmt.Errorf("signal %s: %w", id, err)
	}
	return nil
}

// IndexBatch starts the one IndexBatch. One already running is left to
// it: it takes every row waiting before it ends.
func (s *Starter) IndexBatch(ctx context.Context) error {
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflows.IndexBatchID,
		TaskQueue:                s.TaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, workflows.IndexBatchName)
	if err != nil {
		return fmt.Errorf("start %s: %w", workflows.IndexBatchID, err)
	}
	return nil
}

// Reindex starts the one ReindexAll. One already running is left to it.
func (s *Starter) Reindex(ctx context.Context) error {
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflows.ReindexAllID,
		TaskQueue:                s.TaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, workflows.ReindexAllName, &workflows.ReindexInput{})
	if err != nil {
		return fmt.Errorf("start %s: %w", workflows.ReindexAllID, err)
	}
	return nil
}

// VerifyIndex runs a check of the search index now and waits for what it
// found.
func (s *Starter) VerifyIndex(ctx context.Context) (workflows.VerifyIndexResult, error) {
	var res workflows.VerifyIndexResult
	run, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflows.VerifyIndexScheduleID + "/now",
		TaskQueue:                s.TaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, workflows.VerifyIndexName)
	if err != nil {
		return res, fmt.Errorf("start the check of the search index: %w", err)
	}
	if err := run.Get(ctx, &res); err != nil {
		return res, fmt.Errorf("check the search index: %w", err)
	}
	return res, nil
}

// Backfill starts a repository's BackfillRepo. One already running is
// left to it; one that finished starts again and, finding nothing to do,
// ends.
func (s *Starter) Backfill(ctx context.Context, installationID, repoID int64) error {
	id := workflows.BackfillRepoID(repoID)
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       id,
		TaskQueue:                s.TaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		Priority:                 workflows.TaskPriority(workflows.ClassBackfill, installationID),
	}, workflows.BackfillRepoName, &workflows.BackfillInput{InstallationID: installationID, RepoID: repoID})
	if err != nil {
		return fmt.Errorf("start %s: %w", id, err)
	}
	return nil
}
