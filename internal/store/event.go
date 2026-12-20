package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Source says where an event came from.
type Source string

// Event sources.
const (
	SourceWebhook  Source = "webhook"
	SourceSync     Source = "sync"
	SourceBackfill Source = "backfill"
	SourceAction   Source = "action"
)

// Outcome is what AppendAndApply did with one event.
type Outcome string

// Outcomes.
const (
	// OutcomeApplied: the event was recorded and the projections changed.
	OutcomeApplied Outcome = "applied"
	// OutcomeDuplicate: an event with the same key was already recorded.
	// Nothing was written.
	OutcomeDuplicate Outcome = "duplicate"
	// OutcomeStale: the event was recorded, but the projections already
	// held something newer and were left alone.
	OutcomeStale Outcome = "stale"
	// OutcomeUnchanged: a complete snapshot matched the one already
	// applied. Nothing was written.
	OutcomeUnchanged Outcome = "unchanged"
)

// Errors Append reports for an event it cannot record.
var (
	// ErrUnknownKind is returned when an event's kind names no mutation
	// this build knows.
	ErrUnknownKind = errors.New("unknown mutation kind")
	// ErrInvalidEvent is returned for an event with no key, no
	// observation time or no mutation.
	ErrInvalidEvent = errors.New("invalid event")
)

// Event is one thing lore learned.
type Event struct {
	// Key makes the append idempotent. An event whose key is already in
	// the log is skipped. DeliveryKey builds a webhook's; a sync keys by
	// the observation (its workflow run and a sequence), never by
	// content, because the same content can be observed twice with a
	// different state in between.
	Key    string
	Source Source
	// InstallationID is the installation the event belongs to, or zero.
	InstallationID int64
	// ActorLogin is who caused it, when known.
	ActorLogin string
	// ObservedAt is when lore observed it: the delivery's arrival, or
	// the time GitHub answered a sync. The store never substitutes its
	// own clock, so a replay orders observations the way the first
	// apply did.
	ObservedAt time.Time
	Mutation   Mutation
	// Outbox is work to hand off once the event has committed.
	Outbox []OutboxItem
}

// DeliveryKey is the key of an event that came from a webhook delivery.
// One delivery can produce several events, so the key also names the
// mutation and what it is about.
func DeliveryKey(guid string, m Mutation) string {
	repoID, number := m.thread()
	return fmt.Sprintf("delivery:%s:%s:%d/%d:%s", guid, m.Kind(), repoID, number, m.subject())
}

func (e *Event) validate() error {
	switch {
	case e.Key == "":
		return fmt.Errorf("%w: no key", ErrInvalidEvent)
	case e.Mutation == nil:
		return fmt.Errorf("%w: %s has no mutation", ErrInvalidEvent, e.Key)
	case e.ObservedAt.IsZero():
		return fmt.Errorf("%w: %s has no observation time", ErrInvalidEvent, e.Key)
	case e.Source == "":
		return fmt.Errorf("%w: %s has no source", ErrInvalidEvent, e.Key)
	}
	return nil
}

// OutboxKind names a kind of work in the outbox.
type OutboxKind string

// Outbox kinds.
const (
	// OutboxSyncThread asks for a thread's SyncThread workflow to be
	// signalled.
	OutboxSyncThread OutboxKind = "sync_thread"
	// OutboxSyncHead asks for the threads whose head is a commit to be
	// synced.
	OutboxSyncHead OutboxKind = "sync_head"
	// OutboxReconcileInstallation asks for an installation's repository
	// list to be reconciled with GitHub.
	OutboxReconcileInstallation OutboxKind = "reconcile_installation"
	// OutboxIndex asks for a thread's search documents to be written
	// again from the store, or a purged repository's to be deleted. The
	// dispatcher does not hand these on one by one: IndexBatch claims
	// them (IMPL-0002 question 5).
	OutboxIndex OutboxKind = "index"
)

// OutboxKinds is every kind of outbox work.
var OutboxKinds = []OutboxKind{OutboxSyncThread, OutboxSyncHead, OutboxReconcileInstallation, OutboxIndex}

// IndexRef is the payload of an OutboxIndex item: a thread, or with no
// Number a whole repository, whose documents are to match the store.
type IndexRef struct {
	RepoID int64 `json:"repo_id"`
	Number int   `json:"number,omitempty"`
}

// IndexItem returns the outbox item that asks for ref's documents to be
// written again.
func IndexItem(ref IndexRef) OutboxItem {
	key := fmt.Sprintf("%d/%d", ref.RepoID, ref.Number)
	if ref.Number == 0 {
		key = fmt.Sprintf("%d", ref.RepoID)
	}
	return OutboxItem{Kind: OutboxIndex, DedupeKey: key, Payload: ref}
}

// OutboxItem is one row for the outbox. Pending items with the same Kind
// and DedupeKey collapse into one.
type OutboxItem struct {
	Kind      OutboxKind
	DedupeKey string
	Payload   any
}

// ThreadRef names a thread to whoever has to go to GitHub for it. It is
// the payload of an OutboxSyncThread item.
type ThreadRef struct {
	InstallationID int64  `json:"installation_id"`
	RepoID         int64  `json:"repo_id"`
	Owner          string `json:"owner"`
	Repo           string `json:"repo"`
	Number         int    `json:"number"`
	// Kind is set for an issue; a ref without one is a pull request, or
	// a thread whose kind the store already knows.
	Kind ThreadKind `json:"kind,omitempty"`
}

// SyncThreadItem returns the outbox item that asks for ref to be synced.
func SyncThreadItem(ref ThreadRef) OutboxItem {
	return OutboxItem{
		Kind:      OutboxSyncThread,
		DedupeKey: fmt.Sprintf("%d/%d", ref.RepoID, ref.Number),
		Payload:   ref,
	}
}

// HeadRef names a commit whose threads need syncing: a commit status
// says which commit it is for and not which pull requests. It is the
// payload of an OutboxSyncHead item.
type HeadRef struct {
	InstallationID int64  `json:"installation_id"`
	RepoID         int64  `json:"repo_id"`
	Owner          string `json:"owner"`
	Repo           string `json:"repo"`
	SHA            string `json:"sha"`
}

// SyncHeadItem returns the outbox item that asks for every open thread
// whose head is ref's commit to be synced.
func SyncHeadItem(ref HeadRef) OutboxItem {
	return OutboxItem{
		Kind:      OutboxSyncHead,
		DedupeKey: fmt.Sprintf("%d/%s", ref.RepoID, ref.SHA),
		Payload:   ref,
	}
}

// InstallationRef is the payload of an OutboxReconcileInstallation item.
type InstallationRef struct {
	InstallationID int64 `json:"installation_id"`
}

// ReconcileItem returns the outbox item that asks for an installation's
// repository list to be reconciled with GitHub.
func ReconcileItem(installationID int64) OutboxItem {
	return OutboxItem{
		Kind:      OutboxReconcileInstallation,
		DedupeKey: fmt.Sprintf("%d", installationID),
		Payload:   InstallationRef{InstallationID: installationID},
	}
}

// Delivery is one webhook delivery as GitHub sent it.
type Delivery struct {
	// GUID is the X-GitHub-Delivery header.
	GUID string
	// Event and Action are the X-GitHub-Event header and the payload's
	// action.
	Event  string
	Action string
	// App is the name of the app block the delivery was verified for.
	App            string
	InstallationID int64
	RepoID         int64
	ReceivedAt     time.Time
	// Payload is the request body. It is kept until retention removes
	// the delivery.
	Payload json.RawMessage
	// Error, when set, records a delivery that could not be translated.
	Error string
	// Outbox is work the delivery asks for that belongs to none of its
	// events, such as syncing the threads a check run was for.
	Outbox []OutboxItem
	// Access is what the delivery does to what people may see.
	Access AccessEffect
}

// Delivery statuses.
const (
	deliveryApplied = "applied"
	deliveryIgnored = "ignored"
	deliveryFailed  = "failed"
)

func (d *Delivery) validate() error {
	switch {
	case d.GUID == "":
		return fmt.Errorf("%w: delivery has no GUID", ErrInvalidEvent)
	case d.Event == "":
		return fmt.Errorf("%w: delivery %s has no event name", ErrInvalidEvent, d.GUID)
	case d.ReceivedAt.IsZero():
		return fmt.Errorf("%w: delivery %s has no arrival time", ErrInvalidEvent, d.GUID)
	}
	return nil
}
