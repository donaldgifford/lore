// Package auth is who a request is from (ADR-0003).
//
// A person signs in by authorising the GitHub App. Service finishes that
// flow: it exchanges the code the browser came back with, asks GitHub who
// the token belongs to, checks the sign-in list, and only then stores
// anything and starts a session. A session is an opaque id the BFF keeps
// in its sealed cookie and sends with each request; the store holds its
// hash, so a copy of the database holds nothing a browser could present.
//
// Resolve turns a session id into a Principal, which is all the API
// knows about its caller: a login, whether they are an admin, and the
// repositories they may see (ADR-0004).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
	"github.com/donaldgifford/lore/internal/visibility"
)

// Errors a caller can tell apart.
var (
	// ErrBadCode: GitHub would not exchange the code. The sign-in has to
	// start again.
	ErrBadCode = errors.New("sign-in code refused")
	// ErrNotAllowed: the person is not on the sign-in list. Nothing of
	// theirs was stored.
	ErrNotAllowed = visibility.ErrNotAdmitted
	// ErrNoSession: the session id is malformed, unknown or expired.
	ErrNoSession = errors.New("no such session")
)

// SessionPrefix starts every session id, so one is recognisable in a
// log scrubber or a secret scanner.
const SessionPrefix = "lore_sess_"

// sessionIDRE is what a session id looks like: the prefix and 32 random
// bytes in unpadded URL-safe base64.
var sessionIDRE = regexp.MustCompile(`^lore_sess_[A-Za-z0-9_-]{43}$`)

// Principal is whoever a request is from. A person is the only kind
// today; DESIGN-0003 adds agents.
type Principal interface {
	// Login names the principal, for display and the audit log.
	Login() string
	// Admin reports whether the admin operations are open to it.
	Admin() bool
	// UserID is the GitHub user the principal is or acts for, and false
	// for one that is nobody's: a service has no inbox of its own.
	UserID() (int64, bool)
	// AllowedRepos is the repositories it may see. Every read of thread
	// data takes this set. It returns tokens.ErrRevoked when the
	// principal's authorisation is gone.
	AllowedRepos(ctx context.Context) (store.RepoSet, error)
}

// Person is a signed-in person.
type Person struct {
	ID        int64
	Name      string
	AvatarURL string

	login   string
	admin   bool
	allowed func(ctx context.Context) (store.RepoSet, error)
}

var _ Principal = (*Person)(nil)

// NewAdmin is an admin who sees nothing through AllowedRepos, for a
// caller that knows who is asking some other way than a session: a test.
func NewAdmin(id int64, login string) *Person {
	return &Person{ID: id, login: login, admin: true, allowed: func(context.Context) (store.RepoSet, error) { return store.RepoSet{}, nil }}
}

// Login implements Principal.
func (p *Person) Login() string { return p.login }

// Admin implements Principal.
func (p *Person) Admin() bool { return p.admin }

// UserID implements Principal.
func (p *Person) UserID() (int64, bool) { return p.ID, true }

// AllowedRepos implements Principal. The set is resolved once for a
// request, the first time something asks for it.
func (p *Person) AllowedRepos(ctx context.Context) (store.RepoSet, error) { return p.allowed(ctx) }

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the principal the request is from.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Gate is the sign-in list (signin in lore.hcl).
type Gate struct {
	cfg *config.Config
}

// NewGate returns the Gate cfg describes.
func NewGate(cfg *config.Config) *Gate { return &Gate{cfg: cfg} }

// Admit returns nil for a person who may sign in: an admin, a listed
// login, or an active member of a listed organisation. login is the one
// GitHub reported for gh's token, never one a request supplied. Anyone
// else is ErrNotAllowed; a failure to ask GitHub is an error too, so the
// gate fails closed.
func (g *Gate) Admit(ctx context.Context, login string, gh *user.Client) error {
	if g.cfg.MayAlwaysSignIn(login) {
		return nil
	}
	for _, org := range g.cfg.SignIn.Orgs {
		member, err := gh.MemberOf(ctx, org)
		if err != nil {
			return fmt.Errorf("check membership of %s: %w", org, err)
		}
		if member {
			return nil
		}
	}
	return ErrNotAllowed
}

// Recheck asks GitHub who gh's token belongs to and whether they may
// still sign in. It is what a visibility refresh runs, so someone taken
// off the list is signed out within visibility.max_age.
func (g *Gate) Recheck(ctx context.Context, gh *user.Client) error {
	me, err := gh.User(ctx)
	if err != nil {
		return err
	}
	return g.Admit(ctx, me.Login, gh)
}

// Exchanger turns a code into tokens. *user.OAuth implements it.
type Exchanger interface {
	Exchange(ctx context.Context, code, verifier, redirectURI string) (*user.Tokens, error)
}

// Accounts is the part of the store a Service uses. *store.Accounts
// implements it.
type Accounts interface {
	UpsertUser(ctx context.Context, u *store.User, observedAt time.Time) error
	CreateSession(ctx context.Context, idHash []byte, userID int64, now, expiresAt time.Time, userAgent string) error
	Session(ctx context.Context, idHash []byte, now time.Time) (store.Session, error)
	DeleteSession(ctx context.Context, idHash []byte) error
}

// TokenStore keeps the tokens a sign-in was issued. *tokens.Source
// implements it.
type TokenStore interface {
	Save(ctx context.Context, userID int64, login string, t *user.Tokens) error
}

// Visibility resolves what a person may see. *visibility.Cache
// implements it.
type Visibility interface {
	AllowedRepos(ctx context.Context, userID int64) (store.RepoSet, error)
}

// Options are what a Service needs.
type Options struct {
	Config     *config.Config
	OAuth      Exchanger
	Accounts   Accounts
	Tokens     TokenStore
	Visibility Visibility
	// Endpoint is the REST API base URL of the App people authorise.
	Endpoint string
	// ClientOptions tune the client a sign-in reads GitHub with, in
	// tests.
	ClientOptions []github.ClientOption
	Logger        *slog.Logger
	Now           func() time.Time
}

// Service signs people in and out and resolves their sessions.
type Service struct {
	cfg        *config.Config
	gate       *Gate
	oauth      Exchanger
	accounts   Accounts
	tokens     TokenStore
	visibility Visibility
	endpoint   string
	opts       []github.ClientOption
	log        *slog.Logger
	now        func() time.Time
}

// New returns a Service.
func New(opts *Options) *Service {
	s := &Service{
		cfg: opts.Config, gate: NewGate(opts.Config), oauth: opts.OAuth, accounts: opts.Accounts,
		tokens: opts.Tokens, visibility: opts.Visibility, endpoint: opts.Endpoint, opts: opts.ClientOptions,
		log: opts.Logger, now: opts.Now,
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// SignIn is what the browser's half of the flow came back with.
type SignIn struct {
	Code        string
	Verifier    string
	RedirectURI string
	UserAgent   string
}

// Session is a session that was just started. ID is the only copy of the
// session id there will ever be: the store keeps its hash.
type Session struct {
	ID        string
	ExpiresAt time.Time
	Person    *Person
}

// SignIn finishes a sign-in. In order: exchange the code, ask GitHub who
// the token belongs to, check the sign-in list, and only then record the
// person, store their tokens and start a session. Someone who is not on
// the list leaves nothing behind.
func (s *Service) SignIn(ctx context.Context, in *SignIn) (*Session, error) {
	issued, err := s.oauth.Exchange(ctx, in.Code, in.Verifier, in.RedirectURI)
	if errors.Is(err, user.ErrGrantRefused) {
		return nil, ErrBadCode
	}
	if err != nil {
		return nil, fmt.Errorf("exchange sign-in code: %w", err)
	}
	gh, err := user.New(issued.Access, s.endpoint, s.opts...)
	if err != nil {
		return nil, err
	}
	me, err := gh.User(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the signed-in user: %w", err)
	}
	if err := s.gate.Admit(ctx, me.Login, gh); err != nil {
		if errors.Is(err, ErrNotAllowed) {
			s.log.InfoContext(ctx, "sign-in refused", observability.FieldUserID, me.ID)
		}
		return nil, err
	}

	now := s.now()
	account := me.Store()
	if err := s.accounts.UpsertUser(ctx, account, now); err != nil {
		return nil, err
	}
	if err := s.tokens.Save(ctx, me.ID, me.Login, issued); err != nil {
		return nil, err
	}
	// The id is made here, after the exchange, and never taken from a
	// request: a session cannot be fixed in advance.
	var raw [32]byte
	// crypto/rand.Read never fails.
	_, _ = rand.Read(raw[:])
	id := SessionPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	expires := now.Add(s.cfg.SignIn.SessionTTL)
	if err := s.accounts.CreateSession(ctx, hashID(id), me.ID, now, expires, in.UserAgent); err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, "signed in", observability.FieldUserID, me.ID)
	return &Session{
		ID: id, ExpiresAt: expires,
		Person: s.person(&store.Session{UserID: me.ID, Login: me.Login, Name: me.Name, AvatarURL: me.AvatarURL}),
	}, nil
}

func hashID(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}

// Resolve returns the person a session id belongs to, or ErrNoSession.
// The id is checked for shape before the store is asked.
func (s *Service) Resolve(ctx context.Context, sessionID string) (*Person, error) {
	if !sessionIDRE.MatchString(sessionID) {
		return nil, ErrNoSession
	}
	sess, err := s.accounts.Session(ctx, hashID(sessionID), s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	return s.person(&sess), nil
}

// SignOut ends a session. An id that names none is not an error.
func (s *Service) SignOut(ctx context.Context, sessionID string) error {
	if !sessionIDRE.MatchString(sessionID) {
		return nil
	}
	return s.accounts.DeleteSession(ctx, hashID(sessionID))
}

func (s *Service) person(sess *store.Session) *Person {
	id := sess.UserID
	// Resolved at most once for a request, and only if something asks:
	// who the caller is does not depend on GitHub being reachable.
	var (
		once sync.Once
		set  store.RepoSet
		err  error
	)
	return &Person{
		ID: id, Name: sess.Name, AvatarURL: sess.AvatarURL,
		login: sess.Login, admin: s.cfg.IsAdmin(sess.Login),
		allowed: func(ctx context.Context) (store.RepoSet, error) {
			once.Do(func() { set, err = s.visibility.AllowedRepos(ctx, id) })
			return set, err
		},
	}
}

// Revoked reports whether err says the caller's authorisation is gone,
// so the request should answer as one with no session.
func Revoked(err error) bool { return errors.Is(err, tokens.ErrRevoked) }
