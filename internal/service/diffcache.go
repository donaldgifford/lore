package service

import (
	"sync"
	"time"
)

const (
	// DiffCacheTTL is how long a fetched diff is served from memory.
	DiffCacheTTL = 5 * time.Minute
	// diffCacheBytes is the most patch text the cache holds. Past it the
	// oldest diffs go first.
	diffCacheBytes = 64 << 20
)

// diffKey names a diff: a repository and the two commits it is between.
// A pull request whose head or base moves has a new key.
type diffKey struct {
	repoID  int64
	baseSHA string
	headSHA string
}

type diffEntry struct {
	diff    *Diff
	expires time.Time
}

// diffCache keeps diffs in memory for a few minutes, and nowhere else
// (ADR-0008). It knows nothing of who may read what: Review.Diff checks
// that before it looks here.
type diffCache struct {
	mu      sync.Mutex
	entries map[diffKey]diffEntry
	bytes   int
}

func newDiffCache() *diffCache {
	return &diffCache{entries: make(map[diffKey]diffEntry)}
}

func (c *diffCache) get(k diffKey, now time.Time) (*Diff, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok {
		return nil, false
	}
	if !now.Before(e.expires) {
		c.dropLocked(k)
		return nil, false
	}
	return e.diff, true
}

func (c *diffCache) put(k diffKey, d *Diff, now time.Time) {
	if len(d.Patch) > diffCacheBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropLocked(k)
	for key, e := range c.entries {
		if !now.Before(e.expires) {
			c.dropLocked(key)
		}
	}
	for c.bytes+len(d.Patch) > diffCacheBytes {
		c.dropLocked(c.oldestLocked())
	}
	c.entries[k] = diffEntry{diff: d, expires: now.Add(DiffCacheTTL)}
	c.bytes += len(d.Patch)
}

func (c *diffCache) dropLocked(k diffKey) {
	if e, ok := c.entries[k]; ok {
		c.bytes -= len(e.diff.Patch)
		delete(c.entries, k)
	}
}

// oldestLocked is the entry that expires first. The cache is not empty.
func (c *diffCache) oldestLocked() diffKey {
	var (
		oldest diffKey
		at     time.Time
	)
	for k, e := range c.entries {
		if at.IsZero() || e.expires.Before(at) {
			oldest, at = k, e.expires
		}
	}
	return oldest
}
