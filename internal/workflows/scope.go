package workflows

import (
	"time"

	"go.temporal.io/sdk/workflow"
)

// scopeDebounce is how long ScopeWorkflow waits for a burst to settle:
// installing the App on an organisation sends an event per batch of
// repositories.
const scopeDebounce = 2 * time.Second

// costReconcile is what listing an installation's repositories may
// spend: a REST request per hundred.
var costReconcile = Cost{Core: 50}

// ScopeWorkflow reconciles one installation's repositories with GitHub
// and with lore.hcl's scope blocks. Like SyncThread it is started by a
// signal, runs once for a burst of them, runs again if one arrives while
// it is working, and ends when none is left.
func ScopeWorkflow(ctx workflow.Context, in *ScopeInput) error {
	nudges := workflow.GetSignalChannel(ctx, ReconcileSignal)
	lease := leaser{installationID: in.InstallationID}
	pending := in.Pending
	failures := 0

	for round := 1; ; round++ {
		pending = drainNudges(nudges) || pending
		if !pending {
			return nil
		}
		if round > maxRounds || workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			return workflow.NewContinueAsNewError(ctx, ScopeWorkflowName,
				&ScopeInput{InstallationID: in.InstallationID, Pending: true})
		}
		if err := workflow.Sleep(ctx, scopeDebounce+backoff(failures)); err != nil {
			return err
		}
		drainNudges(nudges)
		pending = false

		var res ReconcileResult
		err := lease.do(ctx, ClassRepair, costReconcile, ReconcileScopeActivity,
			&ReconcileInput{InstallationID: in.InstallationID}, &res)
		switch {
		case permanent(err):
			return err
		case err != nil:
			pending = true
			failures++
		case res.Gone:
			return nil
		default:
			failures = 0
		}
	}
}

// drainNudges empties the channel and reports whether it held anything.
func drainNudges(nudges workflow.ReceiveChannel) bool {
	got := false
	for nudges.ReceiveAsync(nil) {
		got = true
	}
	return got
}
