package workflows

import (
	"errors"
	"math"
	"strconv"
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/donaldgifford/lore/internal/observability"
)

// policy is how the budget treats one class of work.
type policy struct {
	// floor is the share of each resource's limit the class must leave
	// untouched. It is what orders the classes: with the budget between
	// two floors, the class with the lower one is still admitted.
	floor float64
	// maxOpen caps the class's open leases, so it cannot take every
	// worker slot or trip GitHub's secondary limits, which the rate
	// limit numbers do not show.
	maxOpen int
	// ttl releases a lease that was never reported. It is longer than
	// the schedule-to-close of the class's activities (see options.go).
	ttl time.Duration
	// wait is how long a caller turned away by the cap is told to wait,
	// and spread is the number of seconds callers told to wait for the
	// same instant are spread over.
	wait   time.Duration
	spread int64
}

var policies = map[Class]policy{
	ClassLive:     {floor: 0.02, maxOpen: 8, ttl: 2 * time.Minute, wait: time.Second, spread: 3},
	ClassRepair:   {floor: 0.25, maxOpen: 4, ttl: 15 * time.Minute, wait: 5 * time.Second, spread: 10},
	ClassBackfill: {floor: 0.50, maxOpen: 2, ttl: 15 * time.Minute, wait: 15 * time.Second, spread: 30},
}

const (
	// DefaultMaxHandled is the continue-as-new bound: the SDK's
	// suggestion or this many handled messages, whichever comes first.
	DefaultMaxHandled = 2000

	// refreshAfter is how long the budget trusts GET /rate_limit before
	// it reads it again; refreshRetry is the wait after a failed read.
	// Between reads it hears what is left from every report.
	refreshAfter = 10 * time.Minute
	refreshRetry = time.Minute

	// idleAfter is how long the budget stays with no lease open and
	// nobody asking before it ends. The next acquire starts it again.
	idleAfter = time.Hour

	// unknownWait is how long repair and backfill are told to wait
	// while the budget has not yet heard a resource's limit.
	unknownWait = 2 * time.Second

	// exhaustedSpread spreads the callers told to wait for a reset.
	exhaustedSpread = 60
)

// Lease is budget reserved for one activity.
type Lease struct {
	Holder  string
	Class   Class
	Cost    Cost
	Expires time.Time
}

// ResourceBudget is one rate limit resource as the budget last heard of
// it.
type ResourceBudget struct {
	// Limit is zero until GitHub has said what it is.
	Limit     int
	Remaining int
	Reset     time.Time
	// Observed is when the numbers were read. Reports arrive out of
	// order, and only the newest counts.
	Observed time.Time
}

// BudgetState is an installation's rate budget. It is the
// InstallationWorkflow's continue-as-new state, so it carries the open
// leases.
type BudgetState struct {
	// Resources is keyed by ResourceCore and ResourceGraphQL.
	Resources map[string]*ResourceBudget
	Leases    map[string]Lease
	NextLease int64
	// RetryAt is a pause GitHub asked for (a secondary limit): no class
	// is admitted before it.
	RetryAt time.Time
}

// InstallationWorkflowInput is InstallationWorkflow's input and its
// continue-as-new state.
type InstallationWorkflowInput struct {
	InstallationID int64
	// MaxHandled overrides DefaultMaxHandled when positive.
	MaxHandled int
	State      BudgetState
}

// AcquireRequest is the acquire Update's argument.
type AcquireRequest struct {
	// Holder names the caller, for the lease id: its workflow id.
	Holder string
	Class  Class
	// Cost is the most the leased activity may spend.
	Cost Cost
}

// AcquireResult is the acquire Update's result: a lease, or a time to
// ask again.
type AcquireResult struct {
	Granted bool
	LeaseID string
	RetryAt time.Time
}

// Report is the report Signal's payload: a leased activity ended.
type Report struct {
	LeaseID string
	// After is what GitHub's answers said was left, nil if no call was
	// made.
	After *Readings
	// RetryAt, when set, pauses the whole installation.
	RetryAt time.Time
}

// budget is InstallationWorkflow's state within one run.
type budget struct {
	in      InstallationWorkflowInput
	handled int
	// lastHandled is when the last message was handled, for the idle
	// exit.
	lastHandled time.Time

	// asked is set by an acquire and cleared when a refresh starts: the
	// budget reads /rate_limit only while someone is using it.
	asked bool
	// refresh is the in-flight ReadRateLimit, nil between reads;
	// nextRefresh is when the next one is due.
	refresh       workflow.Future
	cancelRefresh workflow.CancelFunc
	nextRefresh   time.Time
}

// InstallationWorkflow holds one installation's rate budget and serves
// acquire and report. It starts with the first acquire, reads
// GET /rate_limit while it is in use, continues as new to bound its
// history, and ends after an hour with no lease open and nobody asking.
func InstallationWorkflow(ctx workflow.Context, in *InstallationWorkflowInput) error {
	b := &budget{in: *in, lastHandled: workflow.Now(ctx)}
	b.init()

	if err := workflow.SetQueryHandler(ctx, StateQuery, func() (BudgetState, error) { return b.in.State, nil }); err != nil {
		return err
	}
	if err := workflow.SetUpdateHandlerWithOptions(ctx, AcquireUpdate,
		func(ctx workflow.Context, req *AcquireRequest) (*AcquireResult, error) {
			now := workflow.Now(ctx)
			b.touch(now)
			b.asked = true
			res := b.acquire(now, req)
			b.gauges(ctx)
			return res, nil
		},
		workflow.UpdateHandlerOptions{Validator: validateAcquire},
	); err != nil {
		return err
	}

	reports := workflow.GetSignalChannel(ctx, ReportSignal)
	workflow.Go(ctx, func(ctx workflow.Context) {
		for {
			var r Report
			if !reports.Receive(ctx, &r) {
				return
			}
			b.touch(workflow.Now(ctx))
			b.report(&r)
			b.gauges(ctx)
		}
	})

	maxHandled := b.in.MaxHandled
	if maxHandled <= 0 {
		maxHandled = DefaultMaxHandled
	}
	full := func() bool {
		return b.handled >= maxHandled || workflow.GetInfo(ctx).GetContinueAsNewSuggested()
	}

	for {
		now := workflow.Now(ctx)
		b.startRefresh(ctx, now)

		if _, err := workflow.AwaitWithTimeout(ctx, b.untilWake(now), func() bool {
			return full() || (b.refresh != nil && b.refresh.IsReady()) || b.refreshDue(workflow.Now(ctx))
		}); err != nil {
			return err
		}

		now = workflow.Now(ctx)
		b.finishRefresh(ctx, now)
		b.sweep(now)
		b.gauges(ctx)

		switch {
		case full():
			return b.continueAsNew(ctx, reports)
		case b.idle(now) && b.settled(ctx, reports):
			return nil
		}
	}
}

// init fills what a fresh or carried-over state needs.
func (b *budget) init() {
	s := &b.in.State
	if s.Resources == nil {
		s.Resources = make(map[string]*ResourceBudget, len(TrackedResources))
	}
	for _, name := range TrackedResources {
		if s.Resources[name] == nil {
			s.Resources[name] = &ResourceBudget{}
		}
	}
	if s.Leases == nil {
		s.Leases = make(map[string]Lease)
	}
}

func (b *budget) touch(now time.Time) {
	b.handled++
	b.lastHandled = now
}

// idle reports whether the budget has had nothing to do for idleAfter.
func (b *budget) idle(now time.Time) bool {
	return len(b.in.State.Leases) == 0 && b.refresh == nil && now.Sub(b.lastHandled) >= idleAfter
}

// settled reports whether the workflow can end without dropping a
// message: no Update is running and no report is waiting. A report that
// was waiting is applied, and the budget is no longer idle.
func (b *budget) settled(ctx workflow.Context, reports workflow.ReceiveChannel) bool {
	if !workflow.AllHandlersFinished(ctx) {
		return false
	}
	var r Report
	if reports.ReceiveAsync(&r) {
		b.touch(workflow.Now(ctx))
		b.report(&r)
		return false
	}
	return true
}

// refreshDue reports whether it is time to read /rate_limit: someone has
// asked for budget since the last read, and that read is old.
func (b *budget) refreshDue(now time.Time) bool {
	return b.refresh == nil && b.asked && !now.Before(b.nextRefresh)
}

func (b *budget) startRefresh(ctx workflow.Context, now time.Time) {
	if !b.refreshDue(now) {
		return
	}
	b.asked = false
	rctx, cancel := workflow.WithCancel(rateLimitOptions(ctx, b.in.InstallationID))
	b.refresh = workflow.ExecuteActivity(rctx, ReadRateLimitActivity, &ReadRateLimitInput{InstallationID: b.in.InstallationID})
	b.cancelRefresh = cancel
}

// finishRefresh applies a completed ReadRateLimit. A failed read keeps
// the last readings and tries again after refreshRetry.
func (b *budget) finishRefresh(ctx workflow.Context, now time.Time) {
	if b.refresh == nil || !b.refresh.IsReady() {
		return
	}
	var r Readings
	err := b.refresh.Get(ctx, &r)
	b.refresh, b.cancelRefresh = nil, nil
	if err != nil {
		workflow.GetLogger(ctx).Warn("budget: reading the rate limit failed; keeping the last readings",
			observability.FieldInstallationID, b.in.InstallationID, observability.FieldError, err)
		b.nextRefresh = now.Add(refreshRetry)
		b.asked = true
		return
	}
	b.observe(&r)
	b.nextRefresh = now.Add(refreshAfter)
}

// continueAsNew drains pending reports and in-flight Updates first, so
// no grant or report is lost across runs. An in-flight ReadRateLimit is
// cancelled; the next run reads again.
//
// Under load the server still rejects some continue-as-new completions,
// because a Signal or Update landed while the task was running. That is
// Temporal's normal handoff: the task runs again with the new events,
// and an Update caught in the failed task errors back to its caller,
// which is the AcquireBudget activity and retries.
func (b *budget) continueAsNew(ctx workflow.Context, reports workflow.ReceiveChannel) error {
	if b.cancelRefresh != nil {
		b.cancelRefresh()
	}
	if err := workflow.Await(ctx, func() bool { return workflow.AllHandlersFinished(ctx) }); err != nil {
		return err
	}
	for {
		var r Report
		if !reports.ReceiveAsync(&r) {
			break
		}
		b.report(&r)
	}
	return workflow.NewContinueAsNewError(ctx, InstallationWorkflowName, &b.in)
}

func validateAcquire(_ workflow.Context, req *AcquireRequest) error {
	if req == nil || req.Holder == "" {
		return errors.New("acquire: holder is required")
	}
	if _, ok := policies[req.Class]; !ok {
		return errors.New("acquire: class must be live, repair or backfill")
	}
	if req.Cost.Core < 0 || req.Cost.GraphQL < 0 {
		return errors.New("acquire: cost must not be negative")
	}
	return nil
}

// acquire grants a lease only if no pause is in force, the class has
// room under its cap, and every resource can cover the open leases and
// this one and still stay above the class's floor. Otherwise it returns
// when to ask again.
func (b *budget) acquire(now time.Time, req *AcquireRequest) *AcquireResult {
	s := &b.in.State
	b.sweep(now)
	p := policies[req.Class]

	if now.Before(s.RetryAt) {
		return &AcquireResult{RetryAt: b.spread(s.RetryAt, p.spread)}
	}
	if b.open(req.Class) >= p.maxOpen {
		return &AcquireResult{RetryAt: b.spread(now.Add(p.wait), p.spread)}
	}

	var exhaustedUntil time.Time
	for _, name := range TrackedResources {
		r := s.Resources[name]
		if r.Limit <= 0 {
			// Nothing is known yet. A live sync goes ahead, since the
			// first read is on its way and one call cannot do harm; the
			// rest wait for the numbers.
			if req.Class != ClassLive {
				return &AcquireResult{RetryAt: now.Add(unknownWait)}
			}
			continue
		}
		remaining := r.Remaining
		if !now.Before(r.Reset) {
			// The window rolled over since the reading.
			remaining = r.Limit
		}
		reserve := int(math.Ceil(float64(r.Limit) * p.floor))
		if remaining-b.committed(name)-req.Cost.of(name) < reserve && r.Reset.After(exhaustedUntil) {
			exhaustedUntil = r.Reset
		}
	}
	if !exhaustedUntil.IsZero() {
		return &AcquireResult{RetryAt: b.spread(exhaustedUntil, exhaustedSpread)}
	}

	id := req.Holder + "#" + strconv.FormatInt(s.NextLease, 10)
	s.NextLease++
	s.Leases[id] = Lease{Holder: req.Holder, Class: req.Class, Cost: req.Cost, Expires: now.Add(p.ttl)}
	return &AcquireResult{Granted: true, LeaseID: id}
}

// open is the number of open leases of a class.
func (b *budget) open(class Class) int {
	n := 0
	for _, l := range b.in.State.Leases {
		if l.Class == class {
			n++
		}
	}
	return n
}

// committed is what the open leases may still spend from a resource.
func (b *budget) committed(resource string) int {
	n := 0
	for _, l := range b.in.State.Leases {
		n += l.Cost.of(resource)
	}
	return n
}

// spread moves t later by a few seconds that differ from one caller to
// the next, deterministically, so callers told to wait for the same
// instant do not all come back in it.
func (b *budget) spread(t time.Time, span int64) time.Time {
	s := &b.in.State
	d := time.Duration(s.NextLease%span) * time.Second
	s.NextLease++
	return t.Add(d)
}

// sweep releases leases past their expiry.
func (b *budget) sweep(now time.Time) {
	for id, l := range b.in.State.Leases {
		if !now.Before(l.Expires) {
			delete(b.in.State.Leases, id)
		}
	}
}

// report closes the lease, applies a pause GitHub asked for, and takes
// the readings the activity brought back.
func (b *budget) report(r *Report) {
	s := &b.in.State
	delete(s.Leases, r.LeaseID)
	if r.RetryAt.After(s.RetryAt) {
		s.RetryAt = r.RetryAt
	}
	b.observe(r.After)
}

// observe applies readings, resource by resource, where they are newer
// than what the budget holds.
func (b *budget) observe(r *Readings) {
	if r == nil || r.ObservedAt.IsZero() {
		return
	}
	for _, name := range TrackedResources {
		rd, ok := r.Resources[name]
		res := b.in.State.Resources[name]
		if !ok || r.ObservedAt.Before(res.Observed) {
			continue
		}
		res.Observed = r.ObservedAt
		res.Remaining, res.Reset = rd.Remaining, rd.Reset
		if rd.Limit > 0 {
			res.Limit = rd.Limit
		}
	}
}

// untilWake is the time to the next thing the main loop has to do by
// itself: a lease expiring, a refresh falling due, or the idle exit.
func (b *budget) untilWake(now time.Time) time.Duration {
	wake := now.Add(idleAfter)
	if idleAt := b.lastHandled.Add(idleAfter); idleAt.After(now) {
		wake = idleAt
	}
	for _, l := range b.in.State.Leases {
		if l.Expires.Before(wake) {
			wake = l.Expires
		}
	}
	if b.refresh == nil && b.asked && b.nextRefresh.Before(wake) {
		wake = b.nextRefresh
	}
	return max(wake.Sub(now), time.Second)
}

// Budget metrics, published through the SDK's metrics handler, which
// stays silent during replay.
const (
	MetricBudgetLimit     = "lore_budget_limit"
	MetricBudgetRemaining = "lore_budget_remaining"
	MetricBudgetLeases    = "lore_budget_open_leases"
)

func (b *budget) gauges(ctx workflow.Context) {
	m := workflow.GetMetricsHandler(ctx).WithTags(map[string]string{
		"installation": strconv.FormatInt(b.in.InstallationID, 10),
	})
	m.Gauge(MetricBudgetLeases).Update(float64(len(b.in.State.Leases)))
	for _, name := range TrackedResources {
		r := b.in.State.Resources[name]
		rm := m.WithTags(map[string]string{"resource": name})
		rm.Gauge(MetricBudgetLimit).Update(float64(r.Limit))
		rm.Gauge(MetricBudgetRemaining).Update(float64(r.Remaining))
	}
}
