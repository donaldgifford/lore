package fakegithub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// App is a further GitHub App the fake serves beside the default one,
// with its own webhook secret. An installation belongs to it by its
// AppID. The fake tells Apps apart by the App JWT's issuer; it checks no
// signature, so every App shares PEM.
type App struct {
	ID            int64
	WebhookSecret string
}

// AddApp serves app beside the default App. It lists, and mints tokens
// for, only the installations whose AppID is its id.
func (s *Server) AddApp(app App) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apps[app.ID] = app
}

// SetAppID sets the default App's id: the issuer its JWT must carry and
// the X-GitHub-Hook-Installation-Target-ID of its deliveries. The default
// is 1.
func (s *Server) SetAppID(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appID = id
}

// AsApp sends a delivery as App id: its target id and webhook secret.
func AsApp(id int64) DeliverOption { return func(o *deliverOptions) { o.app = id } }

// appFor is the App that signed r's JWT: the default App or an added one.
// It is false when the request carries no JWT or the issuer is neither.
func (s *Server) appFor(r *http.Request) (int64, bool) {
	iss := jwtIssuer(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.apps[iss]; ok || (iss != 0 && iss == s.appID) {
		return iss, true
	}
	return 0, false
}

// appSecretLocked is the webhook secret and target id a delivery as App
// id uses; 0 is the default App. s.mu is held.
func (s *Server) appSecretLocked(id int64) (secret string, appID int64) {
	if app, ok := s.apps[id]; ok && id != 0 {
		return app.WebhookSecret, app.ID
	}
	return s.webhookSecret, s.appID
}

// jwtIssuer is the App id in r's App JWT, or 0. ghinstallation sends
// it as a string; a number is accepted too.
func jwtIssuer(r *http.Request) int64 {
	parts := strings.Split(bearer(r), ".")
	if len(parts) != 3 {
		return 0
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Iss json.RawMessage `json:"iss"`
	}
	if json.Unmarshal(body, &claims) != nil {
		return 0
	}
	iss := strings.Trim(string(claims.Iss), `"`)
	id, err := strconv.ParseInt(iss, 10, 64)
	if err != nil {
		return 0
	}
	return id
}
