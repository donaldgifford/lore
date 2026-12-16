package activities

import (
	"context"
	"fmt"
	"time"

	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/search"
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
	if out.DeletedIndexes, err = a.deleteStaleIndexes(ctx, now); err != nil {
		return nil, err
	}
	return out, nil
}

// retiredIndexAge is how long a replaced pair of indexes is kept, so that
// going back to it is a one-row change for that long.
const retiredIndexAge = time.Hour

// deleteStaleIndexes deletes the Meilisearch indexes of the pairs that
// were replaced more than retiredIndexAge ago, and of builds that never
// went live, and then forgets them.
func (a *Activities) deleteStaleIndexes(ctx context.Context, now time.Time) (int, error) {
	if a.search == nil {
		return 0, nil
	}
	stale, err := a.store.StaleSearchIndexes(ctx, now.Add(-retiredIndexAge))
	if err != nil {
		return 0, err
	}
	for _, suffix := range stale {
		pair := search.PairNamed(suffix)
		for _, uid := range []string{pair.Threads, pair.Entries} {
			if err := a.search.DeleteIndex(ctx, uid); err != nil {
				return 0, err
			}
		}
		if err := a.store.DeleteSearchIndex(ctx, suffix); err != nil {
			return 0, err
		}
		a.log.InfoContext(ctx, "deleted a replaced search index", "suffix", suffix)
	}
	return len(stale), nil
}
