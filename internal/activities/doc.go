// Package activities holds the Temporal activities behind package
// workflows: everything the worker does that has a side effect. They
// read GitHub through read.Client, which cannot write (ADR-0005), and
// change the store only by appending events.
//
// An activity that spends an installation's rate limit runs under a
// lease its workflow took (see package workflows). It returns a
// workflows.Usage beside its own result: what GitHub's answers said was
// left, and, when GitHub asked the installation to slow down, until
// when. Being asked to slow down is a result and not an error, because
// the workflow has to give the lease back and wait, which a retry of the
// activity would not do.
//
// Errors map onto Temporal like this. A blip (a timeout, a 5xx, the
// store refusing a transaction) is returned as it is and retried by the
// activity's policy, then by the workflow. An error no retry can cure (a
// permission the App lacks, a payload the store rejects) is returned as
// a non-retryable application error, and the workflow fails where it
// will be seen. A thing that is gone (the thread, the repository, the
// installation) is a result too: there is nothing left to do.
//
// SyncThread reads a thread by its kind, an issue or a pull request, and
// a thread GitHub answers NOT_FOUND for in a repository it still has is
// gone. BackfillPage reads a repository's pull requests, then its issues,
// each pass with its own cursor. FindStaleThreads' search finds both
// kinds in one query.
//
// The index activities (index.go) write the search index and spend no
// rate limit. WriteIndexBatch claims index rows, reads their threads
// from one snapshot of the store, and writes the change to the live pair
// (planIndex, then write), completing the rows only once Meilisearch has
// finished: a failure leaves them to the next attempt. Its requests end
// before its timeout and its rows are held past it, so a retry never
// overlaps an attempt still writing. BeginReindex, ReindexPage and
// GoLiveIndex are ReindexAll's steps, and VerifyIndex the check. With no
// search block they refuse, as nothing should start them.
//
// The clients cache (github.go) follows boop's
// internal/activities/github.go.
package activities
