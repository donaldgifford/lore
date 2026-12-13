package act_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/act"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/seal"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
	"github.com/donaldgifford/lore/test/fakegithub"
)

const (
	module    = "github.com/donaldgifford/lore/"
	sessionID = "lore_sess_0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"
	aliceID   = 1
)

// rows is a token store in memory.
type rows struct {
	mu   sync.Mutex
	rows map[int64]store.TokenRow
}

func (r *rows) SaveTokens(_ context.Context, row *store.TokenRow) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows[row.UserID] = *row
	return nil
}

func (r *rows) Tokens(_ context.Context, userID int64) (store.TokenRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[userID]
	if !ok {
		return store.TokenRow{}, store.ErrNotFound
	}
	return row, nil
}

func (r *rows) LockTokens(
	ctx context.Context, userID int64, fn func(*store.TokenRow) (*store.TokenRow, error),
) (store.TokenRow, error) {
	cur, err := r.Tokens(ctx, userID)
	if err != nil {
		return store.TokenRow{}, err
	}
	next, err := fn(&cur)
	if err != nil || next == nil {
		return cur, err
	}
	return *next, r.SaveTokens(ctx, next)
}

func (r *rows) Revoke(_ context.Context, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.rows, userID)
	return nil
}

// sessions answers every session id as alice's.
type sessions struct{ auth.Accounts }

func (sessions) Session(context.Context, []byte, time.Time) (store.Session, error) {
	return store.Session{UserID: aliceID, Login: "alice"}, nil
}

// world is a fake GitHub where alice can read acme/api, a Source that
// holds nothing yet, and alice as sign-in resolves her.
type world struct {
	fake  *fakegithub.Server
	oauth *user.OAuth
	src   *tokens.Source
	alice *auth.Person
}

func newWorld(t *testing.T) *world {
	t.Helper()
	fake := fakegithub.New(t)
	fake.SetInstallations(fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000})
	fake.SetRepos(fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, InstallationID: 1})
	fake.SetPeople(fakegithub.Person{
		User: fakegithub.User{ID: aliceID, Login: "alice"}, Roles: map[int64]string{10: fakegithub.RolePush},
	})
	fake.SetPulls(fakegithub.PR{
		RepoID: 10, Number: 1, HeadSHA: "head1", Author: fakegithub.User{ID: 2, Login: "bob"},
		RequestedUsers: []fakegithub.User{{ID: aliceID, Login: "alice"}},
	})
	id, secret := fake.OAuthClient()
	oauth, err := user.NewOAuth(id, secret, fake.BaseURL())
	if err != nil {
		t.Fatalf("NewOAuth() error = %v", err)
	}
	sealer, err := seal.NewLocal(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewLocal() error = %v", err)
	}
	src := tokens.New(&tokens.Options{
		Store: &rows{rows: make(map[int64]store.TokenRow)}, Sealer: sealer, OAuth: oauth, App: "home",
		Endpoint: fake.BaseURL(), ClientOptions: []github.ClientOption{github.WithRateLimit(rate.Inf, 1)},
	})
	alice, err := auth.New(&auth.Options{Config: &config.Config{}, Accounts: sessions{}}).Resolve(t.Context(), sessionID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	return &world{fake: fake, oauth: oauth, src: src, alice: alice}
}

// signIn has alice authorise the App and stores the tokens she is
// issued.
func (w *world) signIn(t *testing.T) {
	t.Helper()
	const (
		verifier = "a-pkce-verifier-of-at-least-forty-three-characters"
		redirect = "https://lore.test/cb"
	)
	w.fake.SignIn("alice")
	sum := sha256.Sum256([]byte(verifier))
	id, _ := w.fake.OAuthClient()
	q := url.Values{
		"client_id": {id}, "redirect_uri": {redirect}, "state": {"s"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	code := w.fake.Authorize(t, w.oauth.AuthorizeURL()+"?"+q.Encode()).Query().Get("code")
	tok, err := w.oauth.Exchange(t.Context(), code, verifier, redirect)
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	if err := w.src.Save(t.Context(), aliceID, "alice", tok); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
}

func TestWritesAreThePersons(t *testing.T) {
	w := newWorld(t)
	w.signIn(t)
	ctx := t.Context()

	var review, comment *act.Written
	err := act.As(ctx, w.src, w.alice, func(ctx context.Context, c *act.Client) error {
		var err error
		review, err = c.CreateReview(ctx, "acme", "api", 1, &act.Review{
			CommitID: "head1", Event: act.EventApprove, Body: "Looks right.",
			Comments: []act.ReviewComment{{Path: "a.go", Body: "Why?", Line: 3, Side: "RIGHT"}},
		})
		if err != nil {
			return err
		}
		comment, err = c.CreateIssueComment(ctx, "acme", "api", 1, "Thanks.")
		return err
	})
	if err != nil {
		t.Fatalf("As() error = %v", err)
	}
	if review.ID == 0 || review.State != fakegithub.ReviewApproved || !strings.Contains(review.URL, "/acme/api/pull/1#pullrequestreview-") {
		t.Errorf("CreateReview() = %+v, want an approved review with its page", review)
	}
	if comment.ID == 0 || !strings.Contains(comment.URL, "#issuecomment-") || comment.CreatedAt.IsZero() {
		t.Errorf("CreateIssueComment() = %+v, want a comment with its page", comment)
	}

	pr, _ := w.fake.Pull(10, 1)
	if len(pr.Reviews) != 1 || pr.Reviews[0].Author.Login != "alice" || pr.Reviews[0].CommitSHA != "head1" {
		t.Errorf("reviews on GitHub = %+v, want one by alice at head1", pr.Reviews)
	}
	if len(pr.ReviewComments) != 1 || pr.ReviewComments[0].Path != "a.go" || pr.ReviewComments[0].Line != 3 {
		t.Errorf("review comments on GitHub = %+v, want the one on a.go:3", pr.ReviewComments)
	}
	if len(pr.Comments) != 1 || pr.Comments[0].Author.Login != "alice" {
		t.Errorf("comments on GitHub = %+v, want one by alice", pr.Comments)
	}
	if written := w.fake.Written(); len(written) != 2 || written[0].Login != "alice" {
		t.Errorf("Written() = %+v, want two writes by alice", written)
	}
}

func TestGitHubRefusesAsItWould(t *testing.T) {
	w := newWorld(t)
	w.signIn(t)
	w.fake.RefuseWrites("alice", "Resource protected by organization SAML enforcement.")
	err := act.As(t.Context(), w.src, w.alice, func(ctx context.Context, c *act.Client) error {
		_, err := c.CreateIssueComment(ctx, "acme", "api", 1, "Thanks.")
		return err
	})
	if !errors.Is(err, github.ErrForbidden) || !strings.Contains(github.Message(err), "SAML") {
		t.Errorf("As() error = %v, want ErrForbidden carrying GitHub's message", err)
	}
}

// TestOnlyAsLendsAClient: no one writes without having signed in and
// without the tokens they were issued.
func TestOnlyAsLendsAClient(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	called := false
	write := func(context.Context, *act.Client) error {
		called = true
		return nil
	}
	before := len(w.fake.Requests())

	// A Person put together outside sign-in has no login.
	if err := act.As(ctx, w.src, &auth.Person{ID: aliceID}, write); !errors.Is(err, act.ErrNotSignedIn) {
		t.Errorf("As(a made-up person) error = %v, want ErrNotSignedIn", err)
	}
	if err := act.As(ctx, w.src, nil, write); !errors.Is(err, act.ErrNotSignedIn) {
		t.Errorf("As(nil) error = %v, want ErrNotSignedIn", err)
	}
	// alice signed in to lore, and holds no tokens: there is nothing to
	// write with, whatever other tokens lore holds.
	if err := act.As(ctx, w.src, w.alice, write); !errors.Is(err, tokens.ErrRevoked) {
		t.Errorf("As(alice with no tokens) error = %v, want ErrRevoked", err)
	}
	if called {
		t.Error("fn was called for someone As refused")
	}
	if got := len(w.fake.Requests()) - before; got != 0 {
		t.Errorf("GitHub was asked %d times for someone As refused, want 0", got)
	}
}

// TestNoClientFromAToken holds the package to its shape (ADR-0005): As
// is its only function, so there is no constructor to hand a token, an
// installation's or anyone's; Client has nothing to set from outside;
// and the code that holds installation tokens cannot reach it.
func TestNoClientFromAToken(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	var funcs, fields []string
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("ParseFile(%s) error = %v", f.Name(), err)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					funcs = append(funcs, d.Name.Name)
				}
			case *ast.GenDecl:
				fields = append(fields, clientFields(d)...)
			}
		}
	}
	if !slices.Equal(funcs, []string{"As"}) {
		t.Errorf("exported functions of act = %v, want only As: anything else is another way to a Client", funcs)
	}
	if !slices.Equal(fields, []string{"gh"}) {
		t.Errorf("fields of act.Client = %v, want only gh, unexported", fields)
	}
}

// clientFields names the fields of Client when d declares it.
func clientFields(d *ast.GenDecl) []string {
	var names []string
	for _, spec := range d.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Client" {
			continue
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return []string{"not a struct"}
		}
		for _, f := range st.Fields.List {
			if len(f.Names) == 0 {
				names = append(names, "an embedded field")
			}
			for _, n := range f.Names {
				names = append(names, n.Name)
			}
		}
	}
	return names
}

func deps(t *testing.T, pkg string) []string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", module+pkg).Output()
	if err != nil {
		t.Fatalf("go list -deps %s: %v", pkg, err)
	}
	return strings.Fields(string(out))
}

func TestImports(t *testing.T) {
	const (
		actPkg  = module + "internal/github/act"
		readPkg = module + "internal/github/read"
	)
	if slices.Contains(deps(t, "internal/github/act"), readPkg) {
		t.Error("act depends on read: the two clients must not meet")
	}
	// The worker holds installation tokens; ingest holds none.
	for _, pkg := range []string{"internal/github/read", "internal/activities", "internal/worker", "internal/workflows", "internal/ingest"} {
		if slices.Contains(deps(t, pkg), actPkg) {
			t.Errorf("%s depends on act: nothing that reads as an installation may write", pkg)
		}
	}
}
