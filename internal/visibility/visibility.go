// Package visibility decides which repositories a signed-in person may
// see (ADR-0004).
//
// The answer is GitHub's: the repositories it lists for the person's own
// token, intersected with the ones lore has in scope, plus every in-scope
// public repository. Reading that listing takes several requests, so a
// Cache keeps it in the store. It is used for up to visibility.max_age,
// refreshed in the background once it is half that old, and read again
// before it is used when an event marked it stale.
package visibility

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
)

// refreshTimeout bounds a refresh nobody is waiting for.
const refreshTimeout = time.Minute

// Store is where a Cache keeps listings. *store.Accounts implements it.
type Store interface {
	Access(ctx context.Context, userID int64) (store.AccessState, error)
	BeginAccessRefresh(ctx context.Context, userID int64) error
	ReplaceAccess(ctx context.Context, userID int64, startedAt time.Time, repos []store.RepoAccess) error
}

// Sets reads the set a listing amounts to. *store.Reader implements it.
type Sets interface {
	RepoSet(ctx context.Context, userID int64, freshAfter time.Time) (store.RepoSet, error)
}

// Tokens lends out a person's GitHub client. *tokens.Source implements
// it.
type Tokens interface {
	Do(ctx context.Context, userID int64, fn func(context.Context, *user.Client) error) error
	Revoke(ctx context.Context, userID int64) error
}

// Metrics is what a Cache records. *observability.Metrics implements it.
type Metrics interface {
	// VisibilityLookup counts a lookup: LookupFresh, LookupBackground or
	// LookupBlocking.
	VisibilityLookup(result string)
	// VisibilityRefresh records a read of a listing: its mode
	// (ModeBlocking or ModeBackground), its outcome (OutcomeOK,
	// OutcomeFailed or OutcomeRevoked) and how long it took.
	VisibilityRefresh(mode, outcome string, d time.Duration)
}

// The label values a Cache records.
const (
	LookupFresh      = "fresh"
	LookupBackground = "background"
	LookupBlocking   = "blocking"
	ModeBlocking     = "blocking"
	ModeBackground   = "background"
	OutcomeOK        = "ok"
	OutcomeFailed    = "failed"
	OutcomeRevoked   = "revoked"
)

type nopMetrics struct{}

func (nopMetrics) VisibilityLookup(string)                         {}
func (nopMetrics) VisibilityRefresh(string, string, time.Duration) {}

// ErrNotAdmitted is what an Admit function returns for a person who may
// no longer sign in.
var ErrNotAdmitted = errors.New("not allowed to sign in")

// Options are what a Cache needs.
type Options struct {
	Store  Store
	Sets   Sets
	Tokens Tokens
	// MaxAge is how long a listing is used.
	MaxAge time.Duration
	// Admit, when set, is asked at every refresh whether the person may
	// still sign in. ErrNotAdmitted signs them out.
	Admit  func(ctx context.Context, c *user.Client) error
	Logger *slog.Logger
	// Metrics may be nil.
	Metrics Metrics
	Now     func() time.Time
}

// Cache keeps each person's listing current.
type Cache struct {
	store   Store
	sets    Sets
	tokens  Tokens
	maxAge  time.Duration
	admit   func(ctx context.Context, c *user.Client) error
	log     *slog.Logger
	metrics Metrics
	now     func() time.Time

	flights singleflight.Group
	// background counts the refreshes nobody is waiting for, so Close
	// can.
	background sync.WaitGroup
}

// New returns a Cache.
func New(opts *Options) *Cache {
	c := &Cache{
		store: opts.Store, sets: opts.Sets, tokens: opts.Tokens, maxAge: opts.MaxAge,
		admit: opts.Admit, log: opts.Logger, metrics: opts.Metrics, now: opts.Now,
	}
	if c.metrics == nil {
		c.metrics = nopMetrics{}
	}
	if c.log == nil {
		c.log = slog.Default()
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Close waits for the refreshes running in the background.
func (c *Cache) Close() { c.background.Wait() }

// AllowedRepos returns the repositories a person may see, reading their
// listing from GitHub first when the stored one cannot be used. It
// returns tokens.ErrRevoked for a person whose authorisation is gone.
func (c *Cache) AllowedRepos(ctx context.Context, userID int64) (store.RepoSet, error) {
	if err := c.Ensure(ctx, userID); err != nil {
		return store.RepoSet{}, err
	}
	return c.sets.RepoSet(ctx, userID, c.now().Add(-c.maxAge))
}

// Ensure makes a person's stored listing usable: it returns at once for
// one that is young, starts a refresh in the background for one past
// half its age, and waits for a refresh when the listing is missing, too
// old or marked stale.
func (c *Cache) Ensure(ctx context.Context, userID int64) error {
	st, err := c.store.Access(ctx, userID)
	if err != nil {
		return err
	}
	age := c.now().Sub(st.RefreshedAt)
	switch {
	case !st.Known || st.Stale || age >= c.maxAge:
		c.metrics.VisibilityLookup(LookupBlocking)
		return c.refresh(ctx, userID, true)
	case age >= c.maxAge/2:
		c.metrics.VisibilityLookup(LookupBackground)
		c.background.Go(func() {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
			defer cancel()
			if err := c.refresh(bg, userID, false); err != nil && !errors.Is(err, tokens.ErrRevoked) {
				c.log.WarnContext(bg, "background visibility refresh failed", observability.FieldUserID, userID, observability.FieldError, err)
			}
		})
	default:
		c.metrics.VisibilityLookup(LookupFresh)
	}
	return nil
}

// refresh reads a person's listing from GitHub and stores it. forced is
// a refresh the stored rows may not be used without.
func (c *Cache) refresh(ctx context.Context, userID int64, forced bool) error {
	key := strconv.FormatInt(userID, 10)
	if forced {
		key += "/forced"
	}
	_, err, _ := c.flights.Do(key, func() (any, error) {
		start := c.now()
		err := c.read(context.WithoutCancel(ctx), userID, forced)
		mode, outcome := ModeBackground, OutcomeOK
		if forced {
			mode = ModeBlocking
		}
		switch {
		case errors.Is(err, tokens.ErrRevoked):
			outcome = OutcomeRevoked
		case err != nil:
			outcome = OutcomeFailed
		}
		c.metrics.VisibilityRefresh(mode, outcome, c.now().Sub(start))
		return nil, err
	})
	return err
}

func (c *Cache) read(ctx context.Context, userID int64, forced bool) error {
	if forced {
		// Before GitHub is asked: a mark set from here on is about
		// something this read may have missed.
		if err := c.store.BeginAccessRefresh(ctx, userID); err != nil {
			return err
		}
	}
	started := c.now()
	var repos []store.RepoAccess
	err := c.tokens.Do(ctx, userID, func(ctx context.Context, gh *user.Client) error {
		var err error
		repos, err = c.list(ctx, gh)
		return err
	})
	if errors.Is(err, ErrNotAdmitted) {
		if err := c.tokens.Revoke(ctx, userID); err != nil {
			return err
		}
		c.log.InfoContext(ctx, "signed a person out", observability.FieldUserID, userID, "reason", "no longer on the sign-in list")
		return tokens.ErrRevoked
	}
	if err != nil {
		return fmt.Errorf("list repositories of user %d: %w", userID, err)
	}
	err = c.store.ReplaceAccess(ctx, userID, started, repos)
	if errors.Is(err, store.ErrNotFound) {
		// The authorisation was revoked while GitHub was being read.
		return tokens.ErrRevoked
	}
	return err
}

// list reads everything GitHub lists for the person.
func (c *Cache) list(ctx context.Context, gh *user.Client) ([]store.RepoAccess, error) {
	if c.admit != nil {
		if err := c.admit(ctx, gh); err != nil {
			return nil, err
		}
	}
	installations, err := gh.Installations(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.RepoAccess
	seen := make(map[int64]bool)
	for _, id := range installations {
		repos, err := gh.Repositories(ctx, id)
		if err != nil {
			return nil, err
		}
		for i := range repos {
			r := &repos[i]
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			p := r.Permissions
			out = append(out, store.RepoAccess{
				RepoID: r.ID, Pull: p.Pull, Triage: p.Triage, Push: p.Push, Maintain: p.Maintain, Admin: p.Admin,
			})
		}
	}
	return out, nil
}
