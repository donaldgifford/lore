package service

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/store"
)

// ComponentID names a part of lore the status page reports on. The list
// is closed: api/openapi.yaml names the same ones.
type ComponentID string

// The components, in the order the page lists them.
const (
	ComponentAPI      ComponentID = "api"
	ComponentPostgres ComponentID = "postgres"
	ComponentTemporal ComponentID = "temporal"
	ComponentWorkers  ComponentID = "workers"
	ComponentWebhooks ComponentID = "webhooks"
	ComponentSync     ComponentID = "sync"
	ComponentRepair   ComponentID = "repair"
	ComponentBackfill ComponentID = "backfill"
	ComponentBudget   ComponentID = "github_budget"
	ComponentOpenBao  ComponentID = "openbao"
	ComponentSearch   ComponentID = "search"
)

// State is how a component, or lore as a whole, is.
type State string

// The states, from best to worst; unknown is what has not been read.
const (
	StateOperational State = "operational"
	StateDegraded    State = "degraded"
	StateDown        State = "down"
	StateUnknown     State = "unknown"
)

// Component is one line of the status: a state, a few words on why, and
// the time it is about (the last delivery, repair or rebuild). Nothing
// in it names or counts a repository, an account or an installation.
type Component struct {
	ID      ComponentID
	State   State
	Summary string
	At      *time.Time
}

// Report is the status as last computed. CheckedAt is zero, and every
// component unknown, until the first refresh.
type Report struct {
	State      State
	CheckedAt  time.Time
	Components []Component
}

// Budget is an installation's GitHub rate budget, as its workflow holds
// it.
type Budget struct {
	Resources []ResourceBudget
	// RetryAt is a pause GitHub asked for; zero when there is none.
	RetryAt time.Time
}

// ResourceBudget is one of GitHub's rate limits: core or graphql.
type ResourceBudget struct {
	Name      string
	Limit     int
	Remaining int
	Reset     time.Time
}

// IndexCheck is the last nightly comparison of the search index with
// the store.
type IndexCheck struct {
	At time.Time
	// Unexpected is how many differences were not already waiting to be
	// written: each is a bug.
	Unexpected int
}

// StatusReader is what the status reads of the store.
type StatusReader interface {
	Ping(ctx context.Context) error
	LatestDelivery(ctx context.Context) (time.Time, bool, error)
	OldestWaiting(ctx context.Context, kinds ...store.OutboxKind) (time.Time, bool, error)
	InstallationRepairs(ctx context.Context) ([]store.InstallationRepair, error)
	BackfillRepos(ctx context.Context) ([]store.BackfillRepo, error)
	LiveSearchIndex(ctx context.Context) (store.SearchIndex, bool, error)
}

// TemporalStatus is what the status asks of Temporal.
type TemporalStatus interface {
	CheckHealth(ctx context.Context) error
	// LastPoll is when a worker last asked the task queue for work, and
	// false when none has.
	LastPoll(ctx context.Context) (time.Time, bool, error)
	Budget(ctx context.Context, installationID int64) (Budget, error)
	// LastIndexCheck is the last finished nightly check, and false when
	// none has finished.
	LastIndexCheck(ctx context.Context) (IndexCheck, bool, error)
}

// SealCheck is a check that the sealer works: OpenBao answers and lore
// may use its key.
type SealCheck interface {
	Check(ctx context.Context) error
}

// How the status reads what it finds.
const (
	// DefaultStatusEvery is how often the status is computed, as boop
	// does: the handler only reads the last report.
	DefaultStatusEvery = 30 * time.Second
	// probeTimeout bounds each thing the status asks.
	probeTimeout = 5 * time.Second
	// webhooksQuiet is how long without a delivery before webhooks are
	// degraded: a quiet day is possible, a quiet one longer is not.
	webhooksQuiet = 24 * time.Hour
	// syncSlow and syncStuck are how long the oldest waiting sync may
	// wait before sync is degraded, and then down.
	syncSlow  = 15 * time.Minute
	syncStuck = time.Hour
	// indexSlow is the index lag past which search is degraded.
	indexSlow = 5 * time.Minute
	// workersGone is how long without a worker polling before workers
	// are down.
	workersGone = 2 * time.Minute
	// repairLate is how many repair intervals may pass without one
	// before repair is degraded.
	repairLate = 3
	// budgetLow is the share of a limit left below which the budget is
	// degraded.
	budgetLow = 0.1
)

// syncKinds are the outbox rows that are sync work, the index aside.
var syncKinds = []store.OutboxKind{store.OutboxSyncThread, store.OutboxSyncHead, store.OutboxReconcileInstallation}

// ErrAdminOnly is a request only an admin may make.
var ErrAdminOnly = errors.New("only an admin may see this")

// StatusOptions configures a Status. Temporal, Sealer and Search are
// left out of the report when lore runs without them.
type StatusOptions struct {
	Reader   StatusReader
	Temporal TemporalStatus
	// Sealer is nil when the tokens are sealed with a key file: there is
	// no OpenBao to report on.
	Sealer        SealCheck
	SearchEnabled bool
	// RepairEvery is the repair schedule.
	RepairEvery time.Duration
	Every       time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

// Status computes lore's status on a timer and keeps the last report
// in memory, so the status page answers while Postgres is down.
type Status struct {
	o    StatusOptions
	ids  []ComponentID
	mu   sync.RWMutex
	last Report
}

// NewStatus is a Status whose report is unknown until Run first
// refreshes it.
func NewStatus(o *StatusOptions) *Status {
	s := &Status{o: *o}
	if s.o.Every <= 0 {
		s.o.Every = DefaultStatusEvery
	}
	if s.o.Now == nil {
		s.o.Now = time.Now
	}
	if s.o.Logger == nil {
		s.o.Logger = slog.New(slog.DiscardHandler)
	}
	s.ids = []ComponentID{ComponentAPI, ComponentPostgres}
	if s.o.Temporal != nil {
		s.ids = append(s.ids, ComponentTemporal, ComponentWorkers)
	}
	s.ids = append(s.ids, ComponentWebhooks, ComponentSync, ComponentRepair, ComponentBackfill)
	if s.o.Temporal != nil {
		s.ids = append(s.ids, ComponentBudget)
	}
	if s.o.Sealer != nil {
		s.ids = append(s.ids, ComponentOpenBao)
	}
	if s.o.SearchEnabled {
		s.ids = append(s.ids, ComponentSearch)
	}
	unknown := make([]Component, len(s.ids))
	for i, id := range s.ids {
		unknown[i] = Component{ID: id, State: StateUnknown, Summary: "not checked yet"}
	}
	s.last = Report{State: StateUnknown, Components: unknown}
	return s
}

// Report is the last report computed.
func (s *Status) Report() Report {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last
}

// Run refreshes the report at once and then every interval, until ctx
// ends.
func (s *Status) Run(ctx context.Context) error {
	t := time.NewTicker(s.o.Every)
	defer t.Stop()
	for {
		s.Refresh(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Refresh computes the report now.
func (s *Status) Refresh(ctx context.Context) {
	c := &check{s: s, now: s.o.Now(), found: map[ComponentID]Component{}}
	c.run(ctx)
	out := make([]Component, len(s.ids))
	for i, id := range s.ids {
		comp, ok := c.found[id]
		if !ok {
			comp = Component{State: StateUnknown, Summary: "could not be read"}
		}
		comp.ID = id
		out[i] = comp
	}
	r := Report{State: overall(out), CheckedAt: c.now, Components: out}
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}

// overall is the worst state any component is in. A component that
// could not be read does not make lore look healthier or worse, unless
// none could.
func overall(cs []Component) State {
	worst := StateUnknown
	for i := range cs {
		switch cs[i].State {
		case StateDown:
			return StateDown
		case StateDegraded:
			worst = StateDegraded
		case StateOperational:
			if worst == StateUnknown {
				worst = StateOperational
			}
		case StateUnknown:
		}
	}
	return worst
}

// check is one refresh under way.
type check struct {
	s     *Status
	now   time.Time
	found map[ComponentID]Component
}

func (c *check) set(id ComponentID, st State, summary string, at *time.Time) {
	c.found[id] = Component{State: st, Summary: summary, At: at}
}

// probe runs fn with the probe timeout.
func probe[T any](ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return fn(ctx)
}

func (c *check) run(ctx context.Context) {
	c.set(ComponentAPI, StateOperational, "answering", nil)
	r := c.s.o.Reader
	if _, err := probe(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, r.Ping(ctx) }); err != nil {
		c.s.o.Logger.WarnContext(ctx, "status: postgres", slog.Any("error", err))
		c.set(ComponentPostgres, StateDown, "not answering", nil)
	} else {
		c.set(ComponentPostgres, StateOperational, "answering", nil)
		c.store(ctx)
	}
	if c.s.o.Temporal != nil {
		c.temporal(ctx)
	}
	if c.s.o.Sealer != nil {
		if _, err := probe(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, c.s.o.Sealer.Check(ctx) }); err != nil {
			c.s.o.Logger.WarnContext(ctx, "status: openbao", slog.Any("error", err))
			c.set(ComponentOpenBao, StateDown, "sealing failed", nil)
		} else {
			c.set(ComponentOpenBao, StateOperational, "sealing", nil)
		}
	}
}

// store reads what Postgres says of the webhooks, sync, repair, backfill
// and search. What fails to read stays unknown.
func (c *check) store(ctx context.Context) {
	r := c.s.o.Reader
	if at, ok, err := pair(probe2(ctx, r.LatestDelivery)); err == nil {
		switch {
		case !ok:
			c.set(ComponentWebhooks, StateUnknown, "no delivery yet", nil)
		case c.now.Sub(at) > webhooksQuiet:
			c.set(ComponentWebhooks, StateDegraded, "no delivery for over a day", &at)
		default:
			c.set(ComponentWebhooks, StateOperational, "receiving", &at)
		}
	}
	waiting := func(ctx context.Context) (time.Time, bool, error) { return r.OldestWaiting(ctx, syncKinds...) }
	if at, ok, err := pair(probe2(ctx, waiting)); err == nil {
		age := c.now.Sub(at)
		switch {
		case !ok:
			c.set(ComponentSync, StateOperational, "nothing waiting", nil)
		case age > syncStuck:
			c.set(ComponentSync, StateDown, "work has waited over an hour", &at)
		case age > syncSlow:
			c.set(ComponentSync, StateDegraded, "work is waiting", &at)
		default:
			c.set(ComponentSync, StateOperational, "keeping up", &at)
		}
	}
	if repairs, err := probe(ctx, r.InstallationRepairs); err == nil {
		c.repair(repairs)
	}
	if repos, err := probe(ctx, r.BackfillRepos); err == nil {
		c.backfill(repos)
	}
	if c.s.o.SearchEnabled {
		c.search(ctx)
	}
}

func (c *check) repair(repairs []store.InstallationRepair) {
	if len(repairs) == 0 {
		c.set(ComponentRepair, StateUnknown, "nothing to repair yet", nil)
		return
	}
	var oldest *time.Time
	failed := false
	for i := range repairs {
		at := repairs[i].LastRepairAt
		if at == nil {
			c.set(ComponentRepair, StateUnknown, "not run yet", nil)
			return
		}
		if oldest == nil || at.Before(*oldest) {
			oldest = at
		}
		failed = failed || repairs[i].LastRepairError != ""
	}
	switch {
	case failed:
		c.set(ComponentRepair, StateDegraded, "the last repair failed", oldest)
	case c.s.o.RepairEvery > 0 && c.now.Sub(*oldest) > repairLate*c.s.o.RepairEvery:
		c.set(ComponentRepair, StateDegraded, "repair is late", oldest)
	default:
		c.set(ComponentRepair, StateOperational, "repaired", oldest)
	}
}

func (c *check) backfill(repos []store.BackfillRepo) {
	if len(repos) == 0 {
		c.set(ComponentBackfill, StateUnknown, "nothing to backfill yet", nil)
		return
	}
	var latest *time.Time
	for i := range repos {
		if repos[i].State != store.BackfillDone {
			c.set(ComponentBackfill, StateDegraded, "catching up", nil)
			return
		}
		if at := repos[i].DoneAt; at != nil && (latest == nil || at.After(*latest)) {
			latest = at
		}
	}
	c.set(ComponentBackfill, StateOperational, "done", latest)
}

func (c *check) search(ctx context.Context) {
	r := c.s.o.Reader
	live, ok, err := pair(probe2(ctx, r.LiveSearchIndex))
	if err != nil {
		return
	}
	if !ok {
		c.set(ComponentSearch, StateDown, "no index is built yet", nil)
		return
	}
	built := live.BuiltAt
	lagging := func(ctx context.Context) (time.Time, bool, error) { return r.OldestWaiting(ctx, store.OutboxIndex) }
	at, waiting, err := pair(probe2(ctx, lagging))
	if err != nil {
		return
	}
	if waiting && c.now.Sub(at) > indexSlow {
		c.set(ComponentSearch, StateDegraded, "the index is behind", built)
		return
	}
	if c.s.o.Temporal != nil {
		last, ok, err := pair(probe2(ctx, c.s.o.Temporal.LastIndexCheck))
		if err == nil && ok && last.Unexpected > 0 {
			c.set(ComponentSearch, StateDegraded, "the last nightly check found differences", built)
			return
		}
	}
	c.set(ComponentSearch, StateOperational, "up to date", built)
}

func (c *check) temporal(ctx context.Context) {
	t := c.s.o.Temporal
	if _, err := probe(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, t.CheckHealth(ctx) }); err != nil {
		c.s.o.Logger.WarnContext(ctx, "status: temporal", slog.Any("error", err))
		c.set(ComponentTemporal, StateDown, "not answering", nil)
		return
	}
	c.set(ComponentTemporal, StateOperational, "answering", nil)
	if at, ok, err := pair(probe2(ctx, t.LastPoll)); err == nil {
		switch {
		case !ok || c.now.Sub(at) > workersGone:
			c.set(ComponentWorkers, StateDown, "no worker is polling", nil)
		default:
			c.set(ComponentWorkers, StateOperational, "polling", &at)
		}
	}
	c.budget(ctx)
}

// budget asks each installation's workflow for its budget. One whose
// workflow cannot be asked leaves the budget unknown.
func (c *check) budget(ctx context.Context) {
	if _, ok := c.found[ComponentPostgres]; !ok || c.found[ComponentPostgres].State != StateOperational {
		return
	}
	repairs, err := probe(ctx, c.s.o.Reader.InstallationRepairs)
	if err != nil {
		return
	}
	low := false
	for i := range repairs {
		id := repairs[i].ID
		b, err := probe(ctx, func(ctx context.Context) (Budget, error) { return c.s.o.Temporal.Budget(ctx, id) })
		if err != nil {
			return
		}
		low = low || b.Low(c.now)
	}
	if low {
		c.set(ComponentBudget, StateDegraded, "running low", nil)
		return
	}
	c.set(ComponentBudget, StateOperational, "plenty left", nil)
}

// Low reports whether the budget is paused or a limit is nearly spent.
func (b *Budget) Low(now time.Time) bool {
	if b.RetryAt.After(now) {
		return true
	}
	for _, r := range b.Resources {
		if r.Limit > 0 && r.Reset.After(now) && float64(r.Remaining) < budgetLow*float64(r.Limit) {
			return true
		}
	}
	return false
}

// SyncInstallation is one installation as an admin sees it: its repair,
// its budget, and each repository's backfill.
type SyncInstallation struct {
	store.InstallationRepair
	// Budget is nil when Temporal could not be asked.
	Budget *Budget
	Repos  []store.BackfillRepo
}

// SyncStatus is each installation and repository with its backfill,
// last repair and remaining budget. Only an admin may read it, and it
// reads the store and Temporal at once.
func (s *Status) SyncStatus(ctx context.Context, p auth.Principal) ([]SyncInstallation, error) {
	if !p.Admin() {
		return nil, ErrAdminOnly
	}
	repairs, err := s.o.Reader.InstallationRepairs(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := s.o.Reader.BackfillRepos(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SyncInstallation, len(repairs))
	at := make(map[int64]int, len(repairs))
	for i := range repairs {
		out[i] = SyncInstallation{InstallationRepair: repairs[i], Repos: []store.BackfillRepo{}}
		at[repairs[i].ID] = i
		if s.o.Temporal != nil {
			id := repairs[i].ID
			if b, err := probe(ctx, func(ctx context.Context) (Budget, error) { return s.o.Temporal.Budget(ctx, id) }); err == nil {
				out[i].Budget = &b
			}
		}
	}
	for i := range repos {
		if j, ok := at[repos[i].InstallationID]; ok {
			out[j].Repos = append(out[j].Repos, repos[i])
		}
	}
	return out, nil
}

// probe2 runs a read that answers a value, whether there was one, and an
// error, under the probe timeout.
func probe2[T any](ctx context.Context, fn func(context.Context) (T, bool, error)) (triple[T], error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	v, ok, err := fn(ctx)
	return triple[T]{v, ok}, err
}

type triple[T any] struct {
	v  T
	ok bool
}

func pair[T any](t triple[T], err error) (T, bool, error) { return t.v, t.ok, err }
