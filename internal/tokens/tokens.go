// Package tokens is the one way to a signed-in person's GitHub token
// (ADR-0003).
//
// A Source stores the pair GitHub issued, sealed, and lends out a client
// built on the access token through Do. Do refreshes a token that is
// about to expire, under the row's lock so that a single-use refresh
// token is spent once however many requests and replicas want it, and it
// is where GitHub saying "no" to a token becomes the person being signed
// out: their tokens, sessions and listed repositories are removed and
// the caller gets ErrRevoked.
//
// Nothing else opens a stored token, and no token is logged, returned in
// an error or kept in memory past the call that needed it.
package tokens

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/seal"
	"github.com/donaldgifford/lore/internal/store"
)

// ErrRevoked is returned when a person has no usable authorisation: they
// never signed in, revoked the App, or let the refresh token lapse. They
// have to sign in again.
var ErrRevoked = errors.New("authorisation revoked")

const (
	// refreshBefore is how close to its expiry an access token is
	// replaced.
	refreshBefore = 5 * time.Minute
	// refreshTimeout bounds the call that spends a refresh token. It is
	// shorter than the store's statement timeout, which is how long a
	// second replica waits on the row.
	refreshTimeout = 4 * time.Second
)

// errSpent says the stored pair cannot be used or renewed.
var errSpent = errors.New("stored tokens are spent")

// Store is what a Source keeps tokens in. *store.Accounts implements it.
type Store interface {
	SaveTokens(ctx context.Context, row *store.TokenRow) error
	Tokens(ctx context.Context, userID int64) (store.TokenRow, error)
	LockTokens(ctx context.Context, userID int64, fn func(cur *store.TokenRow) (*store.TokenRow, error)) (store.TokenRow, error)
	Revoke(ctx context.Context, userID int64) error
}

// Refresher exchanges a refresh token for the next pair. *user.OAuth
// implements it.
type Refresher interface {
	Refresh(ctx context.Context, refreshToken string) (*user.Tokens, error)
}

// Options are what a Source needs.
type Options struct {
	Store  Store
	Sealer seal.Sealer
	OAuth  Refresher
	// App names the app block people authorise, and Endpoint is its REST
	// API base URL.
	App      string
	Endpoint string
	// ClientOptions tune the clients Do builds, in tests.
	ClientOptions []github.ClientOption
	Logger        *slog.Logger
	// Metrics may be nil.
	Metrics Metrics
	Now     func() time.Time
}

// Source stores people's tokens and lends out clients built on them.
type Source struct {
	store    Store
	sealer   seal.Sealer
	oauth    Refresher
	app      string
	endpoint string
	opts     []github.ClientOption
	log      *slog.Logger
	metrics  Metrics
	now      func() time.Time
	// refreshes collapses the refreshes of one person in this process,
	// so the row lock only has to arbitrate between replicas.
	refreshes singleflight.Group
}

// New returns a Source.
func New(opts *Options) *Source {
	s := &Source{
		store: opts.Store, sealer: opts.Sealer, oauth: opts.OAuth, app: opts.App, endpoint: opts.Endpoint,
		opts: opts.ClientOptions, log: opts.Logger, metrics: opts.Metrics, now: opts.Now,
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.metrics == nil {
		s.metrics = nopMetrics{}
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// column names a sealed column, for the context a value is sealed to.
type column string

const (
	columnAccess  column = "access_token"
	columnRefresh column = "refresh_token"
)

// sealedTo is the context a person's token is sealed to: a ciphertext
// moved to another row or column does not open.
func sealedTo(userID int64, c column) []byte {
	return []byte("user_tokens/" + strconv.FormatInt(userID, 10) + "/" + string(c))
}

func (s *Source) sealPair(ctx context.Context, userID int64, t *user.Tokens) (access, refresh []byte, err error) {
	if access, err = s.sealer.Seal(ctx, []byte(t.Access), sealedTo(userID, columnAccess)); err != nil {
		return nil, nil, fmt.Errorf("seal access token: %w", err)
	}
	if refresh, err = s.sealer.Seal(ctx, []byte(t.Refresh), sealedTo(userID, columnRefresh)); err != nil {
		return nil, nil, fmt.Errorf("seal refresh token: %w", err)
	}
	return access, refresh, nil
}

// Save stores the pair a person was just issued, in place of any they
// had.
func (s *Source) Save(ctx context.Context, userID int64, login string, t *user.Tokens) error {
	access, refresh, err := s.sealPair(ctx, userID, t)
	if err != nil {
		return err
	}
	return s.store.SaveTokens(ctx, &store.TokenRow{
		UserID: userID, Login: login, App: s.app, Access: access, Refresh: refresh,
		AccessExpiresAt: t.AccessExpiresAt, RefreshExpiresAt: t.RefreshExpiresAt,
	})
}

// Revoke signs a person out everywhere and forgets their tokens.
func (s *Source) Revoke(ctx context.Context, userID int64) error {
	return s.store.Revoke(ctx, userID)
}

// Do calls fn with a client that reads GitHub as the person. The token
// is refreshed first when it is about to expire. If GitHub refuses the
// token, Do finds out whether a newer one has been stored since and
// tries once more with it; a refusal of the current token means the
// person revoked the App, and Do signs them out and returns ErrRevoked.
//
// fn can be called twice, so it has to be safe to repeat.
func (s *Source) Do(ctx context.Context, userID int64, fn func(context.Context, *user.Client) error) error {
	row, err := s.current(ctx, userID)
	if err != nil {
		return err
	}
	err = s.with(ctx, &row, fn)
	if !errors.Is(err, github.ErrUnauthorized) {
		return err
	}
	if row, err = s.refresh(ctx, userID, row.Access); err != nil {
		return err
	}
	err = s.with(ctx, &row, fn)
	if errors.Is(err, github.ErrUnauthorized) {
		return s.signOut(ctx, userID, "github refused a token it had just issued")
	}
	return err
}

// with opens the row's access token and calls fn with a client on it.
func (s *Source) with(ctx context.Context, row *store.TokenRow, fn func(context.Context, *user.Client) error) error {
	access, err := s.sealer.Open(ctx, row.Access, sealedTo(row.UserID, columnAccess))
	if err != nil {
		return fmt.Errorf("open access token of user %d: %w", row.UserID, err)
	}
	client, err := user.New(string(access), s.endpoint, s.opts...)
	if err != nil {
		return err
	}
	return fn(ctx, client)
}

// current returns a person's tokens, refreshed if they were about to
// expire.
func (s *Source) current(ctx context.Context, userID int64) (store.TokenRow, error) {
	row, err := s.store.Tokens(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.TokenRow{}, ErrRevoked
	}
	if err != nil {
		return store.TokenRow{}, err
	}
	if s.fresh(&row) {
		return row, nil
	}
	return s.refresh(ctx, userID, nil)
}

func (s *Source) fresh(row *store.TokenRow) bool {
	return s.now().Add(refreshBefore).Before(row.AccessExpiresAt)
}

// refresh replaces a person's tokens unless another caller already has.
// refused, when not nil, is an access token GitHub answered 401 to: if
// it is still the stored one and has not expired, the person revoked
// the App.
func (s *Source) refresh(ctx context.Context, userID int64, refused []byte) (store.TokenRow, error) {
	key := strconv.FormatInt(userID, 10)
	if refused != nil {
		key += "/refused"
	}
	// The first caller's cancellation must not fail the others, nor
	// abandon a refresh token that is already spent.
	ctx = context.WithoutCancel(ctx)
	v, err, _ := s.refreshes.Do(key, func() (any, error) {
		return s.store.LockTokens(ctx, userID, func(cur *store.TokenRow) (*store.TokenRow, error) {
			return s.renew(ctx, cur, refused)
		})
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.TokenRow{}, ErrRevoked
	case errors.Is(err, errSpent):
		return store.TokenRow{}, s.signOut(ctx, userID, err.Error())
	case err != nil:
		return store.TokenRow{}, err
	}
	row, ok := v.(store.TokenRow)
	if !ok {
		return store.TokenRow{}, errors.New("refresh returned no tokens")
	}
	return row, nil
}

// renew runs with the row locked. It returns nil to keep the row, which
// some other caller renewed, or the next pair. Every call is counted by
// its result.
func (s *Source) renew(ctx context.Context, cur *store.TokenRow, refused []byte) (next *store.TokenRow, err error) {
	defer func() { s.metrics.TokenRefresh(refreshResult(next, err)) }()
	switch {
	case refused != nil && !bytes.Equal(cur.Access, refused):
		// A newer token was stored after the refused one was read.
		return nil, nil //nolint:nilnil // nil is LockTokens' "leave the row"
	case refused != nil && s.fresh(cur):
		return nil, fmt.Errorf("%w: github refused an unexpired token", errSpent)
	case refused == nil && s.fresh(cur):
		return nil, nil //nolint:nilnil // nil is LockTokens' "leave the row"
	case !s.now().Before(cur.RefreshExpiresAt):
		return nil, fmt.Errorf("%w: the refresh token expired", errSpent)
	}
	refresh, err := s.sealer.Open(ctx, cur.Refresh, sealedTo(cur.UserID, columnRefresh))
	if err != nil {
		return nil, fmt.Errorf("open refresh token of user %d: %w", cur.UserID, err)
	}
	callCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	pair, err := s.oauth.Refresh(callCtx, string(refresh))
	if errors.Is(err, user.ErrGrantRefused) {
		return nil, fmt.Errorf("%w: github refused the refresh token", errSpent)
	}
	if err != nil {
		// A timeout or a 5xx says nothing about the token.
		return nil, fmt.Errorf("refresh tokens of user %d: %w", cur.UserID, err)
	}
	// From here the old refresh token is spent: the new pair has to be
	// stored whatever happens to the request that wanted it.
	access, sealedRefresh, err := s.sealPair(ctx, cur.UserID, pair)
	if err != nil {
		return nil, err
	}
	return &store.TokenRow{
		Access: access, Refresh: sealedRefresh,
		AccessExpiresAt: pair.AccessExpiresAt, RefreshExpiresAt: pair.RefreshExpiresAt,
	}, nil
}

// The results a refresh is counted by.
const (
	// RefreshRefreshed: GitHub issued the next pair.
	RefreshRefreshed = "refreshed"
	// RefreshRaced: another caller had already refreshed, and its pair
	// was used. The loser of a race between two processes.
	RefreshRaced = "raced"
	// RefreshSpent: the authorisation is gone and the person was signed
	// out.
	RefreshSpent = "spent"
	// RefreshFailed: GitHub or the sealer could not be reached; nothing
	// about the token is known.
	RefreshFailed = "failed"
)

func refreshResult(next *store.TokenRow, err error) string {
	switch {
	case errors.Is(err, errSpent):
		return RefreshSpent
	case err != nil:
		return RefreshFailed
	case next == nil:
		return RefreshRaced
	}
	return RefreshRefreshed
}

// Metrics is what a Source records. *observability.Metrics implements
// it.
type Metrics interface {
	// TokenRefresh counts a refresh by its result.
	TokenRefresh(result string)
}

type nopMetrics struct{}

func (nopMetrics) TokenRefresh(string) {}

// signOut removes everything of a person's that depended on their
// authorisation and returns ErrRevoked.
func (s *Source) signOut(ctx context.Context, userID int64, why string) error {
	if err := s.store.Revoke(context.WithoutCancel(ctx), userID); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "signed a person out", observability.FieldUserID, userID, "reason", why)
	return ErrRevoked
}
