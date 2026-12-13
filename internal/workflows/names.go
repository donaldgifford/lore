package workflows

import (
	"fmt"
	"strconv"

	"go.temporal.io/sdk/temporal"
)

// Workflow type names.
const (
	InstallationWorkflowName = "InstallationWorkflow"
	SyncThreadName           = "SyncThread"
	ScopeWorkflowName        = "ScopeWorkflow"
	BackfillRepoName         = "BackfillRepo"
	RepairWorkflowName       = "RepairWorkflow"
	RepairInstallationName   = "RepairInstallation"
	MaintenanceWorkflowName  = "MaintenanceWorkflow"
)

// Activity names. Package activities registers its methods under them.
const (
	AcquireBudgetActivity         = "AcquireBudget"
	ReadRateLimitActivity         = "ReadRateLimit"
	SyncThreadOnceActivity        = "SyncThreadOnce"
	ReconcileScopeActivity        = "ReconcileScope"
	BackfillPageActivity          = "BackfillPage"
	DiscoverInstallationsActivity = "DiscoverInstallations"
	RedeliverFailedActivity       = "RedeliverFailed"
	FindStaleThreadsActivity      = "FindStaleThreads"
	RefreshTeamsActivity          = "RefreshTeams"
	MaintainActivity              = "Maintain"
)

// Messages.
const (
	// AcquireUpdate asks an InstallationWorkflow for a lease.
	AcquireUpdate = "acquire"
	// ReportSignal closes a lease and says what GitHub reported.
	ReportSignal = "report"
	// StateQuery returns an InstallationWorkflow's BudgetState.
	StateQuery = "state"
	// HintSignal tells a SyncThread its thread changed.
	HintSignal = "hint"
	// ReconcileSignal tells a ScopeWorkflow its installation changed.
	ReconcileSignal = "reconcile"
)

// Schedule ids.
const (
	// MaintenanceScheduleID is the one maintenance schedule.
	MaintenanceScheduleID = "maintenance"
)

// InstallationWorkflowID is the id of an installation's budget.
func InstallationWorkflowID(installationID int64) string {
	return "installation/" + strconv.FormatInt(installationID, 10)
}

// SyncThreadID is the id of a thread's SyncThread. One id per thread is
// what makes a burst of hints one sync.
func SyncThreadID(repoID int64, number int) string {
	return fmt.Sprintf("thread/%d/%d", repoID, number)
}

// ScopeWorkflowID is the id of an installation's ScopeWorkflow.
func ScopeWorkflowID(installationID int64) string {
	return "scope/" + strconv.FormatInt(installationID, 10)
}

// BackfillRepoID is the id of a repository's BackfillRepo.
func BackfillRepoID(repoID int64) string {
	return "backfill/" + strconv.FormatInt(repoID, 10)
}

// RepairScheduleID is the id of an app's repair schedule, and the prefix
// of the RepairWorkflow runs it starts.
func RepairScheduleID(app string) string { return "repair/" + app }

// RepairInstallationID is the id of an installation's RepairInstallation.
// One id per installation means a slow repair is never doubled.
func RepairInstallationID(installationID int64) string {
	return "repair-installation/" + strconv.FormatInt(installationID, 10)
}

// TaskPriority is the priority a workflow start or activity carries.
// The class is the priority key, so live work is dispatched first, and
// the installation is the fairness key, so a large installation cannot
// starve a small one on the shared task queue.
func TaskPriority(class Class, installationID int64) temporal.Priority {
	return temporal.Priority{PriorityKey: int(class), FairnessKey: strconv.FormatInt(installationID, 10)}
}
