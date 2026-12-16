// Package workflows holds lore's Temporal workflows (ADR-0007): the
// debounced sync of one thread, scope reconciliation, backfill, repair,
// and the rate budget they all draw on.
//
// # The workflows
//
//   - SyncThread, one per thread with something to sync, keyed
//     thread/<repo id>/<number>. Hints arrive as signals; it waits for a
//     burst to settle, reads the thread once, and ends when no hint is
//     left (ADR-0006).
//   - ScopeWorkflow, one per installation with a change to its
//     repositories, keyed scope/<installation id>.
//   - BackfillRepo, one per repository entering scope, keyed
//     backfill/<repo id>. Where it has got to is in the store, so it
//     resumes after any restart.
//   - RepairWorkflow, on a schedule per app. It finds the app's
//     installations, asks GitHub to send failed deliveries again, and
//     starts a RepairInstallation for each installation.
//   - MaintenanceWorkflow, on a schedule: retention, and the removal of
//     repositories that have been out of scope for the grace period.
//   - InstallationWorkflow, one per installation in use: the rate
//     budget.
//   - IndexBatch, the one writer of the search index (IMPL-0002 question
//     5), keyed index-batch. The dispatcher starts it while index rows
//     wait; it writes them a batch at a time and ends when none is left.
//   - ReindexAll, keyed reindex: builds a new pair of indexes from the
//     store a page at a time and makes it live, queueing what changed
//     meanwhile. The worker starts it when there is no live pair, or an
//     old or a missing one; lore admin reindex and rebuild start it too.
//   - VerifyIndex, nightly with a search block and from lore admin
//     verify-index: compares the index with the store and queues what
//     differs.
//
// # The budget
//
// Every activity that spends an installation's rate limit holds a lease
// from its InstallationWorkflow while it runs. A lease names a class and
// the most the activity may spend. The budget grants a lease only while
// what GitHub says is left, less what open leases may still spend, stays
// above the class's floor: a live sync may take the budget down to 2% of
// the limit, repair to 25%, backfill to 50%. So backfill stops first and
// a live sync last, and a busy backfill cannot starve the inbox. The
// activity reports what GitHub's own answers said was left when it
// ends; that, not arithmetic, is what the budget believes.
//
// The protocol is boop's (internal/workflows/installation.go): acquire
// is an Update, started together with the workflow if need be, and
// report is a Signal. lore's admission differs: boop has one kind of
// work and estimates its cost; lore has three classes with declared
// costs.
//
// # Determinism
//
// This package is workflow code. It imports neither the store nor a
// GitHub client nor the Temporal client: everything with a side effect
// is an activity in package activities, named here by a constant and
// described by the input and result types here.
package workflows
