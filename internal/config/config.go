// Package config loads lore.hcl: one HCL file, decoded with hclkit into a
// typed, validated Config.
//
// Load reads the file once, decodes it block for block (unknown attributes
// and blocks are errors), applies the defaults and runs every validation
// rule. It returns every diagnostic, not the first, each with its file,
// line and column.
//
// Secrets are not read by Load. The file names where each one is mounted,
// and a role reads only the ones it needs at start (see secrets.go), so
// `lore config validate` runs without any secret present.
//
// A Config is read-only once built. It never travels as a workflow input
// or result.
package config

import (
	"os"
	"slices"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/donaldgifford/hclkit/pkg/hclkit"
)

// Defaults for attributes the file may omit.
const (
	DefaultEndpoint       = "https://api.github.com"
	DefaultDebounce       = 5 * time.Second
	DefaultRepairEvery    = 15 * time.Minute
	DefaultVisibilityAge  = 10 * time.Minute
	DefaultGracePeriod    = 30 * 24 * time.Hour
	DefaultWebhookPath    = "/webhooks/github"
	DefaultCommentBodies  = true
	DefaultActionsEnabled = true
	DefaultReviewFooter   = "Reviewed in lore"
	// FooterOwner, FooterRepo and FooterNumber are the placeholders a
	// review footer may hold: the reviewed pull request's owner,
	// repository and number.
	FooterOwner  = "{owner}"
	FooterRepo   = "{repo}"
	FooterNumber = "{number}"
	// MaxReviewFooter is the longest review footer, in bytes.
	MaxReviewFooter     = 200
	DefaultSessionTTL   = 7 * 24 * time.Hour
	DefaultTransitMount = "transit"
	// DefaultKubernetesMount is the Kubernetes auth method's mount path.
	DefaultKubernetesMount = "kubernetes"
	// DefaultJWTFile is the projected ServiceAccount token the chart
	// mounts into the api pods.
	DefaultJWTFile = "/var/run/secrets/openbao/serviceaccount/token"
)

// Bounds on durations, so a typo cannot turn a debounce into a busy loop
// or a cache into a permanent grant.
const (
	MinDebounce      = time.Second
	MaxDebounce      = 5 * time.Minute
	MinRepairEvery   = time.Minute
	MinVisibilityAge = 30 * time.Second
	MaxVisibilityAge = 24 * time.Hour
	MinSessionTTL    = 5 * time.Minute
	MaxSessionTTL    = 90 * 24 * time.Hour
)

// Config is the decoded, validated lore.hcl.
type Config struct {
	// Apps are the GitHub Apps lore authenticates as, in file order.
	Apps []*App
	// Scopes narrow each installation, keyed by account login in file
	// order.
	Scopes     []*Scope
	Sync       Sync
	Visibility Visibility
	Store      Store
	Retention  Retention
	// Admins are the GitHub logins allowed to use the admin operations,
	// lowercased.
	Admins []string
	SignIn SignIn
	Tokens Tokens
	// Actions is what lore may do on GitHub as the person asking.
	Actions Actions
	// Search is where Meilisearch is. Without a search block lore runs
	// without search.
	Search Search
}

// Search is the search block: the Meilisearch the index lives in, and
// the key each role reads (IMPL-0002 question 9).
type Search struct {
	// URL is Meilisearch's base URL, empty when search is off.
	URL string
	// SearchKeyFile holds the key the api role searches with, and
	// IndexKeyFile the one the worker writes the index with. Either may
	// be empty for a Meilisearch with no master key, which is for local
	// development only.
	SearchKeyFile string
	IndexKeyFile  string
}

// Enabled reports whether the file has a search block.
func (s *Search) Enabled() bool { return s.URL != "" }

// Actions is the actions block.
type Actions struct {
	// Enabled false makes the service read only: nothing is written to
	// GitHub from any path (ADR-0005).
	Enabled bool
	// ReviewFooter is the line a review submitted through lore ends
	// with. Empty adds none. It may name the pull request with the
	// FooterFields, e.g. a link to its page in lore.
	ReviewFooter string
}

// App is one app block: a GitHub App and where its secrets are mounted.
type App struct {
	Name     string
	AppID    int64
	ClientID string
	// Endpoint is the REST API base URL. GraphQL and the web flow derive
	// from it.
	Endpoint string
	// PrivateKeyFile, ClientSecretFile and WebhookSecretFile are paths to
	// mounted secret files. Only PrivateKeyFile is required by every
	// role that talks to GitHub as the App.
	PrivateKeyFile    string
	ClientSecretFile  string
	WebhookSecretFile string
}

// Scope is one scope block: which repositories of an account's
// installation lore ingests.
type Scope struct {
	// Owner is the account login the block is labelled with, lowercased.
	Owner string
	// App names the app block whose installation this is.
	App string
	// Include and Exclude are globs on the repository name. A repository
	// is in scope when it matches an include and no exclude.
	Include []string
	Exclude []string
	// Archived and Forks admit archived repositories and forks.
	Archived bool
	Forks    bool
}

// Sync is the sync block.
type Sync struct {
	// BackfillSince bounds backfill: threads closed before it are
	// ignored. The zero time means no bound.
	BackfillSince time.Time
	// CommentBodies false stores metadata only.
	CommentBodies bool
	// Debounce is how long SyncThread waits for a burst to settle.
	Debounce time.Duration
	// RepairEvery is the repair schedule per installation.
	RepairEvery time.Duration
	// GracePeriod is how long an out-of-scope repository's rows are kept.
	GracePeriod time.Duration
}

// Visibility is the visibility block.
type Visibility struct {
	// MaxAge is how long a person's repository set is used before it
	// must be refreshed.
	MaxAge time.Duration
}

// Store is the store block: where each database role's DSN is mounted. A
// role reads only its own.
type Store struct {
	MigratorDSNFile string
	WriterDSNFile   string
	APIDSNFile      string
}

// SignIn is the signin block: who may sign in, and for how long.
type SignIn struct {
	// App names the app block people authorise. It is the only app when
	// the file has one.
	App string
	// Logins and Orgs are the allow-list: a person may sign in when
	// their login is listed, or they are a member of a listed
	// organisation. Both are lowercased. Admins may always sign in.
	Logins []string
	Orgs   []string
	// SessionTTL is how long a session lasts from sign-in.
	SessionTTL time.Duration
}

// Tokens is the tokens block: how people's GitHub tokens are sealed
// before they are stored. Exactly one of Transit and KeyFile is set when
// the block is present.
type Tokens struct {
	// Transit seals with OpenBao's transit engine, which is what every
	// deployment uses.
	Transit *Transit
	// KeyFile seals with a key from a file. It is for local development:
	// the key sits beside the ciphertext's database credentials.
	KeyFile string
}

// Configured reports whether the file has a tokens block.
func (t *Tokens) Configured() bool { return t.Transit != nil || t.KeyFile != "" }

// Transit is where OpenBao's transit engine is and which key seals.
type Transit struct {
	// Address is OpenBao's base URL.
	Address string
	// Mount is the transit engine's mount path, and Key the key's name.
	Mount string
	Key   string
	// TokenFile holds the OpenBao token. It is read on every call, so a
	// token an agent renews in place is picked up. Exactly one of
	// TokenFile and Kubernetes is set.
	TokenFile string
	// Kubernetes logs in to OpenBao as the pod's ServiceAccount.
	Kubernetes *KubernetesAuth
	// CAFile, when set, is the PEM bundle OpenBao's certificate is
	// checked against instead of the system's.
	CAFile string
}

// KubernetesAuth is how the api role logs in to OpenBao's Kubernetes auth
// method.
type KubernetesAuth struct {
	// Mount is the auth method's mount path, and Role the OpenBao role
	// to log in as.
	Mount string
	Role  string
	// JWTFile holds the projected ServiceAccount token, read at every
	// login.
	JWTFile string
}

// MinRetention is the shortest retention a retention block accepts.
const MinRetention = time.Hour

// Retention is the retention block: how long the store keeps what it can
// do without. Zero keeps it for good, which is the default.
type Retention struct {
	// Deliveries is how long a webhook delivery, with the body GitHub
	// sent, is kept.
	Deliveries time.Duration
	// EventPayloads is how long the payload of an event that a later one
	// replaced is kept. The newest state of everything is always kept.
	EventPayloads time.Duration
}

// App returns the app block named name.
func (c *Config) App(name string) (*App, bool) {
	i := slices.IndexFunc(c.Apps, func(a *App) bool { return a.Name == name })
	if i < 0 {
		return nil, false
	}
	return c.Apps[i], true
}

// IsAdmin reports whether login is listed under admins.
func (c *Config) IsAdmin(login string) bool {
	return slices.Contains(c.Admins, lower(login))
}

// SignInApp returns the app block people authorise to sign in.
func (c *Config) SignInApp() (*App, bool) {
	return c.App(c.SignIn.App)
}

// MayAlwaysSignIn reports whether login may sign in whatever
// organisations it belongs to: it is an admin or is listed under
// signin.logins.
func (c *Config) MayAlwaysSignIn(login string) bool {
	return c.IsAdmin(login) || slices.Contains(c.SignIn.Logins, lower(login))
}

// Load reads and validates the config file at path. Every diagnostic is
// returned. The Config is nil when any is an error.
func Load(path string) (*Config, hclkit.Diagnostics) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, hclkit.NewDiagnostics(hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Cannot read config file",
			Detail:   err.Error(),
		}}, nil)
	}
	return Parse(path, src)
}

// Parse decodes src as the config file named filename. Every diagnostic is
// returned. The Config is nil when any is an error.
func Parse(filename string, src []byte) (*Config, hclkit.Diagnostics) {
	var raw fileSchema
	diags := hclkit.New().LoadBytes(filename, src, &raw)
	if diags.HasErrors() {
		return nil, diags
	}

	// A second parse of the same bytes under the same name gives the file
	// map that renders snippets for the diagnostics build adds.
	parser := hclparse.NewParser()
	if _, parseDiags := parser.ParseHCL(src, filename); parseDiags.HasErrors() {
		return nil, hclkit.NewDiagnostics(parseDiags, parser.Files())
	}

	var b builder
	cfg := b.build(&raw)
	all := append(slices.Clone(diags.Diagnostics), b.diags...)
	if all.HasErrors() {
		return nil, hclkit.NewDiagnostics(all, parser.Files())
	}
	return cfg, hclkit.NewDiagnostics(all, parser.Files())
}
