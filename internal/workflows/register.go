package workflows

import "go.temporal.io/sdk/workflow"

// Registry is the part of a Temporal worker Register needs.
type Registry interface {
	RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions)
}

// Register registers every workflow under its name.
func Register(r Registry) {
	r.RegisterWorkflowWithOptions(InstallationWorkflow, workflow.RegisterOptions{Name: InstallationWorkflowName})
	r.RegisterWorkflowWithOptions(SyncThread, workflow.RegisterOptions{Name: SyncThreadName})
	r.RegisterWorkflowWithOptions(ScopeWorkflow, workflow.RegisterOptions{Name: ScopeWorkflowName})
	r.RegisterWorkflowWithOptions(BackfillRepo, workflow.RegisterOptions{Name: BackfillRepoName})
	r.RegisterWorkflowWithOptions(RepairWorkflow, workflow.RegisterOptions{Name: RepairWorkflowName})
	r.RegisterWorkflowWithOptions(RepairInstallation, workflow.RegisterOptions{Name: RepairInstallationName})
	r.RegisterWorkflowWithOptions(MaintenanceWorkflow, workflow.RegisterOptions{Name: MaintenanceWorkflowName})
	r.RegisterWorkflowWithOptions(IndexBatch, workflow.RegisterOptions{Name: IndexBatchName})
	r.RegisterWorkflowWithOptions(ReindexAll, workflow.RegisterOptions{Name: ReindexAllName})
	r.RegisterWorkflowWithOptions(VerifyIndex, workflow.RegisterOptions{Name: VerifyIndexName})
}
