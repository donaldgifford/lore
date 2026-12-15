package workflows

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Search index workflows and their activities (IMPL-0002 Phase 8).
const (
	IndexBatchName = "IndexBatch"
	ReindexAllName = "ReindexAll"

	WriteIndexBatchActivity = "WriteIndexBatch"
	BeginReindexActivity    = "BeginReindex"
	ReindexPageActivity     = "ReindexPage"
	GoLiveActivity          = "GoLiveIndex"
	VerifyIndexActivity     = "VerifyIndex"

	// IndexBatchID is the one IndexBatch's id. One id is one writer, so
	// an older document never overwrites a newer one.
	IndexBatchID = "index-batch"
	// ReindexAllID is the one rebuild's id: a second start while one
	// runs is that one.
	ReindexAllID = "reindex"
	// VerifyIndexScheduleID is the nightly check of the index.
	VerifyIndexScheduleID = "verify-index"
	VerifyIndexName       = "VerifyIndex"
)

// IndexWriteTimeout is how long one IndexBatch or ReindexPage attempt
// may take. The activity stops its own requests IndexWriteMargin before
// it, so that a retry never overlaps an attempt still writing.
const (
	IndexWriteTimeout = 2 * time.Minute
	IndexWriteMargin  = 15 * time.Second
)

// indexBatchRuns is how many batches one IndexBatch run writes before it
// continues as new, to keep its history short.
const indexBatchRuns = 500

// IndexBatchResult is what one WriteIndexBatch did.
type IndexBatchResult struct {
	// Claimed is how many index rows it took; none ends the workflow.
	Claimed   int
	Documents int
}

// indexOptions run the index writes. Meilisearch being down is waited
// out: the rows stay claimed and are taken again, so nothing is lost.
func indexOptions(ctx workflow.Context) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: IndexWriteTimeout,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 2,
			MaximumInterval:    time.Minute,
		},
	})
}

// IndexBatch writes the waiting index rows to the live pair, a batch at
// a time, until none are waiting, and then ends (IMPL-0002 question 5).
// The dispatcher starts it while any wait, under IndexBatchID.
func IndexBatch(ctx workflow.Context) error {
	actx := indexOptions(ctx)
	for range indexBatchRuns {
		var res IndexBatchResult
		if err := workflow.ExecuteActivity(actx, WriteIndexBatchActivity).Get(ctx, &res); err != nil {
			return err
		}
		if res.Claimed == 0 {
			return nil
		}
	}
	return workflow.NewContinueAsNewError(ctx, IndexBatchName)
}

// IndexCursor is where a rebuild has got to: the last thread written,
// in (repository, number) order.
type IndexCursor struct {
	RepoID int64
	Number int
}

// ReindexInput is a rebuild's state, carried across continue-as-new.
type ReindexInput struct {
	// Suffix names the pair being built; empty before it is begun.
	Suffix string
	After  IndexCursor
	// Threads is how many have been written so far.
	Threads int
}

// ReindexPageResult is one page of a rebuild.
type ReindexPageResult struct {
	Next    IndexCursor
	Threads int
	Done    bool
}

// reindexPagesPerRun is how many pages one ReindexAll run writes before
// it continues as new.
const reindexPagesPerRun = 200

// ReindexAll builds a new pair of indexes from the store in pages and
// makes it live, without stopping search: the live pair answers until
// the new one replaces it. It resumes where it was after a restart.
// Going live queues every thread changed since the build began, so what
// was written meanwhile reaches the new pair (IMPL-0002 question 6).
func ReindexAll(ctx workflow.Context, in *ReindexInput) error {
	state := *in
	actx := indexOptions(ctx)
	if state.Suffix == "" {
		// The suffix is the build's start; the version it was built at is
		// in search_index, which BeginReindex records.
		state.Suffix = workflow.Now(ctx).UTC().Format("b20060102t150405")
		if err := workflow.ExecuteActivity(actx, BeginReindexActivity, state.Suffix).Get(ctx, nil); err != nil {
			return err
		}
	}
	for range reindexPagesPerRun {
		var page ReindexPageResult
		if err := workflow.ExecuteActivity(actx, ReindexPageActivity, &state).Get(ctx, &page); err != nil {
			return err
		}
		state.After, state.Threads = page.Next, state.Threads+page.Threads
		if page.Done {
			var queued int64
			return workflow.ExecuteActivity(actx, GoLiveActivity, state.Suffix).Get(ctx, &queued)
		}
	}
	return workflow.NewContinueAsNewError(ctx, ReindexAllName, &state)
}

// VerifyIndexResult is what a check of the index found.
type VerifyIndexResult struct {
	Missing   int
	Extra     int
	Different int
	// Unexpected is how many of those were not already waiting to be
	// written: each is a bug.
	Unexpected int
}

// VerifyIndex compares the live pair with the store, and queues what
// differs.
func VerifyIndex(ctx workflow.Context) (VerifyIndexResult, error) {
	var res VerifyIndexResult
	err := workflow.ExecuteActivity(appOptions(ctx), VerifyIndexActivity).Get(ctx, &res)
	return res, err
}
