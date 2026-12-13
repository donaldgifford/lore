package activities

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/platform/github"
)

// tokenMargin is how long before its expiry an installation token stops
// being used, so no call starts with a token about to lapse.
const tokenMargin = 5 * time.Minute

// Clients builds and caches the GitHub clients the activities use: one
// App client per app block, and one read client per installation, kept
// until its token nears expiry so that activities do not mint a token
// per call. It is safe for concurrent use.
type Clients struct {
	cfg *config.Config

	mu       sync.Mutex
	apps     map[string]*github.AppClient
	installs map[int64]cached
}

type cached struct {
	client  *read.Client
	expires time.Time
}

// NewClients returns the clients for cfg's app blocks.
func NewClients(cfg *config.Config) *Clients {
	return &Clients{cfg: cfg, apps: make(map[string]*github.AppClient), installs: make(map[int64]cached)}
}

// App returns the client that acts as the app block named name.
func (g *Clients) App(name string) (*github.AppClient, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.app(name)
}

func (g *Clients) app(name string) (*github.AppClient, error) {
	if c, ok := g.apps[name]; ok {
		return c, nil
	}
	app, ok := g.cfg.App(name)
	if !ok {
		return nil, fmt.Errorf("%w: no app block named %q", github.ErrPermanent, name)
	}
	key, err := app.PrivateKey()
	if err != nil {
		return nil, err
	}
	c, err := github.NewAppClient(app.AppID, key.Bytes(), app.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("app %s: %w", name, err)
	}
	g.apps[name] = c
	return c, nil
}

// Installation returns the read client of an installation of the app
// block named app. It mints a token, with read.Permissions and nothing
// more, when it holds none or the one it holds is near expiry.
func (g *Clients) Installation(ctx context.Context, app string, installationID int64, accountType string) (*read.Client, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.installs[installationID]; ok && time.Until(c.expires) > tokenMargin {
		return c.client, nil
	}
	ac, err := g.app(app)
	if err != nil {
		return nil, err
	}
	token, expires, err := ac.Mint(ctx, installationID, read.Permissions(accountType), nil)
	if err != nil {
		return nil, err
	}
	block, _ := g.cfg.App(app)
	c, err := read.New(token, block.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("installation %d: %w", installationID, err)
	}
	g.installs[installationID] = cached{client: c, expires: expires}
	return c, nil
}

// Forget drops an installation's cached client, so the next call mints a
// fresh token.
func (g *Clients) Forget(installationID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.installs, installationID)
}
