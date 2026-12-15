package workflows

import (
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/donaldgifford/lore/internal/observability"
)

// What the steps of a repair may spend. The search is a GraphQL point a
// window; teams are a REST listing per team.
var (
	costFindStale    = Cost{GraphQL: 60}
	costRefreshTeams = Cost{Core: 100}
)

// RepairWorkflow is the scheduled repair of one app (ADR-0006): what
// makes a missed webhook, or an outage, heal without anyone doing
// anything. It lists the app's installations, which finds one whose
// installation event never arrived, asks GitHub to send again the
// deliveries that failed, and starts a RepairInstallation for each
// installation. Those run on after this workflow ends; one still running
// from the last tick is left alone.
func RepairWorkflow(ctx workflow.Context, in *RepairInput) error {
	actx := appOptions(ctx)
	log := workflow.GetLogger(ctx)

	var found Discovered
	if err := workflow.ExecuteActivity(actx, DiscoverInstallationsActivity, in).Get(ctx, &found); err != nil {
		return fmt.Errorf("discover installations of %s: %w", in.App, err)
	}

	var errs []error
	var red Redelivered
	if err := workflow.ExecuteActivity(actx, RedeliverFailedActivity, in).Get(ctx, &red); err != nil {
		log.Warn("repair: redelivery failed", observability.FieldApp, in.App, observability.FieldError, err)
		errs = append(errs, fmt.Errorf("redeliver failed deliveries of %s: %w", in.App, err))
	}

	for i := range found.Installations {
		inst := &found.Installations[i]
		if inst.Suspended {
			continue
		}
		cctx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
			WorkflowID:        RepairInstallationID(inst.ID),
			ParentClosePolicy: enumspb.PARENT_CLOSE_POLICY_ABANDON,
			Priority:          TaskPriority(ClassRepair, inst.ID),
		})
		child := workflow.ExecuteChildWorkflow(cctx, RepairInstallationName, &RepairInstallationInput{
			App: in.App, InstallationID: inst.ID, Account: inst.Account, Organization: inst.Organization,
		})
		err := child.GetChildWorkflowExecution().Get(ctx, nil)
		var running *temporal.ChildWorkflowExecutionAlreadyStartedError
		switch {
		case errors.As(err, &running):
			log.Info("repair: the last repair is still running", observability.FieldInstallationID, inst.ID)
		case err != nil:
			errs = append(errs, fmt.Errorf("start repair of installation %d: %w", inst.ID, err))
		}
	}
	return errors.Join(errs...)
}

// RepairInstallation repairs one installation: it reconciles the
// repository list, finds the threads GitHub changed since the last
// repair that the store is behind on and hints their SyncThread, and
// refreshes the teams. Each step runs under a repair lease, and each
// fails by itself: a failed step is reported, and the rest still run.
func RepairInstallation(ctx workflow.Context, in *RepairInstallationInput) error {
	lease := leaser{installationID: in.InstallationID}
	var errs []error
	step := func(name string, err error) {
		if err != nil {
			workflow.GetLogger(ctx).Warn("repair: step failed",
				observability.FieldInstallationID, in.InstallationID, "step", name, observability.FieldError, err)
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}

	var scope ReconcileResult
	err := lease.do(ctx, ClassRepair, costReconcile, ReconcileScopeActivity,
		&ReconcileInput{InstallationID: in.InstallationID}, &scope)
	step("reconcile scope", err)
	if err == nil && scope.Gone {
		return nil
	}

	var stale StaleResult
	step("find stale threads", lease.do(ctx, ClassRepair, costFindStale, FindStaleThreadsActivity, in, &stale))

	if in.Organization {
		var teams TeamsResult
		step("refresh teams", lease.do(ctx, ClassRepair, costRefreshTeams, RefreshTeamsActivity, in, &teams))
	}
	return errors.Join(errs...)
}

// MaintenanceWorkflow is the scheduled housekeeping: retention of event
// payloads and deliveries, and the removal of repositories that have
// been out of scope for the grace period.
func MaintenanceWorkflow(ctx workflow.Context) error {
	var res Maintained
	return workflow.ExecuteActivity(appOptions(ctx), MaintainActivity).Get(ctx, &res)
}
