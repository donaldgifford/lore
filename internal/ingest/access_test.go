package ingest

import (
	"fmt"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/store"
)

func TestAccess(t *testing.T) {
	cfg, diags := config.Parse("lore.hcl", []byte(`
app "home" {
  app_id           = 1
  private_key_file = "/k.pem"
}
scope "acme" {
  app = "home"
}
`))
	if diags.HasErrors() {
		t.Fatalf("config: %v", diags.Diagnostics)
	}
	const repo = `"repository": {"id": 10, "name": "api", "owner": {"login": "acme", "id": 9000}}`
	const org = `"organization": {"login": "acme", "id": 9000}`
	const team = `"team": {"id": 40, "slug": "core", "name": "Core"}`
	tests := []struct {
		event string
		body  string
		want  store.AccessEffect
	}{
		{
			event: "github_app_authorization",
			body:  `{"action": "revoked", "sender": {"login": "bob", "id": 2}}`,
			want:  store.AccessEffect{Revoke: []int64{2}},
		},
		{event: "github_app_authorization", body: `{"action": "revoked"}`},
		{
			event: "member",
			body:  `{"action": "added", "member": {"login": "bob", "id": 2}, ` + repo + `}`,
			want:  store.AccessEffect{StaleUsers: []int64{2}},
		},
		{
			event: "member",
			body:  `{"action": "removed", "member": {"login": "bob", "id": 2}, ` + repo + `}`,
			want:  store.AccessEffect{StaleUsers: []int64{2}},
		},
		{
			event: "membership", body: `{"action": "removed", "scope": "team", "member": {"login": "bob", "id": 2}, ` + team + `, ` + org + `}`,
			want: store.AccessEffect{StaleUsers: []int64{2}},
		},
		{
			event: "organization", body: `{"action": "member_removed", "membership": {"user": {"login": "bob", "id": 2}}, ` + org + `}`,
			want: store.AccessEffect{StaleUsers: []int64{2}},
		},
		{event: "organization", body: `{"action": "member_added", "membership": {"user": {"login": "bob", "id": 2}}, ` + org + `}`},
		{event: "team_add", body: `{` + team + `, ` + repo + `, ` + org + `}`, want: store.AccessEffect{StaleAll: true}},
		{event: "team", body: `{"action": "added_to_repository", ` + team + `, ` + repo + `, ` + org + `}`, want: store.AccessEffect{StaleAll: true}},
		{
			event: "team", body: `{"action": "removed_from_repository", ` + team + `, ` + repo + `, ` + org + `}`,
			want: store.AccessEffect{StaleRepos: []int64{10}},
		},
		{
			event: "team",
			body:  `{"action": "edited", "changes": {"repository": {"permissions": {"from": {"push": true}}}}, ` + team + `, ` + repo + `, ` + org + `}`,
			want:  store.AccessEffect{StaleRepos: []int64{10}},
		},
		{event: "team", body: `{"action": "edited", "changes": {"name": {"from": "old"}}, ` + team + `, ` + org + `}`},
		{event: "team", body: `{"action": "deleted", ` + team + `, ` + org + `}`, want: store.AccessEffect{StaleAll: true}},
		{event: "team", body: `{"action": "created", ` + team + `, ` + org + `}`},
		{event: "repository", body: `{"action": "privatized", ` + repo + `}`, want: store.AccessEffect{StaleAll: true}},
		{event: "repository", body: `{"action": "transferred", ` + repo + `}`, want: store.AccessEffect{StaleAll: true}},
		{event: "repository", body: `{"action": "renamed", ` + repo + `}`},
		{
			event: "installation_repositories",
			body:  `{"action": "removed", "installation": {"id": 100}, "repositories_removed": [{"id": 10}, {"id": 11}], "repositories_added": []}`,
			want:  store.AccessEffect{StaleRepos: []int64{10, 11}},
		},
		{
			event: "installation_repositories",
			body:  `{"action": "added", "installation": {"id": 100}, "repositories_added": [{"id": 12}], "repositories_removed": []}`,
			want:  store.AccessEffect{StaleAll: true},
		},
		{event: "pull_request", body: `{"action": "opened", ` + repo + `}`},
	}
	tr := NewTranslator(cfg)
	for i, tt := range tests {
		t.Run(fmt.Sprintf("%d %s", i, tt.event), func(t *testing.T) {
			meta := &Meta{GUID: "g", Event: tt.event, App: "home", ReceivedAt: time.Unix(1700000000, 0)}
			// Whatever the handler makes of the payload, the effect on
			// access stands.
			out, _ := tr.Translate(meta, []byte(tt.body))
			if got, want := fmt.Sprintf("%+v", out.Access), fmt.Sprintf("%+v", tt.want); got != want {
				t.Errorf("Translate(%s).Access = %s, want %s", tt.body, got, want)
			}
		})
	}
}
