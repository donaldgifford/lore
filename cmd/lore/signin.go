package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/seal"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
	"github.com/donaldgifford/lore/internal/visibility"
)

// sealer builds what the tokens block describes and checks that it
// works, so a wrong key, address or policy stops the role at start.
func sealer(ctx context.Context, cfg *config.Tokens, metrics seal.LoginMetrics) (seal.Sealer, error) {
	if !cfg.Configured() {
		return nil, errors.New("the api role needs a tokens block: it seals the GitHub tokens of the people who sign in")
	}
	if cfg.Transit == nil {
		key, err := cfg.Key()
		if err != nil {
			return nil, err
		}
		return seal.NewLocal(key.Bytes())
	}
	t := cfg.Transit
	client, err := seal.TransitClient(t.CAFile)
	if err != nil {
		return nil, err
	}
	var token seal.TokenSource = seal.TokenFunc(func() (string, error) {
		tok, err := t.Token()
		return tok.Reveal(), err
	})
	if k := t.Kubernetes; k != nil {
		if token, err = seal.NewKubernetesLogin(&seal.KubernetesLoginOptions{
			Address: t.Address, Mount: k.Mount, Role: k.Role, JWTFile: k.JWTFile,
			HTTPClient: client, Metrics: metrics,
		}); err != nil {
			return nil, err
		}
	}
	tr, err := seal.NewTransit(&seal.TransitOptions{
		Address: t.Address, Mount: t.Mount, Key: t.Key, Token: token, HTTPClient: client,
	})
	if err != nil {
		return nil, err
	}
	if err := tr.Check(ctx); err != nil {
		return nil, fmt.Errorf("tokens.transit: %w", err)
	}
	return tr, nil
}

// signedIn is what the api role has once sign-in is configured.
type signedIn struct {
	auth *auth.Service
	// tokens calls GitHub as a signed-in person.
	tokens *tokens.Source
	// webBase is the address of GitHub's web pages.
	webBase string
	// sealer seals the tokens: OpenBao's transit, or a key file.
	sealer seal.Sealer
}

// signIn builds the api role's sign-in: the sealer, the App's OAuth
// client, the token source, the visibility cache and the service over
// them. The cache's background refreshes are waited for on stop.
func (r *role) signIn(ctx context.Context, metrics *observability.Metrics) (*signedIn, error) {
	app, ok := r.cfg.SignInApp()
	if !ok {
		return nil, errors.New("no app to sign in with: name one with signin { app = \"...\" }")
	}
	secret, err := app.ClientSecret()
	if err != nil {
		return nil, err
	}
	oauth, err := user.NewOAuth(app.ClientID, secret.Reveal(), app.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("app %s: %w", app.Name, err)
	}
	sl, err := sealer(ctx, &r.cfg.Tokens, metrics)
	if err != nil {
		return nil, err
	}
	accounts := store.NewAccounts(r.store)
	source := tokens.New(&tokens.Options{
		Store: accounts, Sealer: sl, OAuth: oauth, App: app.Name, Endpoint: app.Endpoint, Logger: r.log,
		Metrics: metrics,
	})
	gate := auth.NewGate(r.cfg)
	cache := visibility.New(&visibility.Options{
		Store: accounts, Sets: store.NewReader(r.store), Tokens: source,
		MaxAge: r.cfg.Visibility.MaxAge, Admit: gate.Recheck, Logger: r.log, Metrics: metrics,
	})
	r.onStop(cache.Close)
	webBase, err := user.WebBase(app.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("app %s: %w", app.Name, err)
	}
	return &signedIn{
		auth: auth.New(&auth.Options{
			Config: r.cfg, OAuth: oauth, Accounts: accounts, Tokens: source, Visibility: cache,
			Endpoint: app.Endpoint, Logger: r.log,
		}),
		tokens:  source,
		webBase: webBase,
		sealer:  sl,
	}, nil
}
