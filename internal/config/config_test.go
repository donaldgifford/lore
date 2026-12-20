package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/config"
)

const minimal = `
app "home" {
  app_id           = 1
  private_key_file = "/k.pem"
}
`

func TestExampleValidates(t *testing.T) {
	cfg, diags := config.Load(filepath.Join("..", "..", "examples", "lore.hcl"))
	if diags.HasErrors() {
		var buf bytes.Buffer
		if _, err := diags.WriteTo(&buf); err != nil {
			t.Fatalf("write diagnostics: %v", err)
		}
		t.Fatalf("Load(examples/lore.hcl) has errors:\n%s", buf.String())
	}
	if got, want := len(cfg.Apps), 1; got != want {
		t.Errorf("len(Apps) = %d, want %d", got, want)
	}
	if got, want := len(cfg.Scopes), 2; got != want {
		t.Errorf("len(Scopes) = %d, want %d", got, want)
	}
	if got, want := cfg.Sync.BackfillSince, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Sync.BackfillSince = %v, want %v", got, want)
	}
	if !cfg.IsAdmin("DonaldGifford") {
		t.Error(`IsAdmin("DonaldGifford") = false, want true`)
	}
	if got, want := cfg.Retention.Deliveries, 720*time.Hour; got != want {
		t.Errorf("Retention.Deliveries = %v, want %v", got, want)
	}
}

func TestParseDefaults(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(minimal))
	if diags.HasErrors() {
		t.Fatalf("Parse(minimal) has errors: %v", diags.Diagnostics)
	}
	app, ok := cfg.App("home")
	if !ok {
		t.Fatal(`App("home") not found`)
	}
	if app.Endpoint != config.DefaultEndpoint {
		t.Errorf("Endpoint = %q, want %q", app.Endpoint, config.DefaultEndpoint)
	}
	if cfg.Sync.Debounce != config.DefaultDebounce {
		t.Errorf("Sync.Debounce = %v, want %v", cfg.Sync.Debounce, config.DefaultDebounce)
	}
	if cfg.Sync.RepairEvery != config.DefaultRepairEvery {
		t.Errorf("Sync.RepairEvery = %v, want %v", cfg.Sync.RepairEvery, config.DefaultRepairEvery)
	}
	if !cfg.Sync.CommentBodies {
		t.Error("Sync.CommentBodies = false, want true")
	}
	if !cfg.Sync.BackfillSince.IsZero() {
		t.Errorf("Sync.BackfillSince = %v, want zero", cfg.Sync.BackfillSince)
	}
	if cfg.Visibility.MaxAge != config.DefaultVisibilityAge {
		t.Errorf("Visibility.MaxAge = %v, want %v", cfg.Visibility.MaxAge, config.DefaultVisibilityAge)
	}
	if cfg.Retention != (config.Retention{}) {
		t.Errorf("Retention = %+v, want retention off", cfg.Retention)
	}
	if cfg.IsAdmin("anyone") {
		t.Error(`IsAdmin("anyone") = true with no admins block`)
	}
	if want := (config.Actions{Enabled: true, ReviewFooter: config.DefaultReviewFooter}); cfg.Actions != want {
		t.Errorf("Actions = %+v, want %+v", cfg.Actions, want)
	}
}

func TestParseActions(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(minimal+`
actions {
  enabled       = false
  review_footer = ""
}`))
	if diags.HasErrors() {
		t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
	}
	if cfg.Actions != (config.Actions{}) {
		t.Errorf("Actions = %+v, want actions off and no footer", cfg.Actions)
	}
}

func TestParseFooterPlaceholders(t *testing.T) {
	const footer = "<sub>[lore](https://lore.example/t/{owner}/{repo}/{number})</sub>"
	cfg, diags := config.Parse("lore.hcl", []byte(minimal+`
actions {
  review_footer = "`+footer+`"
}`))
	if diags.HasErrors() {
		t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
	}
	if cfg.Actions.ReviewFooter != footer {
		t.Errorf("ReviewFooter = %q, want %q kept as written", cfg.Actions.ReviewFooter, footer)
	}
}

func TestParseSearch(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(minimal))
	if diags.HasErrors() || cfg.Search.Enabled() {
		t.Fatalf("Parse(no search block) = %+v, %v; want search off", cfg.Search, diags.Diagnostics)
	}
	cfg, diags = config.Parse("lore.hcl", []byte(minimal+`
search {
  url             = "http://meilisearch:7700/"
  search_key_file = "/etc/lore/secrets/search-key"
  index_key_file  = "/etc/lore/secrets/index-key"
}`))
	if diags.HasErrors() {
		t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
	}
	want := config.Search{URL: "http://meilisearch:7700", SearchKeyFile: "/etc/lore/secrets/search-key", IndexKeyFile: "/etc/lore/secrets/index-key"}
	if cfg.Search != want || !cfg.Search.Enabled() {
		t.Errorf("Search = %+v, want %+v", cfg.Search, want)
	}
}

func TestParseKubernetesAuth(t *testing.T) {
	tests := []struct {
		name  string
		block string
		want  config.KubernetesAuth
	}{
		{
			name: "defaults", block: `kubernetes { role = "lore-api" }`,
			want: config.KubernetesAuth{Mount: config.DefaultKubernetesMount, Role: "lore-api", JWTFile: config.DefaultJWTFile},
		},
		{
			name: "everything named", block: `kubernetes {
      mount    = "/k8s/homelab/"
      role     = "lore-api"
      jwt_file = "/var/run/token"
    }`,
			want: config.KubernetesAuth{Mount: "k8s/homelab", Role: "lore-api", JWTFile: "/var/run/token"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, diags := config.Parse("lore.hcl", []byte(minimal+`
tokens {
  transit {
    address = "https://bao.example"
    key     = "lore-tokens"
    `+tt.block+`
  }
}`))
			if diags.HasErrors() {
				t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
			}
			tr := cfg.Tokens.Transit
			if tr.TokenFile != "" || tr.Kubernetes == nil || *tr.Kubernetes != tt.want {
				t.Errorf("Transit = %+v, kubernetes %+v, want no token file and %+v", tr, tr.Kubernetes, tt.want)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string // a substring of the rendered diagnostics
	}{
		{name: "no app", src: `sync {}`, want: "No app block"},
		{name: "syntax error", src: `app "home" {`, want: "lore.hcl:1"},
		{name: "unknown attribute", src: minimal + `colour = "red"`, want: "colour"},
		{name: "unknown block", src: minimal + `sweep {}`, want: "sweep"},
		{name: "footer of two lines", src: minimal + "actions {\n  review_footer = \"a\\nb\"\n}", want: "Invalid review_footer"},
		{
			name: "footer with an unknown placeholder",
			src:  minimal + "actions {\n  review_footer = \"see {repository}\"\n}",
			want: "{repository} is not a placeholder",
		},
		{name: "search without a url", src: minimal + `search { search_key_file = "/k" }`, want: "url"},
		{name: "search at a bad url", src: minimal + `search { url = "meilisearch:7700" }`, want: "Invalid url"},
		{name: "search with an empty key file", src: minimal + `search {
  url            = "http://m:7700"
  index_key_file = ""
}`, want: "Empty file path"},
		{name: "missing private key", src: `app "home" { app_id = 1 }`, want: "private_key_file"},
		{name: "empty private key", src: `app "home" {
  app_id = 1
  private_key_file = " "
}`, want: "Empty file path"},
		{name: "zero app id", src: `app "home" {
  app_id = 0
  private_key_file = "/k"
}`, want: "Invalid app_id"},
		{name: "bad app name", src: `app "Home App" {
  app_id = 1
  private_key_file = "/k"
}`, want: "Invalid app name"},
		{name: "duplicate app", src: minimal + minimal, want: "Duplicate app"},
		{name: "bad endpoint", src: `app "home" {
  app_id = 1
  private_key_file = "/k"
  endpoint = "ftp://example.com"
}`, want: "Invalid endpoint"},
		{name: "scope names unknown app", src: minimal + `scope "acme" { app = "work" }`, want: "Unknown app"},
		{name: "duplicate scope", src: minimal + `
scope "acme" { app = "home" }
scope "ACME" { app = "home" }`, want: "Duplicate scope"},
		{name: "bad scope owner", src: minimal + `scope "not a login" { app = "home" }`, want: "Invalid scope owner"},
		{name: "bad glob", src: minimal + `scope "acme" {
  app = "home"
  include = ["[a-"]
}`, want: "Invalid pattern"},
		{name: "empty glob", src: minimal + `scope "acme" {
  app = "home"
  exclude = [""]
}`, want: "Empty pattern"},
		{name: "bad date", src: minimal + `sync { backfill_since = "last year" }`, want: "Invalid backfill_since"},
		{name: "bad duration", src: minimal + `sync { debounce = "soon" }`, want: "debounce"},
		{name: "debounce too short", src: minimal + `sync { debounce = "10ms" }`, want: "Duration too short"},
		{name: "debounce too long", src: minimal + `sync { debounce = "1h" }`, want: "Duration too long"},
		{name: "negative repair", src: minimal + `sync { repair_every = "-5m" }`, want: "Invalid duration"},
		{name: "visibility too long", src: minimal + `visibility { max_age = "72h" }`, want: "Duration too long"},
		{name: "bad admin login", src: minimal + `admins { logins = ["ok", "not ok"] }`, want: "Invalid login"},
		{name: "empty dsn file", src: minimal + `store { api_dsn_file = "" }`, want: "Empty file path"},
		{name: "retention too short", src: minimal + `retention { deliveries = "5m" }`, want: "Duration too short"},
		{name: "signin names unknown app", src: minimal + `signin { app = "work" }`, want: "Unknown app"},
		{name: "signin with two apps", src: minimal + `
app "work" {
  app_id = 2
  private_key_file = "/k"
}
signin {}`, want: "Ambiguous sign-in app"},
		{name: "bad signin org", src: minimal + `signin { orgs = ["not an org"] }`, want: "Invalid login"},
		{name: "session too short", src: minimal + `signin { session_ttl = "1m" }`, want: "Duration too short"},
		{name: "session too long", src: minimal + `signin { session_ttl = "2400h" }`, want: "Duration too long"},
		{name: "empty tokens block", src: minimal + `tokens {}`, want: "Invalid tokens block"},
		{name: "tokens with both", src: minimal + `tokens {
  key_file = "/k"
  transit {
    address = "https://bao.example"
    key = "lore"
    token_file = "/t"
  }
}`, want: "Invalid tokens block"},
		{name: "bad transit address", src: minimal + `tokens {
  transit {
    address = "bao.example"
    key = "lore"
    token_file = "/t"
  }
}`, want: "Invalid address"},
		{name: "bad transit key", src: minimal + `tokens {
  transit {
    address = "https://bao.example"
    key = "lore/../sys"
    token_file = "/t"
  }
}`, want: "Invalid transit key"},
		{name: "transit with token_file and kubernetes", src: minimal + `tokens {
  transit {
    address = "https://bao.example"
    key = "lore"
    token_file = "/t"
    kubernetes { role = "lore-api" }
  }
}`, want: "Invalid transit block"},
		{name: "transit with no way to a token", src: minimal + `tokens {
  transit {
    address = "https://bao.example"
    key = "lore"
  }
}`, want: "Invalid transit block"},
		{name: "bad kubernetes role", src: minimal + `tokens {
  transit {
    address = "https://bao.example"
    key = "lore"
    kubernetes { role = "lore/../api" }
  }
}`, want: "Invalid kubernetes role"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, diags := config.Parse("lore.hcl", []byte(tt.src))
			if !diags.HasErrors() {
				t.Fatalf("Parse() has no errors, want one containing %q", tt.want)
			}
			if cfg != nil {
				t.Error("Parse() returned a Config alongside errors")
			}
			var buf bytes.Buffer
			if _, err := diags.WriteTo(&buf); err != nil {
				t.Fatalf("write diagnostics: %v", err)
			}
			if !strings.Contains(buf.String(), tt.want) {
				t.Errorf("diagnostics = %q, want them to contain %q", buf.String(), tt.want)
			}
		})
	}
}

func TestParseReportsEveryProblem(t *testing.T) {
	src := `
app "home" {
  app_id           = 0
  private_key_file = "/k"
}
scope "acme" { app = "work" }
sync {
  backfill_since = "nope"
  debounce       = "1h"
}
admins { logins = ["not ok"] }
search {
  url             = "ftp://m"
  search_key_file = ""
}
`
	_, diags := config.Parse("lore.hcl", []byte(src))
	var buf bytes.Buffer
	if _, err := diags.WriteTo(&buf); err != nil {
		t.Fatalf("write diagnostics: %v", err)
	}
	for _, want := range []string{"Invalid app_id", "Unknown app", "Invalid backfill_since", "Duration too long", "Invalid login", "Invalid url", "Empty file path"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("diagnostics lack %q:\n%s", want, buf.String())
		}
	}
}

func TestScopeAdmits(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(minimal+`
scope "Acme" {
  app     = "home"
  include = ["*"]
  exclude = ["*-test-repo*", "scratch*"]
}
scope "other" {
  app      = "home"
  include  = ["platform", "docs"]
  archived = true
  forks    = true
}`))
	if diags.HasErrors() {
		t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
	}
	tests := []struct {
		name string
		repo config.Repo
		want bool
	}{
		{name: "included", repo: config.Repo{Owner: "acme", Name: "api"}, want: true},
		{name: "owner case", repo: config.Repo{Owner: "ACME", Name: "api"}, want: true},
		{name: "excluded prefix", repo: config.Repo{Owner: "acme", Name: "scratch-pad"}, want: false},
		{name: "excluded infix", repo: config.Repo{Owner: "acme", Name: "my-test-repo-2"}, want: false},
		{name: "name case", repo: config.Repo{Owner: "acme", Name: "Scratch"}, want: false},
		{name: "archived left out", repo: config.Repo{Owner: "acme", Name: "old", Archived: true}, want: false},
		{name: "fork left out", repo: config.Repo{Owner: "acme", Name: "fork", Fork: true}, want: false},
		{name: "named include", repo: config.Repo{Owner: "other", Name: "platform"}, want: true},
		{name: "not in include", repo: config.Repo{Owner: "other", Name: "api"}, want: false},
		{name: "archived admitted", repo: config.Repo{Owner: "other", Name: "docs", Archived: true, Fork: true}, want: true},
		{name: "no scope block", repo: config.Repo{Owner: "stranger", Name: "api"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cfg.InScope(tt.repo); got != tt.want {
				t.Errorf("InScope(%+v) = %v, want %v", tt.repo, got, tt.want)
			}
		})
	}
}

func TestReadSecret(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
		return p
	}
	got, err := config.ReadSecret(write("ok", "  hunter2\n"), "x")
	if err != nil {
		t.Fatalf("ReadSecret() error = %v", err)
	}
	if got.Reveal() != "hunter2" {
		t.Errorf("Reveal() = %q, want %q", got.Reveal(), "hunter2")
	}
	if s := got.String(); strings.Contains(s, "hunter2") {
		t.Errorf("String() = %q leaks the value", s)
	}
	if _, err := config.ReadSecret("", "store.api_dsn_file"); err == nil || !strings.Contains(err.Error(), "store.api_dsn_file") {
		t.Errorf("ReadSecret(\"\") error = %v, want one naming the attribute", err)
	}
	if _, err := config.ReadSecret(write("empty", "\n"), "x"); err == nil {
		t.Error("ReadSecret(empty file) error = nil")
	}
	if _, err := config.ReadSecret(filepath.Join(dir, "missing"), "x"); err == nil {
		t.Error("ReadSecret(missing file) error = nil")
	}
}

func TestParseSignIn(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(minimal))
	if diags.HasErrors() {
		t.Fatalf("Parse(minimal) has errors: %v", diags.Diagnostics)
	}
	if cfg.SignIn.App != "home" || cfg.SignIn.SessionTTL != config.DefaultSessionTTL {
		t.Errorf("SignIn = %+v, want the only app and the default session", cfg.SignIn)
	}
	if cfg.Tokens.Configured() {
		t.Error("Tokens.Configured() = true with no tokens block")
	}
	if cfg.MayAlwaysSignIn("anyone") {
		t.Error(`MayAlwaysSignIn("anyone") = true with no signin block`)
	}

	cfg, diags = config.Parse("lore.hcl", []byte(minimal+`
admins { logins = ["Root"] }
signin {
  logins      = ["Bob"]
  orgs        = ["Partners"]
  session_ttl = "24h"
}
tokens {
  transit {
    address    = "https://bao.example/"
    mount      = "/secrets/transit/"
    key        = "lore-tokens"
    token_file = "/t"
  }
}`))
	if diags.HasErrors() {
		t.Fatalf("Parse() has errors: %v", diags.Diagnostics)
	}
	for _, login := range []string{"bob", "BOB", "root"} {
		if !cfg.MayAlwaysSignIn(login) {
			t.Errorf("MayAlwaysSignIn(%q) = false, want true", login)
		}
	}
	if cfg.MayAlwaysSignIn("partners") {
		t.Error(`MayAlwaysSignIn("partners") = true: an organisation is not a login`)
	}
	if got := cfg.SignIn.SessionTTL; got != 24*time.Hour {
		t.Errorf("SignIn.SessionTTL = %v, want 24h", got)
	}
	tr := cfg.Tokens.Transit
	if tr == nil || tr.Address != "https://bao.example" || tr.Mount != "secrets/transit" || tr.Key != "lore-tokens" {
		t.Errorf("Tokens.Transit = %+v, want the address and mount without their slashes", tr)
	}
}
