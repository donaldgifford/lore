package workflows

import (
	"errors"
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/donaldgifford/lore/internal/observability"
)

// errSlowDown is what a leased step returns when GitHub asked the
// installation to slow down. The budget has been told; the caller keeps
// what it was doing and asks for a lease again, which waits out the
// pause.
var errSlowDown = errors.New("github asked the installation to slow down")

// leaser takes and returns leases on an installation's budget for one
// workflow.
type leaser struct {
	installationID int64
	// n numbers the workflow's acquires, for the Update id.
	n int
}

// acquire asks the installation's budget for a lease until it gets one,
// waiting until the time each refusal names. class is asked again
// before every attempt, and more, when not nil, cuts a wait short: a
// thread waiting for a repair lease must not sit out the wait when a
// webhook makes its sync a live one.
func (l *leaser) acquire(ctx workflow.Context, cost Cost, class func() Class, more func() bool) (string, error) {
	info := workflow.GetInfo(ctx)
	holder := info.WorkflowExecution.ID
	for {
		asked := class()
		l.n++
		in := AcquireInput{
			InstallationID: l.installationID,
			UpdateID:       fmt.Sprintf("%s/%s/acquire-%d", holder, info.WorkflowExecution.RunID, l.n),
			Request:        AcquireRequest{Holder: holder, Class: asked, Cost: cost},
		}
		var res AcquireResult
		actx := budgetOptions(ctx, asked, l.installationID)
		if err := workflow.ExecuteActivity(actx, AcquireBudgetActivity, &in).Get(ctx, &res); err != nil {
			return "", err
		}
		if res.Granted {
			return res.LeaseID, nil
		}
		if err := l.wait(ctx, res.RetryAt, asked, class, more); err != nil {
			return "", err
		}
	}
}

// wait sleeps until the time a refusal named, or until the class has
// become more urgent than the one that was refused.
func (*leaser) wait(ctx workflow.Context, until time.Time, asked Class, class func() Class, more func() bool) error {
	first := true
	for {
		left := until.Sub(workflow.Now(ctx))
		if first {
			left = max(left, time.Second)
			first = false
		}
		if left <= 0 {
			return nil
		}
		if more == nil {
			return workflow.Sleep(ctx, left)
		}
		woken, err := workflow.AwaitWithTimeout(ctx, left, more)
		if err != nil || !woken || class() < asked {
			return err
		}
	}
}

// report gives a lease back, with what GitHub said. A report that does
// not get through only delays things: the lease expires by itself.
func (l *leaser) report(ctx workflow.Context, leaseID string, u *Usage) {
	r := Report{LeaseID: leaseID, After: u.Rate, RetryAt: u.RetryAt}
	err := workflow.SignalExternalWorkflow(ctx, InstallationWorkflowID(l.installationID), "", ReportSignal, &r).Get(ctx, nil)
	if err != nil {
		workflow.GetLogger(ctx).Warn("budget: report not delivered; the lease will expire",
			observability.FieldInstallationID, l.installationID, "lease", leaseID, observability.FieldError, err)
	}
}

// do runs one leased activity: take a lease, run it, give the lease
// back. out receives the activity's result. It returns errSlowDown when
// the activity stopped because GitHub asked the installation to.
func (l *leaser) do(
	ctx workflow.Context, class Class, cost Cost, activity string, in any, out interface{ usage() *Usage },
) error {
	lease, err := l.acquire(ctx, cost, func() Class { return class }, nil)
	if err != nil {
		return err
	}
	return l.run(ctx, lease, class, activity, in, out)
}

// run runs an activity under a lease already held, and gives the lease
// back.
func (l *leaser) run(
	ctx workflow.Context, lease string, class Class, activity string, in any, out interface{ usage() *Usage },
) error {
	err := workflow.ExecuteActivity(leasedOptions(ctx, class, l.installationID), activity, in).Get(ctx, out)
	u := out.usage()
	l.report(ctx, lease, u)
	switch {
	case err != nil:
		return err
	case !u.RetryAt.IsZero():
		return errSlowDown
	}
	return nil
}

// permanent reports whether err is one no retry will cure: an activity
// said so, and the workflow should fail where someone will see it.
func permanent(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.NonRetryable()
}

// Backoff between a workflow's own retries of a step that keeps failing.
const (
	backoffFirst = 30 * time.Second
	backoffMax   = 10 * time.Minute
)

// backoff is how long to wait before the next try after failures
// consecutive failures: nothing after none, then doubling to backoffMax.
func backoff(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := backoffFirst
	for i := 1; i < failures && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// maxRounds bounds the rounds of one run of a looping workflow, so its
// history stays small; it continues as new after that.
const maxRounds = 20
