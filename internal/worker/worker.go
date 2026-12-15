// Package worker runs the worker role: a Temporal worker with every
// workflow and activity registered, and the schedules that drive repair
// and maintenance, and with a search block the nightly check of the
// index. WatchIndex, run beside it, starts a rebuild of the index when
// it needs one. cmd/lore builds its Options from lore.hcl and the
// environment; the end-to-end suite builds them against a dev server and
// a fake GitHub.
//
// The shape follows boop's internal/worker.
package worker

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/activities"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/temporal"
	"github.com/donaldgifford/lore/internal/workflows"
)

// MaintenanceEvery is how often the maintenance schedule runs.
const MaintenanceEvery = time.Hour

// VerifyIndexEvery is how often the search index is checked against the
// store, with a search block.
const VerifyIndexEvery = 24 * time.Hour

// Options are everything the worker role runs with.
type Options struct {
	Config *config.Config
	// Temporal is connected to the namespace.
	Temporal client.Client
	Worker   temporal.WorkerConfig
	// Store appends as lore_writer. The caller owns its pool.
	Store *store.Writer
	// GitHub overrides the clients built from Config (tests).
	GitHub *activities.Clients
	// Search writes the search index; nil without a search block.
	Search activities.SearchIndex
	// Metrics may be nil.
	Metrics activities.Metrics
	Logger  *slog.Logger
	// Now is the activities' clock; time.Now when nil.
	Now func() time.Time
}

// Worker is the worker role.
type Worker struct {
	o       *Options
	log     *slog.Logger
	started atomic.Bool
}

// New returns the worker role over o.
func New(o *Options) *Worker {
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Worker{o: o, log: log}
}

// Started reports whether the worker is polling with its build promoted
// and its schedules in place. It is the worker's readiness.
func (w *Worker) Started() bool { return w.started.Load() }

// Run starts the versioned worker, promotes its build, ensures the
// schedules and polls until ctx ends. Then it stops polling and waits,
// up to the worker's stop timeout, for the activities in flight.
func (w *Worker) Run(ctx context.Context) error {
	o := w.o
	gh := o.GitHub
	if gh == nil {
		gh = activities.NewClients(o.Config)
	}
	acts := activities.New(&activities.Options{
		Config: o.Config,
		Store:  o.Store,
		GitHub: gh,
		Starter: &dispatch.Starter{
			Client: o.Temporal, TaskQueue: o.Worker.TaskQueue, Debounce: o.Config.Sync.Debounce,
		},
		Search:  o.Search,
		Metrics: o.Metrics,
		Logger:  w.log,
		Now:     o.Now,
	})

	tw := temporal.NewWorker(o.Temporal, &o.Worker)
	workflows.Register(tw)
	acts.Register(tw)
	if err := tw.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	defer tw.Stop()

	// A versioned worker is dispatched nothing until its build is the
	// deployment's current version.
	if err := temporal.PromoteBuild(ctx, o.Temporal, o.Worker.DeploymentName(), o.Worker.BuildID, w.log); err != nil {
		return fmt.Errorf("promote build %s: %w", o.Worker.BuildID, err)
	}
	if err := EnsureSchedules(ctx, o.Temporal, o.Config, o.Worker.TaskQueue); err != nil {
		return err
	}
	w.started.Store(true)
	w.log.InfoContext(ctx, "worker started", "task_queue", o.Worker.TaskQueue, "build_id", o.Worker.BuildID)

	<-ctx.Done()
	w.started.Store(false)
	w.log.Info("stopping: no new tasks; activities in flight finish", "stop_timeout", o.Worker.StopTimeout)
	return nil
}

// EnsureSchedules creates or updates the schedules the worker relies
// on: a repair per app block, every sync.repair_every, and maintenance.
// It is idempotent, and every worker calls it at startup.
func EnsureSchedules(ctx context.Context, c client.Client, cfg *config.Config, taskQueue string) error {
	for _, app := range cfg.Apps {
		err := temporal.EnsureSchedule(ctx, c, &temporal.Schedule{
			ID:        workflows.RepairScheduleID(app.Name),
			Every:     cfg.Sync.RepairEvery,
			Workflow:  workflows.RepairWorkflowName,
			Args:      []any{&workflows.RepairInput{App: app.Name}},
			TaskQueue: taskQueue,
			Priority:  workflows.TaskPriority(workflows.ClassRepair, 0),
		})
		if err != nil {
			return err
		}
	}
	if cfg.Search.Enabled() {
		err := temporal.EnsureSchedule(ctx, c, &temporal.Schedule{
			ID:        workflows.VerifyIndexScheduleID,
			Every:     VerifyIndexEvery,
			Workflow:  workflows.VerifyIndexName,
			TaskQueue: taskQueue,
			Priority:  workflows.TaskPriority(workflows.ClassBackfill, 0),
		})
		if err != nil {
			return err
		}
	}
	return temporal.EnsureSchedule(ctx, c, &temporal.Schedule{
		ID:        workflows.MaintenanceScheduleID,
		Every:     MaintenanceEvery,
		Workflow:  workflows.MaintenanceWorkflowName,
		TaskQueue: taskQueue,
		Priority:  workflows.TaskPriority(workflows.ClassBackfill, 0),
	})
}
