package workflows

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// budgetOptions run AcquireBudget. The activity only talks to Temporal,
// so it retries until it gets through: a caller that gave up would have
// nothing better to do than ask again.
func budgetOptions(ctx workflow.Context, class Class, installationID int64) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 2,
			MaximumInterval:    30 * time.Second,
		},
		Priority: TaskPriority(class, installationID),
	})
}

// rateLimitOptions run ReadRateLimit from the InstallationWorkflow. A
// failure is retried a few times and then left to the next refresh, so a
// GitHub outage never pins the budget's main loop.
func rateLimitOptions(ctx workflow.Context, installationID int64) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    5 * time.Second,
			BackoffCoefficient: 2,
			MaximumInterval:    time.Minute,
			MaximumAttempts:    4,
		},
		Priority: TaskPriority(ClassLive, installationID),
	})
}

// Timeouts of a leased activity. Each class's schedule-to-close is
// shorter than its lease (see policies), so a lease always outlives the
// activity it was granted for.
const (
	liveStartToClose    = 45 * time.Second
	liveScheduleToClose = 100 * time.Second
	slowStartToClose    = 5 * time.Minute
	slowScheduleToClose = 14 * time.Minute
	slowHeartbeat       = time.Minute
	leasedAttempts      = 3
)

// leasedOptions run an activity that holds a lease of the class. A few
// quick retries cover a blip; after that the workflow decides, because
// only it can give the lease back and wait.
func leasedOptions(ctx workflow.Context, class Class, installationID int64) workflow.Context {
	opts := workflow.ActivityOptions{
		StartToCloseTimeout:    liveStartToClose,
		ScheduleToCloseTimeout: liveScheduleToClose,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    2 * time.Second,
			BackoffCoefficient: 2,
			MaximumAttempts:    leasedAttempts,
		},
		Priority: TaskPriority(class, installationID),
	}
	if class != ClassLive {
		opts.StartToCloseTimeout = slowStartToClose
		opts.ScheduleToCloseTimeout = slowScheduleToClose
		opts.HeartbeatTimeout = slowHeartbeat
	}
	return workflow.WithActivityOptions(ctx, opts)
}

// appOptions run the activities that act as the App itself or only touch
// the store: finding installations, redelivery, maintenance. They spend
// no installation's budget.
func appOptions(ctx workflow.Context) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Minute,
		HeartbeatTimeout:    slowHeartbeat,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    10 * time.Second,
			BackoffCoefficient: 2,
			MaximumAttempts:    leasedAttempts,
		},
		Priority: TaskPriority(ClassRepair, 0),
	})
}
