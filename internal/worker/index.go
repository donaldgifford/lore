package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
)

// IndexWatchEvery is how often the worker checks that the live pair of
// search indexes is there and current.
const IndexWatchEvery = time.Minute

// IndexState is what WatchIndex reads of the store.
type IndexState interface {
	LiveSearchIndex(ctx context.Context) (store.SearchIndex, bool, error)
}

// IndexHolder is what WatchIndex asks of Meilisearch.
type IndexHolder interface {
	Exists(ctx context.Context, uid string) (bool, error)
}

// Reindexer starts the one rebuild; *dispatch.Starter is one.
type Reindexer interface {
	Reindex(ctx context.Context) error
}

// WatchIndex starts a rebuild by itself, at start and then every
// IndexWatchEvery, when there is no live pair (search was just turned
// on), when the live one was built by an older version of the code, or
// when Meilisearch no longer has it (its volume was emptied, or it is a
// new minor version). The old pair, if any, answers meanwhile. Meilisearch
// being unreachable starts nothing: there is nothing to rebuild into. It
// runs until ctx ends, as a role's background task, and is no readiness
// check.
func WatchIndex(ctx context.Context, st IndexState, ix IndexHolder, r Reindexer, log *slog.Logger) error {
	tick := time.NewTicker(IndexWatchEvery)
	defer tick.Stop()
	for {
		reason, err := rebuildReason(ctx, st, ix)
		switch {
		case err != nil:
			log.WarnContext(ctx, "cannot check the search index", "error", err)
		case reason != "":
			if err := r.Reindex(ctx); err != nil {
				log.WarnContext(ctx, "search index rebuild not started", "reason", reason, "error", err)
			} else {
				log.InfoContext(ctx, "search index rebuild started", "reason", reason, "version", search.Version)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// rebuildReason says why the index needs a rebuild, or "" when it does
// not.
func rebuildReason(ctx context.Context, st IndexState, ix IndexHolder) (string, error) {
	live, ok, err := st.LiveSearchIndex(ctx)
	if err != nil {
		return "", err
	}
	switch {
	case !ok:
		return "no live index", nil
	case live.Version < search.Version:
		return "built by an older version", nil
	}
	pair := search.PairNamed(live.Suffix)
	for _, uid := range []string{pair.Threads, pair.Entries} {
		there, err := ix.Exists(ctx, uid)
		if err != nil {
			return "", err
		}
		if !there {
			return "missing from Meilisearch", nil
		}
	}
	return "", nil
}
