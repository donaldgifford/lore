package workflows

import "go.temporal.io/sdk/workflow"

// costBackfillPage is what one page of a backfill may spend: the pull
// requests of the page in one GraphQL query, and the REST listings of
// what was written on each.
var costBackfillPage = Cost{Core: 100, GraphQL: 25}

// backfillPagesPerRun is how many pages one run of BackfillRepo applies
// before it continues as new.
const backfillPagesPerRun = 50

// BackfillRepo reads a repository's history into the store, a page at a
// time, each page under a backfill lease. The cursor is in the store and
// not in the workflow, so a restart, a new run or a second start all
// carry on from the last page applied, and a backfill that has finished
// ends at once.
func BackfillRepo(ctx workflow.Context, in *BackfillInput) error {
	lease := leaser{installationID: in.InstallationID}
	failures := 0
	for page := 1; ; page++ {
		if page > backfillPagesPerRun || workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			return workflow.NewContinueAsNewError(ctx, BackfillRepoName, in)
		}
		if err := workflow.Sleep(ctx, backoff(failures)); err != nil {
			return err
		}
		var res BackfillResult
		err := lease.do(ctx, ClassBackfill, costBackfillPage, BackfillPageActivity, in, &res)
		switch {
		case permanent(err):
			return err
		case err != nil:
			failures++
		case res.Done:
			return nil
		default:
			failures = 0
		}
	}
}
