package workflows

import "time"

// Class says what kind of work is spending an installation's budget. A
// lower class is more urgent: it is admitted with less budget left, and
// its tasks are dispatched first.
type Class int

// Classes. The values are Temporal priority keys, which run from 1
// (first) to 5.
const (
	// ClassLive is a sync a webhook asked for: someone is waiting to see
	// it.
	ClassLive Class = 1
	// ClassRepair is the repair loop catching up on what was missed.
	ClassRepair Class = 3
	// ClassBackfill is history, which can wait.
	ClassBackfill Class = 5
)

// String implements fmt.Stringer; it is the class label of metrics.
func (c Class) String() string {
	switch c {
	case ClassLive:
		return "live"
	case ClassRepair:
		return "repair"
	case ClassBackfill:
		return "backfill"
	default:
		return "unknown"
	}
}

// Rate limit resources the budget tracks.
const (
	ResourceCore    = "core"
	ResourceGraphQL = "graphql"
)

// TrackedResources lists the tracked resources in a fixed order.
var TrackedResources = []string{ResourceCore, ResourceGraphQL}

// Cost is the most a leased activity may spend: REST requests and
// GraphQL points.
type Cost struct {
	Core    int
	GraphQL int
}

func (c Cost) of(resource string) int {
	if resource == ResourceGraphQL {
		return c.GraphQL
	}
	return c.Core
}

// Reading is one resource's rate limit as GitHub reported it.
type Reading struct {
	// Limit is zero when the answer did not say.
	Limit     int
	Remaining int
	Reset     time.Time
}

// Readings is what GitHub said about an installation's rate limits at
// one moment. It may cover only some resources.
type Readings struct {
	Resources  map[string]Reading
	ObservedAt time.Time
}

// Usage is what a leased activity reports beside its own result.
type Usage struct {
	// Rate is what GitHub's answers said was left, nil if the activity
	// made no call.
	Rate *Readings
	// RetryAt is set when GitHub asked the installation to slow down:
	// nothing should call it again before then. The activity stopped
	// short, and what it was asked for is still to do.
	RetryAt time.Time
	// GraphQLCost is the GraphQL points the activity spent.
	GraphQLCost int
}

// usage lets a result that embeds Usage hand it to the lease helper.
func (u *Usage) usage() *Usage { return u }

// Hint is the HintSignal payload: the thread changed, go and read it.
type Hint struct {
	// Class is ClassLive for a webhook, ClassRepair from the repair loop.
	Class Class
	// Deep asks for everything people wrote on the thread to be listed
	// too. A webhook carries its own comment; repair has nothing.
	Deep bool
	// At is when lore learned of the change, for the lag metric.
	At time.Time
	// DeliveryID is the webhook delivery that caused the hint, if one
	// did. Of merged hints, the first one's is kept.
	DeliveryID string
	// Deliveries is how many hints from deliveries this one stands for.
	Deliveries int
	// Traceparent is the trace the hint was given in. Of merged hints,
	// the first one's is kept and the others' are in Links: the
	// workflow runs in one trace, and links to the rest.
	Traceparent string
	Links       []string
	// Acted is set when the change is one a person made through lore.
	// The thread is read without waiting for a burst to settle, and what
	// is read is recorded as the action's (ADR-0005): the api role cannot
	// write the log itself.
	Acted bool
	// Issue is set when the thread is known to be an issue. An issue and
	// a pull request share a repository's numbering, so the workflow is
	// the same; only what is read differs.
	Issue bool
}

// SyncThreadInput starts a SyncThread.
type SyncThreadInput struct {
	InstallationID int64
	RepoID         int64
	Number         int
	// Debounce is how long to wait for a burst of hints to settle.
	Debounce time.Duration
	// Pending is a hint carried over a continue-as-new.
	Pending *Hint
}

// SyncThreadRequest is SyncThreadOnce's input.
type SyncThreadRequest struct {
	InstallationID int64
	RepoID         int64
	Number         int
	Class          Class
	Deep           bool
	// HintedAt is when the oldest hint this sync answers arrived.
	HintedAt time.Time
	// Acted records the snapshot as following an action made through
	// lore.
	Acted bool
	// DeliveryID is the first delivery the sync answers, and Deliveries
	// how many it answers, for the log line.
	DeliveryID string
	Deliveries int
	// Links are the traces of the hints the sync answers, for the
	// sync's span to link to.
	Links []string
	// Issue reads the thread as an issue. Unset, the store's kind for
	// the thread decides, and a pull request is the default.
	Issue bool
}

// SyncThreadResult is SyncThreadOnce's result.
type SyncThreadResult struct {
	Usage
	// Outcome is what the store did with the snapshot.
	Outcome string
	// Gone is true when there is nothing to sync any more: the thread,
	// its repository or its installation is gone or out of scope.
	Gone bool
	// Recheck is true when GitHub had not finished computing something
	// (mergeability) and the thread should be read again shortly.
	Recheck bool
}

// ScopeInput starts a ScopeWorkflow.
type ScopeInput struct {
	InstallationID int64
	// Pending is a reconcile carried over a continue-as-new.
	Pending bool
}

// ReconcileInput is ReconcileScope's input.
type ReconcileInput struct {
	InstallationID int64
}

// ReconcileResult is ReconcileScope's result.
type ReconcileResult struct {
	Usage
	// Changed is how many repositories were added, changed or removed.
	Changed int
	// Backfills is how many backfills were asked for.
	Backfills int
	// Gone is true when the installation is removed or suspended.
	Gone bool
}

// BackfillInput starts a BackfillRepo, and is BackfillPage's input.
type BackfillInput struct {
	InstallationID int64
	RepoID         int64
}

// BackfillResult is BackfillPage's result.
type BackfillResult struct {
	Usage
	// Threads is how many pull requests the page applied.
	Threads int
	// Done is true when the backfill has nothing left to do.
	Done bool
}

// RepairInput starts a RepairWorkflow.
type RepairInput struct {
	// App names the app block whose installations to repair.
	App string
}

// FoundInstallation is one installation DiscoverInstallations found.
type FoundInstallation struct {
	ID           int64
	Account      string
	Organization bool
	Suspended    bool
}

// Discovered is DiscoverInstallations' result.
type Discovered struct {
	Installations []FoundInstallation
}

// Redelivered is RedeliverFailed's result.
type Redelivered struct {
	// Read is how many delivery attempts were examined, and Redelivered
	// how many deliveries GitHub was asked to send again.
	Read        int
	Redelivered int
}

// RepairInstallationInput starts a RepairInstallation, and is the input
// of FindStaleThreads and RefreshTeams.
type RepairInstallationInput struct {
	App            string
	InstallationID int64
	Account        string
	Organization   bool
}

// StaleResult is FindStaleThreads' result.
type StaleResult struct {
	Usage
	// Searched is how many threads GitHub said had changed, and Stale
	// how many of them the store was behind on.
	Searched int
	Stale    int
}

// TeamsResult is RefreshTeams' result.
type TeamsResult struct {
	Usage
	Changed int
}

// Maintained is Maintain's result.
type Maintained struct {
	TrimmedEvents     int64
	DeletedDeliveries int64
	DeletedOutbox     int64
	DeletedSessions   int64
	PurgedRepos       int
	// DeletedIndexes is how many replaced pairs of search indexes went.
	DeletedIndexes int
}

// AcquireInput is AcquireBudget's input.
type AcquireInput struct {
	InstallationID int64
	// UpdateID makes the acquire idempotent: a retried activity gets the
	// first attempt's answer and never a second lease.
	UpdateID string
	Request  AcquireRequest
}

// ReadRateLimitInput is ReadRateLimit's input.
type ReadRateLimitInput struct {
	InstallationID int64
}
