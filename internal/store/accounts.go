package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store/db"
)

// sessionTouchEvery is how often a session's last_seen_at is written. A
// request inside it leaves the row alone.
const sessionTouchEvery = time.Minute

// Accounts keeps what belongs to a signed-in person: their sealed
// tokens, their sessions, and the repositories GitHub listed for them
// (ADR-0003, ADR-0004). Its pool logs in as lore_api.
type Accounts struct {
	pool *pgxpool.Pool
}

// NewAccounts returns an Accounts on pool.
func NewAccounts(pool *pgxpool.Pool) *Accounts {
	return &Accounts{pool: pool}
}

// UpsertUser records the account that signed in, which may never have
// appeared in an event.
func (a *Accounts) UpsertUser(ctx context.Context, u *User, observedAt time.Time) error {
	err := db.New(a.pool).UpsertSignedInUser(ctx, db.UpsertSignedInUserParams{
		ID: u.ID, Login: u.Login, Name: u.Name, AvatarUrl: u.AvatarURL, Type: u.Type, ObservedAt: observedAt,
	})
	if err != nil {
		return fmt.Errorf("record user %d: %w", u.ID, err)
	}
	return nil
}

// TokenRow is a person's tokens as stored: sealed, with their expiries
// in the clear.
type TokenRow struct {
	UserID int64
	Login  string
	// App names the app block the tokens are for.
	App              string
	Access           []byte
	Refresh          []byte
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
}

func tokenRow(r *db.UserToken) TokenRow {
	return TokenRow{
		UserID: r.UserID, Login: r.Login, App: r.App, Access: r.AccessToken, Refresh: r.RefreshToken,
		AccessExpiresAt: r.AccessExpiresAt, RefreshExpiresAt: r.RefreshExpiresAt,
	}
}

// SaveTokens stores a person's tokens, replacing any they had.
func (a *Accounts) SaveTokens(ctx context.Context, row *TokenRow) error {
	err := db.New(a.pool).UpsertUserTokens(ctx, db.UpsertUserTokensParams{
		UserID: row.UserID, Login: row.Login, App: row.App, AccessToken: row.Access, RefreshToken: row.Refresh,
		AccessExpiresAt: row.AccessExpiresAt, RefreshExpiresAt: row.RefreshExpiresAt,
	})
	if err != nil {
		return fmt.Errorf("store tokens of user %d: %w", row.UserID, err)
	}
	return nil
}

// Tokens returns a person's stored tokens, or ErrNotFound.
func (a *Accounts) Tokens(ctx context.Context, userID int64) (TokenRow, error) {
	row, err := db.New(a.pool).GetUserTokens(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenRow{}, ErrNotFound
	}
	if err != nil {
		return TokenRow{}, fmt.Errorf("read tokens of user %d: %w", userID, err)
	}
	return tokenRow(&row), nil
}

// LockTokens runs fn holding the lock on a person's token row, so that
// one caller at a time, across every replica, decides what to do with a
// single-use refresh token. fn is handed the row as it is once the lock
// is held, which may be what another caller just wrote. It returns the
// row to store in its place, nil to leave it, or an error to leave it
// and fail. LockTokens returns the row that stands afterwards, or
// ErrNotFound when the person has no tokens.
//
// The write and the commit do not stop for a cancelled ctx: by then fn
// may have spent the refresh token, and its answer must not be lost.
func (a *Accounts) LockTokens(
	ctx context.Context, userID int64, fn func(cur *TokenRow) (next *TokenRow, err error),
) (row TokenRow, err error) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return TokenRow{}, fmt.Errorf("lock tokens of user %d: %w", userID, err)
	}
	keep := context.WithoutCancel(ctx)
	defer func() {
		if err != nil {
			_ = tx.Rollback(keep) //nolint:errcheck // the first error is the one to report
		}
	}()
	q := db.New(tx)
	cur, err := q.LockUserTokens(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenRow{}, ErrNotFound
	}
	if err != nil {
		return TokenRow{}, fmt.Errorf("lock tokens of user %d: %w", userID, err)
	}
	row = tokenRow(&cur)
	next, err := fn(&row)
	if err != nil {
		return TokenRow{}, err
	}
	if next != nil {
		err = q.UpdateUserTokens(keep, db.UpdateUserTokensParams{
			UserID: userID, AccessToken: next.Access, RefreshToken: next.Refresh,
			AccessExpiresAt: next.AccessExpiresAt, RefreshExpiresAt: next.RefreshExpiresAt,
		})
		if err != nil {
			return TokenRow{}, fmt.Errorf("store tokens of user %d: %w", userID, err)
		}
		row.Access, row.Refresh = next.Access, next.Refresh
		row.AccessExpiresAt, row.RefreshExpiresAt = next.AccessExpiresAt, next.RefreshExpiresAt
	}
	if err = tx.Commit(keep); err != nil {
		return TokenRow{}, fmt.Errorf("store tokens of user %d: %w", userID, err)
	}
	return row, nil
}

// Revoke removes a person's tokens, sessions and listed repositories:
// they are signed out everywhere and see nothing private until they
// authorise again.
func (a *Accounts) Revoke(ctx context.Context, userID int64) error {
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		return revoke(ctx, db.New(tx), []int64{userID}, "")
	})
	if err != nil {
		return fmt.Errorf("revoke user %d: %w", userID, err)
	}
	return nil
}

// RevokeLogin is Revoke for an operator, who knows a person by their
// login: it signs out everyone recorded under it and returns how many
// people that was. Zero means lore has never seen the login.
func (a *Accounts) RevokeLogin(ctx context.Context, login string) (int, error) {
	var found int
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		ids, err := q.ListUserIDsByLogin(ctx, login)
		if err != nil {
			return err
		}
		found = len(ids)
		if found == 0 {
			return nil
		}
		return revoke(ctx, q, ids, "")
	})
	if err != nil {
		return 0, fmt.Errorf("revoke %s: %w", login, err)
	}
	return found, nil
}

// revoke removes the tokens of users for app (any App when it is empty)
// and, for each person whose tokens went, their sessions and listed
// repositories.
func revoke(ctx context.Context, q *db.Queries, users []int64, app string) error {
	gone, err := q.DeleteUserTokens(ctx, db.DeleteUserTokensParams{UserIds: users, App: app})
	if err != nil {
		return err
	}
	if app == "" {
		// A person whose tokens were already gone is signed out too.
		gone = users
	}
	if len(gone) == 0 {
		return nil
	}
	if err := q.DeleteUserSessions(ctx, gone); err != nil {
		return err
	}
	if err := q.DeleteUserRepoAccess(ctx, gone); err != nil {
		return err
	}
	return q.MarkAccessStale(ctx, gone)
}

// Session is a signed-in browser session and whose it is.
type Session struct {
	UserID    int64
	Login     string
	Name      string
	AvatarURL string
	ExpiresAt time.Time
}

// CreateSession records a session by the hash of its id.
func (a *Accounts) CreateSession(ctx context.Context, idHash []byte, userID int64, now, expiresAt time.Time, userAgent string) error {
	err := db.New(a.pool).InsertSession(ctx, db.InsertSessionParams{
		IDHash: idHash, UserID: userID, Now: now, ExpiresAt: expiresAt, UserAgent: userAgent,
	})
	if err != nil {
		return fmt.Errorf("create session for user %d: %w", userID, err)
	}
	return nil
}

// Session returns the unexpired session with this id hash, or
// ErrNotFound. It notes that the session was seen, at most once a
// minute.
func (a *Accounts) Session(ctx context.Context, idHash []byte, now time.Time) (Session, error) {
	q := db.New(a.pool)
	row, err := q.GetSession(ctx, db.GetSessionParams{IDHash: idHash, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("read session: %w", err)
	}
	if now.Sub(row.LastSeenAt) >= sessionTouchEvery {
		if err := q.TouchSession(ctx, db.TouchSessionParams{IDHash: idHash, Now: now}); err != nil {
			return Session{}, fmt.Errorf("touch session: %w", err)
		}
	}
	return Session{UserID: row.UserID, Login: row.Login, Name: row.Name, AvatarURL: row.AvatarUrl, ExpiresAt: row.ExpiresAt}, nil
}

// DeleteSession removes a session. One that does not exist is not an
// error.
func (a *Accounts) DeleteSession(ctx context.Context, idHash []byte) error {
	if err := db.New(a.pool).DeleteSession(ctx, idHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// AccessState says how current a person's listed repositories are.
type AccessState struct {
	// Known is false for a person whose repositories were never listed.
	Known       bool
	RefreshedAt time.Time
	// Stale is set when something on GitHub changed who can see what.
	Stale bool
}

// Access returns how current a person's listed repositories are.
func (a *Accounts) Access(ctx context.Context, userID int64) (AccessState, error) {
	row, err := db.New(a.pool).GetUserAccess(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccessState{}, nil
	}
	if err != nil {
		return AccessState{}, fmt.Errorf("read access of user %d: %w", userID, err)
	}
	return AccessState{Known: true, RefreshedAt: row.RefreshedAt, Stale: row.Stale}, nil
}

// BeginAccessRefresh is the first step of a refresh that has to happen
// before the person's rows are used again: it clears the stale mark and
// distrusts the rows until ReplaceAccess. A mark set after this is one
// the refresh may not have seen, and it stands.
func (a *Accounts) BeginAccessRefresh(ctx context.Context, userID int64) error {
	if err := db.New(a.pool).BeginAccessRefresh(ctx, userID); err != nil {
		return fmt.Errorf("begin access refresh of user %d: %w", userID, err)
	}
	return nil
}

// RepoAccess is one repository GitHub listed for a person and what it
// said they may do there.
type RepoAccess struct {
	RepoID   int64
	Pull     bool
	Triage   bool
	Push     bool
	Maintain bool
	Admin    bool
}

// ReplaceAccess stores what GitHub listed for a person, read at
// startedAt, in place of what was stored. It returns ErrNotFound, and
// stores nothing, when the person's tokens were removed in the meantime:
// a listing must not outlive the authorisation it was read with.
func (a *Accounts) ReplaceAccess(ctx context.Context, userID int64, startedAt time.Time, repos []RepoAccess) error {
	p := db.InsertUserRepoAccessParams{UserID: userID}
	for i := range repos {
		r := &repos[i]
		p.RepoIds = append(p.RepoIds, r.RepoID)
		p.CanPull = append(p.CanPull, r.Pull)
		p.CanTriage = append(p.CanTriage, r.Triage)
		p.CanPush = append(p.CanPush, r.Push)
		p.CanMaintain = append(p.CanMaintain, r.Maintain)
		p.CanAdmin = append(p.CanAdmin, r.Admin)
	}
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if _, err := q.HoldUserTokens(ctx, userID); err != nil {
			return err
		}
		if err := q.DeleteUserRepoAccess(ctx, []int64{userID}); err != nil {
			return err
		}
		if err := q.InsertUserRepoAccess(ctx, p); err != nil {
			return err
		}
		return q.FinishAccessRefresh(ctx, db.FinishAccessRefreshParams{UserID: userID, RefreshedAt: startedAt})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store access of user %d: %w", userID, err)
	}
	return nil
}

// AccessEffect is what a webhook delivery does to what people may see.
// It is applied with the delivery, once, and never replayed: none of it
// is derived from the log.
type AccessEffect struct {
	// Revoke lists people who revoked the App: their tokens for the
	// delivery's App, their sessions and their listed repositories go.
	Revoke []int64
	// StaleUsers are people whose listing has to be read again, and
	// StaleRepos repositories whose holders' listings have to be.
	StaleUsers []int64
	StaleRepos []int64
	// StaleAll marks everyone: someone gained access and GitHub does not
	// say who.
	StaleAll bool
}

// IsZero reports whether the effect does nothing.
func (e *AccessEffect) IsZero() bool {
	return len(e.Revoke) == 0 && len(e.StaleUsers) == 0 && len(e.StaleRepos) == 0 && !e.StaleAll
}

// applyAccess applies a delivery's effect in the delivery's transaction.
func applyAccess(ctx context.Context, q *db.Queries, app string, e *AccessEffect) error {
	if len(e.Revoke) > 0 {
		if app == "" {
			return fmt.Errorf("%w: a revocation names no app", ErrInvalidEvent)
		}
		if err := revoke(ctx, q, e.Revoke, app); err != nil {
			return fmt.Errorf("revoke users: %w", err)
		}
	}
	if e.StaleAll {
		if err := q.MarkAllAccessStale(ctx); err != nil {
			return fmt.Errorf("mark access stale: %w", err)
		}
		return nil
	}
	if len(e.StaleUsers) > 0 {
		if err := q.MarkAccessStale(ctx, e.StaleUsers); err != nil {
			return fmt.Errorf("mark access stale: %w", err)
		}
	}
	if len(e.StaleRepos) > 0 {
		if err := q.MarkRepoHoldersStale(ctx, e.StaleRepos); err != nil {
			return fmt.Errorf("mark access stale: %w", err)
		}
	}
	return nil
}

// DeleteExpiredSessions removes the sessions that ended before a time
// and returns how many there were.
func (w *Writer) DeleteExpiredSessions(ctx context.Context, before time.Time) (int64, error) {
	n, err := db.New(w.pool).DeleteExpiredSessions(ctx, before)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}
