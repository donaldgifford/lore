package activities

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

// Metrics is what the activities record. observability.Metrics
// implements it.
type Metrics interface {
	// Synced records a sync that changed the store: its class, and how
	// long it took from the oldest hint it answers to the commit.
	Synced(class string, lag time.Duration)
	// GraphQL records the points one query cost.
	GraphQL(operation string, points int)
	// IndexWritten records a write to the search index, and how long
	// each change it carried had waited.
	IndexWritten(operation string, documents int, lags []time.Duration)
	// IndexFailed records a failed write to or check of the index.
	IndexFailed(operation string)
	// IndexRebuilt records a pair going live.
	IndexRebuilt(at time.Time)
	// IndexVerified records what a check of the index found.
	IndexVerified(missing, extra, different, unexpected int)
}

type nopMetrics struct{}

func (nopMetrics) Synced(string, time.Duration)              {}
func (nopMetrics) GraphQL(string, int)                       {}
func (nopMetrics) IndexWritten(string, int, []time.Duration) {}
func (nopMetrics) IndexFailed(string)                        {}
func (nopMetrics) IndexRebuilt(time.Time)                    {}
func (nopMetrics) IndexVerified(int, int, int, int)          {}

// Options configure the Activities.
type Options struct {
	Config *config.Config
	Store  *store.Writer
	GitHub *Clients
	// Starter starts and signals workflows: the budget, and the
	// SyncThread of each thread repair finds stale.
	Starter *dispatch.Starter
	// Search writes the search index; nil without a search block.
	Search SearchIndex
	// Metrics may be nil.
	Metrics Metrics
	Logger  *slog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// Activities implements every activity package workflows names.
type Activities struct {
	cfg     *config.Config
	store   *store.Writer
	gh      *Clients
	start   *dispatch.Starter
	search  SearchIndex
	metrics Metrics
	log     *slog.Logger
	now     func() time.Time
}

// New returns the activities over opts.
func New(opts *Options) *Activities {
	a := &Activities{
		cfg:     opts.Config,
		store:   opts.Store,
		gh:      opts.GitHub,
		start:   opts.Starter,
		search:  opts.Search,
		metrics: opts.Metrics,
		log:     opts.Logger,
		now:     opts.Now,
	}
	if a.metrics == nil {
		a.metrics = nopMetrics{}
	}
	if a.log == nil {
		a.log = slog.Default()
	}
	if a.now == nil {
		a.now = time.Now
	}
	return a
}

// Registry is the part of a Temporal worker Register needs.
type Registry interface {
	RegisterActivityWithOptions(a any, options activity.RegisterOptions)
}

// Register registers every activity under its workflows package name.
func (a *Activities) Register(r Registry) {
	for name, fn := range map[string]any{
		workflows.AcquireBudgetActivity:         a.AcquireBudget,
		workflows.ReadRateLimitActivity:         a.ReadRateLimit,
		workflows.SyncThreadOnceActivity:        a.SyncThreadOnce,
		workflows.ReconcileScopeActivity:        a.ReconcileScope,
		workflows.BackfillPageActivity:          a.BackfillPage,
		workflows.DiscoverInstallationsActivity: a.DiscoverInstallations,
		workflows.RedeliverFailedActivity:       a.RedeliverFailed,
		workflows.FindStaleThreadsActivity:      a.FindStaleThreads,
		workflows.RefreshTeamsActivity:          a.RefreshTeams,
		workflows.MaintainActivity:              a.Maintain,
		workflows.WriteIndexBatchActivity:       a.WriteIndexBatch,
		workflows.BeginReindexActivity:          a.BeginReindex,
		workflows.ReindexPageActivity:           a.ReindexPage,
		workflows.GoLiveActivity:                a.GoLiveIndex,
		workflows.VerifyIndexActivity:           a.VerifyIndex,
	} {
		r.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: name})
	}
}

// errTypePermanent is the type of the application error an activity
// returns for an error no retry can cure.
const errTypePermanent = "Permanent"

// defaultSlowDown is how long the installation is paused when GitHub
// asks it to slow down and does not say for how long.
const defaultSlowDown = time.Minute

// installation is an installation an activity is working for.
type installation struct {
	db.Installation
	client *read.Client
}

// open returns the installation and a client for it. gone is true, and
// there is no client, when there is nothing to work for: lore has no
// record of the installation, or it was removed or suspended.
func (a *Activities) open(ctx context.Context, id int64) (inst *installation, gone bool, err error) {
	row, err := a.store.Installation(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if row.RemovedAt != nil || row.SuspendedAt != nil {
		return nil, true, nil
	}
	c, err := a.gh.Installation(ctx, row.App, row.ID, row.AccountType)
	if err != nil {
		gone, err = a.settle(id, nil, new(workflows.Usage), err)
		return nil, gone, err
	}
	return &installation{Installation: row, client: c}, false, nil
}

// settle ends an activity's dealings with GitHub: it notes in u what the
// client heard about the rate limit, and sorts err into the three things
// an activity can say (see the package comment). gone is true when what
// the activity was asked about no longer exists.
func (a *Activities) settle(installationID int64, c *read.Client, u *workflows.Usage, err error) (gone bool, _ error) {
	if c != nil {
		u.Rate = readings(c.Observed())
	}
	var limited *github.RateLimitedError
	switch {
	case err == nil:
		return false, nil
	case errors.As(err, &limited):
		wait := limited.RetryAfter
		if wait <= 0 {
			wait = defaultSlowDown
		}
		u.RetryAt = a.now().Add(wait)
		return false, nil
	case errors.Is(err, github.ErrInstallationGone), errors.Is(err, github.ErrNotFound):
		return true, nil
	case errors.Is(err, github.ErrUnauthorized):
		// The cached token was refused; the retry mints another.
		a.gh.Forget(installationID)
		return false, err
	case permanent(err):
		return false, temporal.NewNonRetryableApplicationError(err.Error(), errTypePermanent, err)
	}
	return false, err
}

// permanent reports whether err is one no retry will cure.
func permanent(err error) bool {
	for _, target := range []error{
		github.ErrTokenPermissions, github.ErrForbidden, github.ErrUnprocessable, github.ErrPermanent,
		store.ErrInvalidEvent, store.ErrUnknownKind,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// readings converts what a client heard into the budget's shape, nil if
// it heard nothing.
func readings(r github.Readings) *workflows.Readings {
	if r.ObservedAt.IsZero() || len(r.Resources) == 0 {
		return nil
	}
	out := workflows.Readings{Resources: make(map[string]workflows.Reading, len(r.Resources)), ObservedAt: r.ObservedAt}
	for name, v := range r.Resources {
		out.Resources[name] = workflows.Reading{Limit: v.Limit, Remaining: v.Remaining, Reset: v.Reset}
	}
	return &out
}

// eventKey returns the prefix of the keys of the events an activity
// appends. It names the attempt, not the content: an attempt is an
// observation, and a retry that reads GitHub again is a new one, which
// may see a state the first did not. Reading the same state twice is
// caught by the store's snapshot digest, not by the key.
func eventKey(ctx context.Context, source store.Source) string {
	info := activity.GetInfo(ctx)
	return fmt.Sprintf("%s:%s:%s:%d", source, info.WorkflowExecution.RunID, info.ActivityID, info.Attempt)
}
