// Package store is lore's record in Postgres (ADR-0002): an append-only
// event log, and projections of it that the API reads.
//
// # Events and mutations
//
// Everything lore learns arrives as an Event carrying one Mutation: a
// pull request or an issue as a sync read it, an entry someone wrote, a repository
// entering scope. Mutations are lore's own shapes, not GitHub's payloads,
// so the ingest and sync code translate once and a replay does not depend
// on GitHub's schema. Writer.AppendAndApply inserts the event, applies its
// mutation to the projection tables and writes any outbox rows in one
// transaction. Writer.AppendDelivery does the same for the events of one
// webhook delivery, with the delivery itself.
//
// # Idempotency and ordering
//
// An event's Key makes the append idempotent: an observation that was
// already recorded is skipped. A complete snapshot of a pull request
// (ThreadSynced) is also recognised by a digest of its content, so a sync
// that reads what the last one read appends nothing.
//
// GitHub does not order deliveries. A thread's row is replaced only by an
// observation that is not older than the one it holds: a later updated_at,
// or the same one observed later. An entry follows the same rule, a
// deleted entry stays deleted, and a dismissed review stays dismissed. An
// event that loses is still recorded, marked stale, so the log says what
// was learned and when. Applying events in any order, any number of
// times, leaves the rows that applying each once in order does.
//
// A webhook knows less than a sync. ThreadHinted carries what a payload
// had and leaves the rest alone, except that a hint which moves the head
// clears what GitHub computed for the old one (mergeability, the review
// decision, the checks, the changed files) until the next sync.
//
// # Issues
//
// A thread is a pull request or an issue (ThreadKind); an event recorded
// before threads had a kind is a pull request. An issue has a threads row,
// its labels, assignees, entries and timeline, and no pulls row, so every
// query that serves pull requests, which joins pulls, never sees one.
// ThreadRemoved deletes a thread that left its repository and leaves a
// tombstone in removed_threads, so a late hint or sync cannot bring it
// back.
//
// # The outbox
//
// Work an event asks for (a thread to sync, an installation's repository
// list to reconcile) is an outbox row written in the event's transaction,
// so it exists exactly when the event does. Pending rows of one kind with
// one key collapse into one. Writer.DrainOutbox claims a batch, which
// hides it from other drains for a minute, and then hands each row to a
// sender: a row whose send fails is offered again after a growing delay,
// and work asked for while a row is being sent becomes a new row.
// Delivery is at least once and in no particular order.
//
// # Sync state
//
// What the worker has to remember between runs is kept beside the
// projections and is not derived from the log: where a repository's
// backfill of pull requests has got to (RepoSync) and, apart from it,
// its backfill of issues (IssueSync), and how far an installation's repair
// has read (InstallationSync). A repository that comes back into scope
// starts its backfill again.
//
// # Rebuild and retention
//
// Writer.Rebuild empties the projections and replays the log into them.
// An apply reads only the event and the projections, never the clock, and
// events about one repository are serialized by an advisory lock, so
// their ids are in the order they were applied. Replaying by id therefore
// reproduces the projections.
//
// Writer.TrimEvents removes the payloads of events that a later one
// replaced, and Writer.DeleteDeliveries removes old deliveries. Both are
// off unless lore.hcl has a retention block. A rebuild skips a trimmed
// event, and trimming never touches the newest state of anything or an
// event that records a change rather than a state, so the rebuild is the
// same with or without it. RepoPurged removes a repository's threads and
// the payloads that built them.
//
// # Visibility
//
// Every function that returns thread data takes a RepoSet, the
// repositories the caller may see (ADR-0004), as a required argument and
// filters by it in SQL. There is no variant without it. Only
// Reader.RepoSet makes a set that sees anything, and the zero value sees
// nothing.
//
// # The inbox
//
// Reader.InboxView reads one view of a person's inbox and
// Reader.InboxCounts the size of every view (queries/inbox.sql). A view
// is one query; it answers with the threads in it and the facts the
// reason for each is made from, and the words are internal/service's.
// The counts repeat the views' predicates, and a test holds each count
// to the rows its view pages through.
//
// # Review
//
// Reader.PullByName and Reader.ReviewComments read what the review
// screen shows of a pull request (queries/review.sql), filtered like
// every other read. Reviews keeps what a person leaves while reviewing:
// a draft review and the files they marked viewed, per head commit
// (queries/drafts.sql). It checks nothing itself: its key comes from a
// pull request a Reader found for that person. A diff is never stored;
// the review comments' diff hunks are, with the comments.
//
// # Audit
//
// Audit records every action a person attempts through lore
// (queries/audit.sql, ADR-0005): Begin writes the intent before GitHub
// is called and Complete writes how it ended. The api role can add a row
// and complete it once, and can neither change one otherwise nor remove
// one. A row left as an intent is an action whose end lore did not see.
//
// # Roles
//
// Migrations run as lore_owner (Migrate, `lore migrate`). A Writer's pool
// logs in as lore_writer, the role of ingest and the worker. A Reader's
// pool logs in as lore_api, which reads projections and writes only what
// belongs to a person: tokens, sessions, cached visibility, drafts,
// viewed files and the audit log. It cannot write the log, the outbox or
// a projection.
//
// Queries live in queries/ and are generated into the db package by sqlc
// (`just generate-sql`). Migrations are goose files in migrations/. The
// storetest package starts Postgres for the integration tests.
package store
