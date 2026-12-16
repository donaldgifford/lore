// Package ingest is lore's webhook receiver (ADR-0006): it verifies a
// delivery, translates it into the store's events, and records both in
// one transaction.
//
// A webhook is a hint. Where a payload is complete (a comment, a review,
// a label) its events are the whole story. Where it is not (anything
// GitHub computes: mergeability, the review decision, the checks) the
// events carry what the payload had and an outbox row asks for the
// thread to be synced. The Dispatcher hands those rows to Temporal after
// the transaction commits, so a delivery is never applied without its
// sync being asked for, and never the other way round.
//
// Issues are threads too. An issues payload carries all the store keeps
// of one, so it is applied with no sync. A deleted issue is removed, and
// a transferred one is removed from the repository it left and recorded
// in the one it moved to when that is in scope.
//
// ingest talks to the store and to Temporal. It never calls GitHub and
// holds no App key: only the webhook secrets.
//
// The verification and the handler's shape are copied from boop's
// internal/ingest.
package ingest
