package activities

import (
	"context"
	"fmt"
	"time"

	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

// doneOutboxAge is how long a handed-on outbox row is kept, for anyone
// asking what happened to it.
const doneOutboxAge = 24 * time.Hour

// Maintain is the store's housekeeping. It applies lore.hcl's retention
// block: event payloads that something newer replaced, and deliveries,
// older than their limits are removed. It clears the outbox of rows
// handed on long ago. And it removes the threads of every repository
// that has been out of scope for sync.grace_period.
func (a *Activities) Maintain(ctx context.Context) (*workflows.Maintained, error) {
	now := a.now()
	out := new(workflows.Maintained)
	var err error
	if d := a.cfg.Retention.EventPayloads; d > 0 {
		if out.TrimmedEvents, err = a.store.TrimEvents(ctx, now.Add(-d)); err != nil {
			return nil, err
		}
	}
	if d := a.cfg.Retention.Deliveries; d > 0 {
		if out.DeletedDeliveries, err = a.store.DeleteDeliveries(ctx, now.Add(-d)); err != nil {
			return nil, err
		}
	}
	if out.DeletedOutbox, err = a.store.DeleteDoneOutbox(ctx, now.Add(-doneOutboxAge)); err != nil {
		return nil, err
	}

	if out.DeletedSessions, err = a.store.DeleteExpiredSessions(ctx, now); err != nil {
		return nil, err
	}

	repos, err := a.store.ReposToPurge(ctx, now.Add(-a.cfg.Sync.GracePeriod))
	if err != nil {
		return nil, err
	}
	for _, id := range repos {
		outcomes, err := a.store.AppendAndApply(ctx, store.Event{
			Key:        fmt.Sprintf("purge:%d:%d", id, now.Unix()),
			Source:     store.SourceSync,
			ObservedAt: now,
			Mutation:   &store.RepoPurged{ID: id},
		})
		if err != nil {
			return nil, err
		}
		if outcomes[0] == store.OutcomeApplied {
			out.PurgedRepos++
			a.log.InfoContext(ctx, "removed the threads of a repository out of scope", observability.FieldRepoID, id)
		}
	}
	return out, nil
}
