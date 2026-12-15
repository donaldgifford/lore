package ingest

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/store"
)

const testConfig = `
app "home" {
  app_id           = 42
  private_key_file = "/k"
}
scope "acme" {
  app     = "home"
  exclude = ["scratch-*"]
}
`

func testCfg(t *testing.T) *config.Config {
	t.Helper()
	cfg, diags := config.Parse("lore.hcl", []byte(testConfig))
	if diags.HasErrors() {
		t.Fatalf("Parse() = %v", diags.Diagnostics)
	}
	return cfg
}

const (
	repoJSON = `"repository": {"id": 101, "name": "widgets", "full_name": "acme/widgets", "private": true,
		"default_branch": "main", "owner": {"login": "acme", "id": 1, "type": "Organization"}}`
	outOfScopeRepoJSON = `"repository": {"id": 102, "name": "scratch-pad", "owner": {"login": "acme", "id": 1}}`
	otherOwnerRepoJSON = `"repository": {"id": 103, "name": "widgets", "owner": {"login": "stranger", "id": 2}}`
	installJSON        = `"installation": {"id": 9001}`
	senderJSON         = `"sender": {"login": "alice", "id": 11, "type": "User"}`
	orgJSON            = `"organization": {"login": "acme", "id": 1}`

	pullJSON = `"pull_request": {"id": 5000, "node_id": "PR_1", "number": 7, "title": "Change", "body": "why",
		"state": "open", "draft": false, "user": {"login": "alice", "id": 11, "type": "User"},
		"created_at": "2026-06-01T12:00:00Z", "updated_at": "2026-06-01T12:30:00Z",
		"head": {"ref": "feature", "sha": "head2"}, "base": {"ref": "main", "sha": "base0"},
		"labels": [{"name": "bug", "color": "d73a4a", "description": null}],
		"assignees": [], "requested_reviewers": [{"login": "bob", "id": 12}],
		"requested_teams": [{"id": 501, "slug": "platform", "name": "Platform"}],
		"additions": 10, "deletions": 3, "changed_files": 2, "comments": 1, "review_comments": 2}`
	slimPullJSON = `"pull_request": {"number": 7, "title": "Change", "state": "open",
		"user": {"login": "alice", "id": 11}, "created_at": "2026-06-01T12:00:00Z",
		"updated_at": "2026-06-01T12:40:00Z", "head": {"ref": "feature", "sha": "head2"},
		"base": {"ref": "main", "sha": "base0"}}`
)

func payload(parts ...string) []byte {
	out := "{"
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return []byte(out + "}")
}

func action(a string) string { return fmt.Sprintf(`"action": %q`, a) }

// kinds lists the mutation kinds of a translation, in order.
func kinds(tr *Translation) []store.Kind {
	out := make([]store.Kind, 0, len(tr.Events))
	for i := range tr.Events {
		out = append(out, tr.Events[i].Mutation.Kind())
	}
	return out
}

func outboxKinds(tr *Translation) []store.OutboxKind {
	out := make([]store.OutboxKind, 0, len(tr.Outbox))
	for i := range tr.Outbox {
		out = append(out, tr.Outbox[i].Kind)
	}
	return out
}

func TestTranslateRouting(t *testing.T) {
	review := `"review": {"id": 900, "node_id": "R_1", "user": {"login": "bob", "id": 12}, "body": "ok",
		"state": "approved", "commit_id": "head2", "submitted_at": "2026-06-01T12:40:00Z"}`
	pendingReview := `"review": {"id": 900, "user": {"login": "bob", "id": 12}, "state": "pending", "submitted_at": null}`
	reviewComment := `"comment": {"id": 950, "pull_request_review_id": 900, "user": {"login": "bob", "id": 12},
		"body": "here", "path": "a.go", "side": "RIGHT", "line": 3, "diff_hunk": "@@", "commit_id": "head2",
		"created_at": "2026-06-01T12:41:00Z", "updated_at": "2026-06-01T12:41:00Z"}`
	issueComment := `"comment": {"id": 960, "user": {"login": "bob", "id": 12}, "body": "hello",
		"created_at": "2026-06-01T12:42:00Z", "updated_at": "2026-06-01T12:42:00Z"}`
	onPull := `"issue": {"number": 7, "pull_request": {"url": "x"}}`
	onIssue := `"issue": {"number": 40, "state": "open", "comments": 1,
		"created_at": "2026-06-01T12:00:00Z", "updated_at": "2026-06-01T12:42:00Z"}`
	slimIssue := `"issue": {"number": 40}`
	team := `"team": {"id": 501, "slug": "platform", "name": "Platform"}`

	tests := []struct {
		name       string
		event      string
		body       []byte
		wantKinds  []store.Kind
		wantOutbox []store.OutboxKind
	}{
		{
			name: "pull request opened", event: "pull_request",
			body:       payload(action("opened"), pullJSON, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindThreadHinted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "review submitted", event: "pull_request_review",
			body:       payload(action("submitted"), review, slimPullJSON, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindThreadHinted, store.KindEntryUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "a pending review is not an entry", event: "pull_request_review",
			body:       payload(action("submitted"), pendingReview, slimPullJSON, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindThreadHinted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "review comment created", event: "pull_request_review_comment",
			body:       payload(action("created"), reviewComment, slimPullJSON, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindThreadHinted, store.KindEntryUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "review comment deleted", event: "pull_request_review_comment",
			body:       payload(action("deleted"), reviewComment, slimPullJSON, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindThreadHinted, store.KindEntryDeleted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "comment on a pull request", event: "issue_comment",
			body:       payload(action("created"), issueComment, onPull, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindEntryUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "comment on a pull request deleted", event: "issue_comment",
			body:       payload(action("deleted"), issueComment, onPull, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindEntryDeleted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "comment on an issue", event: "issue_comment",
			body:      payload(action("created"), issueComment, onIssue, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindThreadHinted, store.KindEntryUpserted},
		},
		{
			name: "comment on an issue deleted", event: "issue_comment",
			body:      payload(action("deleted"), issueComment, onIssue, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindThreadHinted, store.KindEntryDeleted},
		},
		{
			name: "comment on an issue the payload does not show", event: "issue_comment",
			body:       payload(action("created"), issueComment, slimIssue, repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindEntryUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "issue opened", event: "issues",
			body:      payload(action("opened"), onIssue, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindThreadHinted},
		},
		{
			name: "label renamed", event: "label",
			body: payload(action("edited"), `"label": {"name": "defect", "color": "d73a4a"}`,
				`"changes": {"name": {"from": "bug"}}`, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindLabelUpserted},
		},
		{
			name: "label deleted", event: "label",
			body:      payload(action("deleted"), `"label": {"name": "bug"}`, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindLabelDeleted},
		},
		{
			name: "check suite", event: "check_suite",
			body: payload(action("completed"), `"check_suite": {"head_sha": "head2", "pull_requests": [{"number": 7}, {"number": 8}]}`,
				repoJSON, installJSON, senderJSON),
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread, store.OutboxSyncThread},
		},
		{
			name: "check run", event: "check_run",
			body: payload(action("completed"), `"check_run": {"pull_requests": [{"number": 7}]}`,
				repoJSON, installJSON, senderJSON),
			wantOutbox: []store.OutboxKind{store.OutboxSyncThread},
		},
		{
			name: "commit status", event: "status",
			body:       payload(`"sha": "head2"`, `"state": "success"`, repoJSON, installJSON, senderJSON),
			wantOutbox: []store.OutboxKind{store.OutboxSyncHead},
		},
		{
			name: "installation created", event: "installation",
			body: payload(action("created"), `"installation": {"id": 9001, "app_id": 42,
				"account": {"login": "acme", "id": 1, "type": "Organization"}, "repository_selection": "all"}`, senderJSON),
			wantKinds:  []store.Kind{store.KindInstallationUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxReconcileInstallation},
		},
		{
			name: "installation deleted", event: "installation",
			body:      payload(action("deleted"), `"installation": {"id": 9001, "account": {"login": "acme", "id": 1}}`, senderJSON),
			wantKinds: []store.Kind{store.KindInstallationRemoved},
		},
		{
			name: "repositories added", event: "installation_repositories",
			body:       payload(action("added"), installJSON, senderJSON),
			wantOutbox: []store.OutboxKind{store.OutboxReconcileInstallation},
		},
		{
			name: "repository privatized", event: "repository",
			body:       payload(action("privatized"), repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindRepoUpserted},
			wantOutbox: []store.OutboxKind{store.OutboxReconcileInstallation},
		},
		{
			name: "repository deleted", event: "repository",
			body:       payload(action("deleted"), repoJSON, installJSON, senderJSON),
			wantKinds:  []store.Kind{store.KindRepoRemoved},
			wantOutbox: []store.OutboxKind{store.OutboxReconcileInstallation},
		},
		{
			name: "team created", event: "team",
			body:      payload(action("created"), team, orgJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindTeamUpserted},
		},
		{
			name: "team deleted", event: "team",
			body:      payload(action("deleted"), team, orgJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindTeamDeleted},
		},
		{
			name: "team added to a repository is noted", event: "team",
			body:      payload(action("added_to_repository"), team, orgJSON, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindNoted},
		},
		{
			name: "team membership added", event: "membership",
			body: payload(action("added"), `"scope": "team"`, team, `"member": {"login": "bob", "id": 12}`,
				orgJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindTeamMemberChanged},
		},
		{
			name: "collaborator added is noted", event: "member",
			body:      payload(action("added"), `"member": {"login": "bob", "id": 12}`, repoJSON, installJSON, senderJSON),
			wantKinds: []store.Kind{store.KindNoted},
		},
		{
			name: "a repository out of scope", event: "pull_request",
			body: payload(action("opened"), pullJSON, outOfScopeRepoJSON, installJSON, senderJSON),
		},
		{
			name: "an owner with no scope block", event: "issue_comment",
			body: payload(action("created"), issueComment, onPull, otherOwnerRepoJSON, installJSON, senderJSON),
		},
		{
			name: "an event lore does not take", event: "star",
			body: payload(action("created"), repoJSON, installJSON, senderJSON),
		},
	}

	tr := NewTranslator(testCfg(t))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &Meta{GUID: "guid-1", Event: tt.event, App: "home", ReceivedAt: time.Unix(1_800_000_000, 0)}
			got, err := tr.Translate(meta, tt.body)
			if err != nil {
				t.Fatalf("Translate(%s) = %v", tt.event, err)
			}
			if k := kinds(&got); !slices.Equal(k, tt.wantKinds) {
				t.Errorf("Translate(%s) events = %v, want %v", tt.event, k, tt.wantKinds)
			}
			if o := outboxKinds(&got); !slices.Equal(o, tt.wantOutbox) {
				t.Errorf("Translate(%s) outbox = %v, want %v", tt.event, o, tt.wantOutbox)
			}
			for i := range got.Events {
				e := &got.Events[i]
				if e.Source != store.SourceWebhook || !e.ObservedAt.Equal(meta.ReceivedAt) || e.ActorLogin != "alice" || e.Key == "" {
					t.Errorf("Translate(%s) event %d = source %s, observed %v, actor %q, key %q; want a webhook event by alice",
						tt.event, i, e.Source, e.ObservedAt, e.ActorLogin, e.Key)
				}
			}
		})
	}
}

func TestTranslatePullRequest(t *testing.T) {
	tr := NewTranslator(testCfg(t))
	meta := &Meta{GUID: "guid-1", Event: "pull_request", App: "home", ReceivedAt: time.Unix(1_800_000_000, 0)}

	tests := []struct {
		name         string
		body         []byte
		wantState    string
		wantActivity store.Activity
		wantHeadTime bool
	}{
		{
			name:         "synchronize moves the head",
			body:         payload(action("synchronize"), pullJSON, repoJSON, installJSON, senderJSON),
			wantState:    store.StateOpen,
			wantActivity: store.Activity{Kind: "head_changed", Subject: "head2"},
			wantHeadTime: true,
		},
		{
			name:         "labeled names the label",
			body:         payload(action("labeled"), pullJSON, `"label": {"name": "bug"}`, repoJSON, installJSON, senderJSON),
			wantState:    store.StateOpen,
			wantActivity: store.Activity{Kind: "labeled", Subject: "bug"},
		},
		{
			name: "review requested of a team",
			body: payload(action("review_requested"), pullJSON, `"requested_team": {"id": 501, "slug": "platform"}`,
				repoJSON, installJSON, senderJSON),
			wantState:    store.StateOpen,
			wantActivity: store.Activity{Kind: "review_requested", Subject: "platform"},
		},
		{
			name: "closed by a merge",
			body: payload(action("closed"), `"pull_request": {"number": 7, "state": "closed", "merged": true,
				"merged_at": "2026-06-01T13:00:00Z", "updated_at": "2026-06-01T13:00:00Z",
				"created_at": "2026-06-01T12:00:00Z", "head": {"sha": "head2"}, "base": {"sha": "base0"}}`,
				repoJSON, installJSON, senderJSON),
			wantState:    store.StateMerged,
			wantActivity: store.Activity{Kind: "merged"},
		},
		{
			name: "closed without a merge",
			body: payload(action("closed"), `"pull_request": {"number": 7, "state": "closed", "merged": false,
				"updated_at": "2026-06-01T13:00:00Z", "created_at": "2026-06-01T12:00:00Z",
				"head": {"sha": "head2"}, "base": {"sha": "base0"}}`, repoJSON, installJSON, senderJSON),
			wantState:    store.StateClosed,
			wantActivity: store.Activity{Kind: "closed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tr.Translate(meta, tt.body)
			if err != nil {
				t.Fatalf("Translate() = %v", err)
			}
			if len(got.Events) != 1 {
				t.Fatalf("Translate() returned %d events, want 1", len(got.Events))
			}
			hint, ok := got.Events[0].Mutation.(*store.ThreadHinted)
			if !ok {
				t.Fatalf("Translate() mutation = %T, want *store.ThreadHinted", got.Events[0].Mutation)
			}
			if hint.RepoID != 101 || hint.Number != 7 || hint.State != tt.wantState {
				t.Errorf("hint = repo %d #%d %s, want repo 101 #7 %s", hint.RepoID, hint.Number, hint.State, tt.wantState)
			}
			if len(hint.Activity) != 1 || hint.Activity[0] != tt.wantActivity {
				t.Errorf("hint.Activity = %+v, want [%+v]", hint.Activity, tt.wantActivity)
			}
			if got := hint.HeadChangedAt != nil; got != tt.wantHeadTime {
				t.Errorf("hint.HeadChangedAt set = %t, want %t", got, tt.wantHeadTime)
			}
		})
	}

	// The full payload fills the sets and the counts.
	got, err := tr.Translate(meta, payload(action("edited"), pullJSON, repoJSON, installJSON, senderJSON))
	if err != nil {
		t.Fatalf("Translate() = %v", err)
	}
	hint, ok := got.Events[0].Mutation.(*store.ThreadHinted)
	if !ok {
		t.Fatalf("Translate() mutation = %T, want *store.ThreadHinted", got.Events[0].Mutation)
	}
	if hint.Labels == nil || len(*hint.Labels) != 1 || hint.ReviewRequests == nil || len(*hint.ReviewRequests) != 2 {
		t.Errorf("hint sets = labels %v, review requests %v; want 1 label and 2 requests", hint.Labels, hint.ReviewRequests)
	}
	if hint.CommentsCount == nil || *hint.CommentsCount != 3 {
		t.Errorf("hint.CommentsCount = %v, want 3", hint.CommentsCount)
	}
	if got.InstallationID != 9001 || got.RepoID != 101 || got.Action != "edited" {
		t.Errorf("Translation = installation %d, repo %d, action %q; want 9001, 101, edited",
			got.InstallationID, got.RepoID, got.Action)
	}
}

func TestTranslateIssues(t *testing.T) {
	tr := NewTranslator(testCfg(t))
	meta := &Meta{GUID: "guid-1", Event: "issues", App: "home", ReceivedAt: time.Unix(1_800_000_000, 0)}
	closed := `"issue": {"number": 40, "node_id": "I_40", "title": "It breaks", "body": "steps", "state": "closed",
		"state_reason": "not_planned", "user": {"login": "carol", "id": 13}, "comments": 2,
		"labels": [{"name": "bug", "color": "d73a4a"}], "assignees": [{"login": "bob", "id": 12}],
		"created_at": "2026-06-01T12:00:00Z", "updated_at": "2026-06-01T13:00:00Z", "closed_at": "2026-06-01T13:00:00Z"}`

	got, err := tr.Translate(meta, payload(action("closed"), closed, repoJSON, installJSON, senderJSON))
	if err != nil {
		t.Fatalf("Translate() = %v", err)
	}
	if len(got.Events) != 1 || len(got.Outbox) != 0 {
		t.Fatalf("Translate() = %d events, %d outbox items; want one hint and no sync", len(got.Events), len(got.Outbox))
	}
	hint, ok := got.Events[0].Mutation.(*store.ThreadHinted)
	if !ok {
		t.Fatalf("Translate() mutation = %T, want *store.ThreadHinted", got.Events[0].Mutation)
	}
	if !hint.IsIssue() || hint.State != store.StateClosed || hint.StateReason != "not_planned" || hint.ClosedAt == nil {
		t.Errorf("hint = %+v, want a closed issue, not planned", hint.Thread)
	}
	if hint.Labels == nil || len(*hint.Labels) != 1 || hint.Assignees == nil || len(*hint.Assignees) != 1 ||
		hint.CommentsCount == nil || *hint.CommentsCount != 2 {
		t.Errorf("hint sets = labels %v, assignees %v, comments %v; want one, one and 2", hint.Labels, hint.Assignees, hint.CommentsCount)
	}
	if want := (store.Activity{Kind: "closed"}); len(hint.Activity) != 1 || hint.Activity[0] != want {
		t.Errorf("hint.Activity = %+v, want [%+v]", hint.Activity, want)
	}

	labeled := payload(action("labeled"), closed, `"label": {"name": "bug"}`, repoJSON, installJSON, senderJSON)
	got, err = tr.Translate(meta, labeled)
	if err != nil {
		t.Fatal(err)
	}
	if hint, ok := got.Events[0].Mutation.(*store.ThreadHinted); !ok || len(hint.Activity) != 1 || hint.Activity[0].Subject != "bug" {
		t.Errorf("labeled hint = %+v, want the label named", got.Events[0].Mutation)
	}
}

func TestTranslateErrors(t *testing.T) {
	tr := NewTranslator(testCfg(t))
	tests := []struct {
		name  string
		event string
		body  []byte
	}{
		{"not JSON", "pull_request", []byte(`<html>`)},
		{"no pull request object", "pull_request", payload(action("opened"), repoJSON, installJSON)},
		{"no review object", "pull_request_review", payload(action("submitted"), slimPullJSON, repoJSON, installJSON)},
		{"no label object", "label", payload(action("created"), repoJSON, installJSON)},
		{"no sha", "status", payload(repoJSON, installJSON)},
		{"no installation id", "installation_repositories", payload(action("added"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &Meta{GUID: "guid-1", Event: tt.event, App: "home", ReceivedAt: time.Unix(1_800_000_000, 0)}
			if _, err := tr.Translate(meta, tt.body); err == nil {
				t.Errorf("Translate(%s) = nil, want an error", tt.event)
			}
		})
	}
}
