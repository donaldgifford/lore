package config

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/donaldgifford/hclkit/pkg/hclkit/ctytypes"
)

// backfillLayout is the format of sync.backfill_since.
const backfillLayout = time.DateOnly

// nameRE is what an app label may be: it becomes part of metric labels
// and workflow ids.
var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// loginRE is a GitHub login: an account name, or one ending in [bot].
var loginRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,38})?(\[bot\])?$`)

// transitKeyRE is what a transit key name may be, and transitMountRE a
// mount path. Neither admits a "." or ".." segment.
var (
	transitKeyRE   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	transitMountRE = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)
)

// builder turns the raw decode into a Config, collecting diagnostics.
type builder struct {
	diags hcl.Diagnostics
}

func (b *builder) errorf(subject hcl.Range, summary, format string, args ...any) {
	b.diags = append(b.diags, &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  summary,
		Detail:   fmt.Sprintf(format, args...),
		Subject:  subject.Ptr(),
	})
}

func (b *builder) build(raw *fileSchema) *Config {
	cfg := &Config{
		Sync:       b.sync(raw.Sync),
		Visibility: b.visibility(raw.Visibility),
		Store:      b.store(raw.Store),
		Retention:  b.retention(raw.Retention),
		Actions:    b.actions(raw.Actions),
		Search:     b.search(raw.Search),
	}
	if len(raw.Apps) == 0 {
		b.diags = append(b.diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "No app block",
			Detail:   "At least one app block is required: lore reads GitHub as a GitHub App.",
		})
	}
	seen := make(map[string]bool, len(raw.Apps))
	for i := range raw.Apps {
		app := b.app(&raw.Apps[i])
		if seen[app.Name] {
			b.errorf(raw.Apps[i].DefRange, "Duplicate app", "An app named %q is already defined.", app.Name)
			continue
		}
		seen[app.Name] = true
		cfg.Apps = append(cfg.Apps, app)
	}
	owners := make(map[string]bool, len(raw.Scopes))
	for i := range raw.Scopes {
		sb := &raw.Scopes[i]
		scope := b.scope(sb)
		if !seen[scope.App] {
			b.errorf(sb.AppRange, "Unknown app", "Scope %q names app %q, which is not defined.", sb.Owner, scope.App)
		}
		if owners[scope.Owner] {
			b.errorf(sb.DefRange, "Duplicate scope", "A scope for %q is already defined.", sb.Owner)
			continue
		}
		owners[scope.Owner] = true
		cfg.Scopes = append(cfg.Scopes, scope)
	}
	if raw.Admins != nil {
		cfg.Admins = b.logins(raw.Admins.Logins, raw.Admins.LoginsRange, "admins.logins")
	}
	cfg.SignIn = b.signIn(raw.SignIn, cfg.Apps)
	cfg.Tokens = b.tokens(raw.Tokens)
	return cfg
}

func (b *builder) signIn(raw *signInBlock, apps []*App) SignIn {
	signIn := SignIn{SessionTTL: DefaultSessionTTL}
	if len(apps) == 1 {
		signIn.App = apps[0].Name
	}
	if raw == nil {
		return signIn
	}
	signIn.Logins = b.logins(raw.Logins, raw.LoginsRange, "signin.logins")
	signIn.Orgs = b.logins(raw.Orgs, raw.OrgsRange, "signin.orgs")
	signIn.SessionTTL = b.duration(raw.SessionTTL, DefaultSessionTTL, "signin.session_ttl", MinSessionTTL, MaxSessionTTL)
	switch {
	case raw.App != nil:
		signIn.App = *raw.App
		if !slices.ContainsFunc(apps, func(a *App) bool { return a.Name == *raw.App }) {
			b.errorf(raw.AppRange, "Unknown app", "signin names app %q, which is not defined.", *raw.App)
		}
	case len(apps) > 1:
		b.errorf(raw.DefRange, "Ambiguous sign-in app",
			"There are %d app blocks: signin must say which one people authorise, with app = \"<name>\".", len(apps))
	}
	return signIn
}

func (b *builder) tokens(raw *tokensBlock) Tokens {
	var tokens Tokens
	if raw == nil {
		return tokens
	}
	if raw.KeyFile != nil {
		tokens.KeyFile = *raw.KeyFile
		b.file(*raw.KeyFile, raw.KeyFileRange, "key_file")
	}
	if (raw.Transit == nil) == (raw.KeyFile == nil) {
		b.errorf(raw.DefRange, "Invalid tokens block",
			"tokens needs exactly one of a transit block (OpenBao, for every deployment) and key_file (local development only).")
	}
	if raw.Transit == nil {
		return tokens
	}
	t := raw.Transit
	tokens.Transit = &Transit{
		Address: strings.TrimRight(t.Address, "/"), Mount: DefaultTransitMount, Key: t.Key,
		TokenFile: deref(t.TokenFile), CAFile: deref(t.CAFile),
	}
	if !httpURL(t.Address) {
		b.errorf(t.AddressRange, "Invalid address", "%q is not an http or https URL.", t.Address)
	}
	if t.Mount != nil {
		tokens.Transit.Mount = strings.Trim(*t.Mount, "/")
	}
	if !transitKeyRE.MatchString(t.Key) || !transitMountRE.MatchString(tokens.Transit.Mount) {
		b.errorf(t.KeyRange, "Invalid transit key",
			"The transit mount and key become part of a URL: use letters, digits, '.', '_' and '-', and no '/' in the key.")
	}
	b.transitToken(t)
	if t.Kubernetes != nil {
		tokens.Transit.Kubernetes = b.kubernetes(t.Kubernetes)
	}
	if t.CAFile != nil {
		b.file(*t.CAFile, t.CAFileRange, "ca_file")
	}
	return tokens
}

// transitToken checks that the transit block names one way to a token.
func (b *builder) transitToken(t *transitBlock) {
	if (t.TokenFile == nil) == (t.Kubernetes == nil) {
		b.errorf(t.DefRange, "Invalid transit block",
			"transit needs exactly one of token_file (a token kept current for lore) and a kubernetes block (lore logs in as its ServiceAccount).")
	}
	if t.TokenFile != nil {
		b.file(*t.TokenFile, t.TokenFileRange, "token_file")
	}
}

// kubernetes builds the transit block's kubernetes block.
func (b *builder) kubernetes(raw *kubernetesBlock) *KubernetesAuth {
	k := &KubernetesAuth{Mount: DefaultKubernetesMount, Role: raw.Role, JWTFile: DefaultJWTFile}
	if raw.Mount != nil {
		k.Mount = strings.Trim(*raw.Mount, "/")
	}
	if !transitMountRE.MatchString(k.Mount) {
		b.errorf(raw.MountRange, "Invalid kubernetes mount",
			"The mount becomes part of a URL: use letters, digits, '.', '_', '-' and '/'.")
	}
	if !transitKeyRE.MatchString(raw.Role) {
		b.errorf(raw.RoleRange, "Invalid kubernetes role",
			"The role is an OpenBao role name: use letters, digits, '.', '_' and '-'.")
	}
	if raw.JWTFile != nil {
		k.JWTFile = *raw.JWTFile
		b.file(*raw.JWTFile, raw.JWTFileRange, "jwt_file")
	}
	return k
}

func (b *builder) app(raw *appBlock) *App {
	app := &App{
		Name:              raw.Name,
		AppID:             raw.AppID,
		ClientID:          deref(raw.ClientID),
		Endpoint:          DefaultEndpoint,
		PrivateKeyFile:    raw.PrivateKeyFile,
		ClientSecretFile:  deref(raw.ClientSecretFile),
		WebhookSecretFile: deref(raw.WebhookSecretFile),
	}
	if !nameRE.MatchString(raw.Name) {
		b.errorf(raw.DefRange, "Invalid app name",
			"%q is not a valid app name: use lowercase letters, digits and hyphens, at most 40 characters.", raw.Name)
	}
	if raw.AppID <= 0 {
		b.errorf(raw.AppIDRange, "Invalid app_id", "app_id must be the App's positive numeric id, not %d.", raw.AppID)
	}
	if raw.Endpoint != nil {
		app.Endpoint = strings.TrimRight(*raw.Endpoint, "/")
		if !httpURL(app.Endpoint) {
			b.errorf(raw.EndpointRange, "Invalid endpoint", "%q is not an http or https URL.", *raw.Endpoint)
		}
	}
	b.file(raw.PrivateKeyFile, raw.PrivateKeyFileRange, "private_key_file")
	if raw.ClientSecretFile != nil {
		b.file(*raw.ClientSecretFile, raw.ClientSecretFileRange, "client_secret_file")
	}
	if raw.WebhookSecretFile != nil {
		b.file(*raw.WebhookSecretFile, raw.WebhookSecretFileRange, "webhook_secret_file")
	}
	return app
}

func (b *builder) scope(raw *scopeBlock) *Scope {
	scope := &Scope{
		Owner:    lower(raw.Owner),
		App:      raw.App,
		Include:  raw.Include,
		Exclude:  raw.Exclude,
		Archived: deref(raw.Archived),
		Forks:    deref(raw.Forks),
	}
	if !loginRE.MatchString(raw.Owner) {
		b.errorf(raw.DefRange, "Invalid scope owner", "%q is not a GitHub account login.", raw.Owner)
	}
	if len(scope.Include) == 0 {
		scope.Include = []string{"*"}
	}
	b.globs(scope.Include, raw.IncludeRange, "include")
	b.globs(scope.Exclude, raw.ExcludeRange, "exclude")
	return scope
}

func (b *builder) sync(raw *syncBlock) Sync {
	sync := Sync{
		CommentBodies: DefaultCommentBodies,
		Debounce:      DefaultDebounce,
		RepairEvery:   DefaultRepairEvery,
		GracePeriod:   DefaultGracePeriod,
	}
	if raw == nil {
		return sync
	}
	if raw.CommentBodies != nil {
		sync.CommentBodies = *raw.CommentBodies
	}
	if raw.BackfillSince != nil {
		t, err := time.Parse(backfillLayout, *raw.BackfillSince)
		if err != nil {
			b.errorf(raw.BackfillSinceRange, "Invalid backfill_since",
				"%q is not a date: use the form 2024-01-31.", *raw.BackfillSince)
		}
		sync.BackfillSince = t
	}
	sync.Debounce = b.duration(raw.Debounce, DefaultDebounce, "sync.debounce", MinDebounce, MaxDebounce)
	sync.RepairEvery = b.duration(raw.RepairEvery, DefaultRepairEvery, "sync.repair_every", MinRepairEvery, 0)
	sync.GracePeriod = b.duration(raw.GracePeriod, DefaultGracePeriod, "sync.grace_period", 0, 0)
	return sync
}

// placeholder finds what reads as a placeholder in a review footer, so a
// misspelt one fails at start and not in a review on GitHub.
var placeholder = regexp.MustCompile(`\{[A-Za-z_]+\}`)

func (b *builder) actions(raw *actionsBlock) Actions {
	actions := Actions{Enabled: DefaultActionsEnabled, ReviewFooter: DefaultReviewFooter}
	if raw == nil {
		return actions
	}
	if raw.Enabled != nil {
		actions.Enabled = *raw.Enabled
	}
	if raw.ReviewFooter != nil {
		actions.ReviewFooter = strings.TrimSpace(*raw.ReviewFooter)
		if len(actions.ReviewFooter) > MaxReviewFooter || strings.ContainsAny(actions.ReviewFooter, "\r\n") {
			b.errorf(raw.ReviewFooterRange, "Invalid review_footer",
				"The footer is one line of at most %d bytes. An empty string adds none.", MaxReviewFooter)
		}
		for _, p := range placeholder.FindAllString(actions.ReviewFooter, -1) {
			if p != FooterOwner && p != FooterRepo && p != FooterNumber {
				b.errorf(raw.ReviewFooterRange, "Invalid review_footer",
					"%s is not a placeholder: the footer may name %s, %s and %s.", p, FooterOwner, FooterRepo, FooterNumber)
			}
		}
	}
	return actions
}

func (b *builder) search(raw *searchBlock) Search {
	if raw == nil {
		return Search{}
	}
	s := Search{URL: strings.TrimRight(raw.URL, "/"), SearchKeyFile: deref(raw.SearchKeyFile), IndexKeyFile: deref(raw.IndexKeyFile)}
	if !httpURL(raw.URL) {
		b.errorf(raw.URLRange, "Invalid url", "%q is not an http or https URL.", raw.URL)
	}
	if raw.SearchKeyFile != nil {
		b.file(*raw.SearchKeyFile, raw.SearchKeyFileRange, "search_key_file")
	}
	if raw.IndexKeyFile != nil {
		b.file(*raw.IndexKeyFile, raw.IndexKeyFileRange, "index_key_file")
	}
	return s
}

func (b *builder) visibility(raw *visibilityBlock) Visibility {
	if raw == nil {
		return Visibility{MaxAge: DefaultVisibilityAge}
	}
	return Visibility{
		MaxAge: b.duration(raw.MaxAge, DefaultVisibilityAge, "visibility.max_age", MinVisibilityAge, MaxVisibilityAge),
	}
}

func (b *builder) store(raw *storeBlock) Store {
	var store Store
	if raw == nil {
		return store
	}
	if raw.MigratorDSNFile != nil {
		store.MigratorDSNFile = *raw.MigratorDSNFile
		b.file(*raw.MigratorDSNFile, raw.MigratorDSNFileRange, "migrator_dsn_file")
	}
	if raw.WriterDSNFile != nil {
		store.WriterDSNFile = *raw.WriterDSNFile
		b.file(*raw.WriterDSNFile, raw.WriterDSNFileRange, "writer_dsn_file")
	}
	if raw.APIDSNFile != nil {
		store.APIDSNFile = *raw.APIDSNFile
		b.file(*raw.APIDSNFile, raw.APIDSNFileRange, "api_dsn_file")
	}
	return store
}

func (b *builder) retention(raw *retentionBlock) Retention {
	if raw == nil {
		return Retention{}
	}
	return Retention{
		Deliveries:    b.duration(raw.Deliveries, 0, "retention.deliveries", MinRetention, 0),
		EventPayloads: b.duration(raw.EventPayloads, 0, "retention.event_payloads", MinRetention, 0),
	}
}

// duration evaluates an optional duration attribute and holds it within
// [lo, hi]. A zero bound is no bound. An absent attribute yields def.
func (b *builder) duration(expr hcl.Expression, def time.Duration, name string, lo, hi time.Duration) time.Duration {
	if absent(expr) {
		return def
	}
	d, diags := ctytypes.DecodeDuration(expr, nil)
	if diags.HasErrors() {
		b.diags = append(b.diags, diags...)
		return def
	}
	switch {
	case d <= 0:
		b.errorf(expr.Range(), "Invalid duration", "%s must be positive, not %s.", name, d)
	case lo > 0 && d < lo:
		b.errorf(expr.Range(), "Duration too short", "%s must be at least %s, not %s.", name, lo, d)
	case hi > 0 && d > hi:
		b.errorf(expr.Range(), "Duration too long", "%s must be at most %s, not %s.", name, hi, d)
	}
	return d
}

// file checks a secret file path. The file itself is not read: validate
// runs where no secret is mounted.
func (b *builder) file(p string, subject hcl.Range, name string) {
	if strings.TrimSpace(p) == "" {
		b.errorf(subject, "Empty file path", "%s must name a file.", name)
	}
}

func (b *builder) globs(patterns []string, subject hcl.Range, name string) {
	for _, pattern := range patterns {
		if pattern == "" {
			b.errorf(subject, "Empty pattern", "%s has an empty pattern.", name)
			continue
		}
		if _, err := path.Match(pattern, ""); err != nil {
			b.errorf(subject, "Invalid pattern", "%s pattern %q is not a valid glob.", name, pattern)
		}
	}
}

// logins validates and lowercases a list of GitHub logins, dropping
// repeats.
func (b *builder) logins(in []string, subject hcl.Range, name string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, login := range in {
		if !loginRE.MatchString(login) {
			b.errorf(subject, "Invalid login", "%s entry %q is not a GitHub login.", name, login)
			continue
		}
		l := lower(login)
		if seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return out
}

// absent reports whether an optional expression attribute was left out.
// gohcl hands back a static null for it.
func absent(expr hcl.Expression) bool {
	if expr == nil {
		return true
	}
	v, diags := expr.Value(nil)
	return !diags.HasErrors() && v.IsNull()
}

func lower(s string) string { return strings.ToLower(s) }

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// httpURL reports whether s is an absolute http or https URL with a host.
func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http")
}
