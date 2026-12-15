package activities

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.temporal.io/sdk/activity"

	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

// GraphQL operation names, the operation label of the cost metric.
const (
	opThread         = "Thread"
	opIssue          = "Issue"
	opThreadFiles    = "ThreadFiles"
	opPulls          = "Pulls"
	opIssues         = "Issues"
	opUpdatedThreads = "UpdatedThreads"
)

// mergeableUnknown is GitHub's answer while it has not yet computed
// whether a pull request can be merged. It computes it when asked, and
// sends no webhook when it is done.
const mergeableUnknown = "UNKNOWN"

// SyncThreadOnce reads one pull request from GitHub and writes it to the
// store (ADR-0006): the whole of its state in one query, the rest of its
// changed files when the first page was full, and, for a deep sync,
// everything written on it.
func (a *Activities) SyncThreadOnce(ctx context.Context, in *workflows.SyncThreadRequest) (res *workflows.SyncThreadResult, err error) {
	start := a.now()
	ctx, span := observability.Tracer().Start(ctx, "sync", trace.WithLinks(links(ctx, in.Links)...))
	defer span.End()
	defer func() { a.logSync(ctx, in, res, err, a.now().Sub(start)) }()
	return a.syncThreadOnce(ctx, in)
}

// links turns the traces of the hints a sync answers into span links.
func links(ctx context.Context, traceparents []string) []trace.Link {
	out := make([]trace.Link, 0, len(traceparents))
	for _, tp := range traceparents {
		if l, ok := observability.Link(ctx, tp); ok {
			out = append(out, l)
		}
	}
	return out
}

// logSync writes the line each sync leaves, carrying the delivery that
// caused it so the two can be found together.
func (a *Activities) logSync(ctx context.Context, in *workflows.SyncThreadRequest, res *workflows.SyncThreadResult, err error, took time.Duration) {
	attrs := []any{
		observability.FieldRepoID, in.RepoID,
		observability.FieldNumber, in.Number,
		observability.FieldInstallationID, in.InstallationID,
		"class", in.Class.String(),
		observability.FieldDurationMS, took.Milliseconds(),
	}
	if in.DeliveryID != "" {
		attrs = append(attrs, observability.FieldDeliveryID, observability.LogSafe(in.DeliveryID),
			observability.FieldDeliveries, in.Deliveries)
	}
	if err != nil {
		a.log.WarnContext(ctx, "sync", append(attrs, observability.FieldError, err)...)
		return
	}
	outcome := res.Outcome
	if res.Gone {
		outcome = "gone"
	}
	a.log.InfoContext(ctx, "sync", append(attrs, observability.FieldOutcome, outcome)...)
}

func (a *Activities) syncThreadOnce(ctx context.Context, in *workflows.SyncThreadRequest) (*workflows.SyncThreadResult, error) {
	res := new(workflows.SyncThreadResult)
	repo, err := a.store.Repo(ctx, in.RepoID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !syncable(&repo)) {
		res.Gone = true
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		res.Gone = gone
		return res, err
	}

	source := store.SourceSync
	if in.Acted {
		source = store.SourceAction
	}
	job := recording{
		inst: inst, repo: &repo, source: source, deep: in.Deep,
		key: eventKey(ctx, source), usage: &res.Usage,
	}
	outcome, snap, err := a.syncThread(ctx, &job, in)
	res.Gone, err = a.settle(inst.ID, inst.client, &res.Usage, err)
	if err != nil || res.Gone || !res.RetryAt.IsZero() {
		return res, err
	}
	if snap == nil {
		res.Gone = true
		return res, nil
	}
	res.Outcome = string(outcome)
	res.Recheck = snap.Thread.State == store.StateOpen && snap.Thread.Mergeable == mergeableUnknown
	if outcome == store.OutcomeApplied && !in.HintedAt.IsZero() {
		a.metrics.Synced(in.Class.String(), a.now().Sub(in.HintedAt))
	}
	return res, nil
}

// isIssue reports whether the thread a sync is for is an issue: its hints
// say so, or the store holds it as one.
func (a *Activities) isIssue(ctx context.Context, in *workflows.SyncThreadRequest) (bool, error) {
	if in.Issue {
		return true, nil
	}
	kind, _, err := a.store.ThreadKind(ctx, in.RepoID, in.Number)
	return kind == store.ThreadIssue, err
}

// syncable reports whether a repository's threads are lore's to sync.
func syncable(repo *db.Repo) bool {
	return repo.InScope && repo.RemovedAt == nil
}

// syncThread reads a thread, as an issue or a pull request, and records
// it. A number that is not a pull request is read again as an issue: a
// hint may not know which it is. The snapshot is nil, with no error, for
// a thread that does not exist.
func (a *Activities) syncThread(ctx context.Context, job *recording, in *workflows.SyncThreadRequest) (store.Outcome, *read.Snapshot, error) {
	issue, err := a.isIssue(ctx, in)
	if err != nil {
		return "", nil, err
	}
	job.observedAt = a.now()
	c, owner, name, number := job.inst.client, job.repo.OwnerLogin, job.repo.Name, in.Number
	var snap *read.Snapshot
	var cost read.Cost
	if !issue {
		snap, cost, err = c.Thread(ctx, owner, name, number)
		a.spent(job.usage, opThread, cost)
		if err != nil {
			return "", nil, err
		}
	}
	if snap == nil {
		snap, cost, err = c.Issue(ctx, owner, name, number)
		a.spent(job.usage, opIssue, cost)
		if err != nil || snap == nil {
			return "", nil, err
		}
	}
	outcome, err := a.record(ctx, job, snap)
	return outcome, snap, err
}

// spent adds a query's cost to the activity's usage and the metric.
func (a *Activities) spent(u *workflows.Usage, operation string, cost read.Cost) {
	u.GraphQLCost += cost.Cost
	a.metrics.GraphQL(operation, cost.Cost)
}

// recording is one snapshot on its way into the store.
type recording struct {
	inst *installation
	repo *db.Repo
	// observedAt is when the snapshot was asked for. It is taken before
	// the request goes out, so a webhook that lands while GitHub is
	// answering counts as the later observation.
	observedAt time.Time
	source     store.Source
	// deep lists everything written on the thread, not only each
	// reviewer's latest review.
	deep bool
	// key is the prefix of the event keys.
	key   string
	usage *workflows.Usage
}

// record completes a snapshot and appends it: the thread, and whatever
// written on it the store does not already hold in that version.
func (a *Activities) record(ctx context.Context, job *recording, snap *read.Snapshot) (store.Outcome, error) {
	c, repo, t := job.inst.client, job.repo, snap.Thread
	for page := snap.MoreFiles; page.HasNext; {
		files, next, cost, err := c.ThreadFiles(ctx, repo.OwnerLogin, repo.Name, t.Number, page.EndCursor)
		a.spent(job.usage, opThreadFiles, cost)
		if err != nil {
			return "", err
		}
		t.Files = append(t.Files, files...)
		page = next
	}

	entries := snap.Reviews
	if job.deep {
		written, err := listWritten(ctx, job, snap)
		if err != nil {
			return "", err
		}
		entries = written
	}
	entries, err := a.fresh(ctx, entries)
	if err != nil {
		return "", err
	}

	events := make([]store.Event, 0, 1+len(entries))
	events = append(events, store.Event{
		Key:            fmt.Sprintf("%s:thread:%d/%d", job.key, t.RepoID, t.Number),
		Source:         job.source,
		InstallationID: job.inst.ID,
		ObservedAt:     job.observedAt,
		Mutation:       t,
	})
	for i := range entries {
		e := &entries[i]
		events = append(events, store.Event{
			Key:            fmt.Sprintf("%s:entry:%s/%d", job.key, e.Kind, e.ID),
			Source:         job.source,
			InstallationID: job.inst.ID,
			ObservedAt:     job.observedAt,
			Mutation:       &store.EntryUpserted{Entry: *e},
		})
	}
	outcomes, err := a.store.AppendAndApply(ctx, events...)
	if err != nil {
		return "", err
	}
	return outcomes[0], nil
}

// listWritten lists everything written on a thread: its conversation, its
// reviews and the comments on its diff. A listing known to be empty is
// not asked for.
func listWritten(ctx context.Context, job *recording, snap *read.Snapshot) ([]store.Entry, error) {
	c, owner, name := job.inst.client, job.repo.OwnerLogin, job.repo.Name
	repoID, number := snap.Thread.RepoID, snap.Thread.Number
	var out []store.Entry

	if snap.Comments > 0 {
		for page := 1; page != 0; {
			comments, next, err := c.IssueComments(ctx, owner, name, number, page)
			if err != nil {
				return nil, err
			}
			for i := range comments {
				out = append(out, comments[i].Entry(repoID, number))
			}
			page = next
			activity.RecordHeartbeat(ctx)
		}
	}
	if snap.ReviewCount == 0 {
		// A comment on the diff belongs to a review, so there are none
		// of those either.
		return out, nil
	}
	for page := 1; page != 0; {
		reviews, next, err := c.Reviews(ctx, owner, name, number, page)
		if err != nil {
			return nil, err
		}
		for i := range reviews {
			if e, ok := reviews[i].Entry(repoID, number); ok {
				out = append(out, e)
			}
		}
		page = next
		activity.RecordHeartbeat(ctx)
	}
	for page := 1; page != 0; {
		comments, next, err := c.ReviewComments(ctx, owner, name, number, page)
		if err != nil {
			return nil, err
		}
		for i := range comments {
			out = append(out, comments[i].Entry(repoID, number))
		}
		page = next
		activity.RecordHeartbeat(ctx)
	}
	return out, nil
}

// fresh drops the entries the store already holds as they are: same
// edit time and, for a review, same state. Without it every sync of a
// thread would append an event for each of its reviewers.
func (a *Activities) fresh(ctx context.Context, entries []store.Entry) ([]store.Entry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	keys := make([]store.EntryKey, 0, len(entries))
	for i := range entries {
		keys = append(keys, store.EntryKey{Kind: entries[i].Kind, ID: entries[i].ID})
	}
	held, err := a.store.EntryVersions(ctx, keys)
	if err != nil {
		return nil, err
	}
	out := make([]store.Entry, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		v, ok := held[store.EntryKey{Kind: e.Kind, ID: e.ID}]
		if ok && (v.Deleted || (v.UpdatedAt.Equal(e.UpdatedAt) && v.State == e.State)) {
			continue
		}
		out = append(out, *e)
	}
	return out, nil
}
