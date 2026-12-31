package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

const (
	head     = "d31467b0000000000000000000000000000000aa"
	approved = gitHubApproved
)

// fakeReview records what it was asked and answers with what it holds.
type fakeReview struct {
	err      error
	pull     service.Pull
	diff     service.Diff
	comments []store.ReviewComment
	draft    service.Draft

	ref    service.PullRef
	head   string
	body   string
	saved  []store.DraftComment
	path   string
	viewed bool
	asker  auth.Principal

	sent      service.Sent
	review    *service.ReviewInput
	requestID string
}

func (f *fakeReview) Pull(_ context.Context, p auth.Principal, ref service.PullRef) (*service.Pull, error) {
	f.asker, f.ref = p, ref
	return &f.pull, f.err
}

func (f *fakeReview) Diff(_ context.Context, _ auth.Principal, ref service.PullRef) (*service.Diff, error) {
	f.ref = ref
	return &f.diff, f.err
}

func (f *fakeReview) Comments(_ context.Context, _ auth.Principal, ref service.PullRef) ([]store.ReviewComment, error) {
	f.ref = ref
	return f.comments, f.err
}

func (f *fakeReview) Draft(_ context.Context, _ auth.Principal, ref service.PullRef, headSHA string) (*service.Draft, error) {
	f.ref, f.head = ref, headSHA
	return &f.draft, f.err
}

func (f *fakeReview) SaveDraft(
	_ context.Context, _ auth.Principal, ref service.PullRef, headSHA, body string, comments []store.DraftComment,
) (*service.Draft, error) {
	f.ref, f.head, f.body, f.saved = ref, headSHA, body, comments
	return &service.Draft{Draft: store.Draft{Body: body, Comments: comments}, HeadSHA: headSHA}, f.err
}

func (f *fakeReview) SetViewed(
	_ context.Context, _ auth.Principal, ref service.PullRef, headSHA, path string, viewed bool,
) ([]string, error) {
	f.ref, f.head, f.path, f.viewed = ref, headSHA, path, viewed
	return []string{path}, f.err
}

func (f *fakeReview) SubmitReview(
	_ context.Context, _ auth.Principal, ref service.PullRef, in *service.ReviewInput,
) (*service.Sent, error) {
	f.ref, f.review = ref, in
	return &f.sent, f.err
}

func (f *fakeReview) Comment(_ context.Context, _ auth.Principal, ref service.PullRef, body, requestID string) (*service.Sent, error) {
	f.ref, f.body, f.requestID = ref, body, requestID
	return &f.sent, f.err
}

func reviewServer(review Review) http.Handler {
	return NewServer(&Options{Auth: new(signedIn), Review: review}).Handler()
}

const pullPath = BasePath + "/repos/acme/api/pulls/418"

var wantRef = service.PullRef{Owner: "acme", Repo: "api", Number: 418}

func TestGetPull(t *testing.T) {
	pushed := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("x", 3600))
	review := &fakeReview{pull: service.Pull{
		PullRecord: store.PullRecord{
			RepoID: 10, Owner: "acme", Repo: "api", Number: 418, Title: "fix: it", Body: "why", State: "open",
			AuthorLogin: "renovate[bot]", AuthorIsBot: true, BaseRef: "main", BaseSHA: "ba5e", HeadRef: "fix", HeadSHA: head,
			HeadChangedAt: &pushed, ChecksState: "FAILURE", ReviewDecision: "REVIEW_REQUIRED",
			Labels: []store.InboxLabel{{Name: "bug", Color: "d73a4a"}}, Additions: 3, Deletions: 1, ChangedFiles: 2,
			CreatedAt: pushed, UpdatedAt: pushed,
		},
		IsAuthor: true, URL: "https://github.com/acme/api/pull/418",
	}}
	rec := do(t, reviewServer(review), http.MethodGet, pullPath, goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET pull = %d %s, want 200", rec.Code, rec.Body)
	}
	var got gen.Pull
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if review.ref != wantRef {
		t.Errorf("the service was asked for %+v, want %+v", review.ref, wantRef)
	}
	if id, ok := review.asker.UserID(); !ok || id != 7 {
		t.Errorf("the service was asked for user %d, want the session's 7", id)
	}
	if got.Title != "fix: it" || got.Body != "why" || !got.IsAuthor || !got.Author.Bot || got.HeadSha != head || got.BaseRef != "main" {
		t.Errorf("GET pull = %+v", got)
	}
	if got.Checks != gen.PullChecksFailing || got.ReviewDecision != gen.PullReviewDecisionReviewRequired {
		t.Errorf("GET pull checks %s, decision %s, want failing and review_required", got.Checks, got.ReviewDecision)
	}
	if got.HeadChangedAt == nil || got.HeadChangedAt.Location() != time.UTC || len(got.Labels) != 1 {
		t.Errorf("GET pull head changed at %v with labels %v, want UTC and one label", got.HeadChangedAt, got.Labels)
	}
	if got.ViewerReview != nil || strings.Contains(rec.Body.String(), "viewer_review") {
		t.Errorf("GET pull names a review of the caller's (%s), and they have none", rec.Body)
	}
}

func TestGetPullNamesTheCallersOwnReview(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("x", 3600))
	for state, want := range map[string]gen.ViewerReviewState{
		store.ReviewApproved:         gen.ViewerReviewStateApproved,
		store.ReviewChangesRequested: gen.ViewerReviewStateChangesRequested,
		store.ReviewCommented:        gen.ViewerReviewStateCommented,
	} {
		review := &fakeReview{pull: service.Pull{
			PullRecord: store.PullRecord{HeadSHA: head, State: "open"},
			Mine:       &store.ViewerReview{State: state, CommitSHA: head, SubmittedAt: at},
		}}
		rec := do(t, reviewServer(review), http.MethodGet, pullPath, goodSession, "")
		var got gen.Pull
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		mine := got.ViewerReview
		if mine == nil || mine.State != want || mine.CommitSha != head || !mine.SubmittedAt.Equal(at) || mine.SubmittedAt.Location() != time.UTC {
			t.Errorf("GET pull with the caller's %s review = %+v, want %s at the head, in UTC", state, mine, want)
		}
	}
}

func TestGetDiff(t *testing.T) {
	review := &fakeReview{diff: service.Diff{
		BaseSHA: "ba5e", HeadSHA: head, Patch: "diff --git a/a b/a\n", Partial: true, MoreFiles: true,
		Omitted: []service.OmittedFile{{Path: "big.bin", Status: "modified", Additions: 9}},
		URL:     "https://github.com/acme/api/pull/418/files",
	}}
	rec := do(t, reviewServer(review), http.MethodGet, pullPath+"/diff", goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET diff = %d %s, want 200", rec.Code, rec.Body)
	}
	var got gen.Diff
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Partial || !got.MoreFiles || got.Patch != review.diff.Patch || len(got.Omitted) != 1 || got.Omitted[0].Path != "big.bin" {
		t.Errorf("GET diff = %+v", got)
	}
	whole := &fakeReview{}
	if rec := do(t, reviewServer(whole), http.MethodGet, pullPath+"/diff", goodSession, ""); !strings.Contains(rec.Body.String(), `"omitted":[]`) {
		t.Errorf("GET diff with nothing omitted = %s, want an empty list", rec.Body)
	}
}

func TestListReviewComments(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	review := &fakeReview{comments: []store.ReviewComment{
		{
			ID:           1,
			AuthorLogin:  "bob",
			Body:         "why?",
			Path:         "a.go",
			Side:         "RIGHT",
			Line:         12,
			OriginalLine: 12,
			DiffHunk:     "@@",
			CreatedAt:    at,
			UpdatedAt:    at,
		},
		{ID: 2, AuthorLogin: "alice", Body: "because", Path: "a.go", Side: "RIGHT", Line: 12, InReplyToID: 1, CreatedAt: at, UpdatedAt: at},
		{
			ID:           3,
			AuthorLogin:  "bob",
			Body:         "old",
			Path:         "b.go",
			Side:         "LEFT",
			OriginalLine: 4,
			StartLine:    2,
			StartSide:    "LEFT",
			CreatedAt:    at,
			UpdatedAt:    at,
		},
	}}
	rec := do(t, reviewServer(review), http.MethodGet, pullPath+"/comments", goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET comments = %d %s, want 200", rec.Code, rec.Body)
	}
	var got gen.ReviewCommentList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 3 {
		t.Fatalf("GET comments has %d items, want 3", len(got.Items))
	}
	first, reply, outdated := got.Items[0], got.Items[1], got.Items[2]
	if first.Line == nil || *first.Line != 12 || first.Outdated || first.InReplyToId != nil || first.Side != gen.RIGHT {
		t.Errorf("the first comment = %+v, want line 12 on the right, current", first)
	}
	if reply.InReplyToId == nil || *reply.InReplyToId != 1 {
		t.Errorf("the reply answers %v, want 1", reply.InReplyToId)
	}
	if outdated.Line != nil || !outdated.Outdated || outdated.OriginalLine == nil || *outdated.OriginalLine != 4 || outdated.StartSide == nil {
		t.Errorf("the outdated comment = %+v, want no line, original line 4", outdated)
	}
}

func TestDraftOperations(t *testing.T) {
	review := new(fakeReview)
	h := reviewServer(review)

	rec := do(t, h, http.MethodGet, pullPath+"/draft?head_sha="+head, goodSession, "")
	if rec.Code != http.StatusOK || review.head != head {
		t.Fatalf("GET draft = %d %s for head %q, want 200 for %s", rec.Code, rec.Body, review.head, head)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"comments":[]`) || !strings.Contains(body, `"viewed":[]`) ||
		strings.Contains(body, "updated_at") {
		t.Errorf("GET draft of nothing = %s, want empty lists and no updated_at", body)
	}

	in := fmt.Sprintf(`{"head_sha":%q,"body":"lgtm","comments":[
		{"id":"c1","path":"a.go","side":"RIGHT","line":3,"body":"nit"},
		{"id":"c2","path":"a.go","side":"LEFT","line":9,"start_line":7,"start_side":"LEFT","body":"range"}]}`, head)
	rec = do(t, h, http.MethodPut, pullPath+"/draft", goodSession, in)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT draft = %d %s, want 200", rec.Code, rec.Body)
	}
	want := []store.DraftComment{
		{ID: "c1", Path: "a.go", Side: "RIGHT", Line: 3, Body: "nit"},
		{ID: "c2", Path: "a.go", Side: "LEFT", Line: 9, StartLine: 7, StartSide: "LEFT", Body: "range"},
	}
	if review.body != "lgtm" || review.head != head || len(review.saved) != 2 || review.saved[0] != want[0] || review.saved[1] != want[1] {
		t.Errorf("the service was asked to save %q %+v at %s", review.body, review.saved, review.head)
	}
	var got gen.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Comments) != 2 || got.Comments[1].StartLine == nil || *got.Comments[1].StartLine != 7 || got.Comments[0].StartLine != nil {
		t.Errorf("PUT draft answered %+v", got)
	}

	rec = do(t, h, http.MethodPut, pullPath+"/viewed", goodSession, fmt.Sprintf(`{"head_sha":%q,"path":"a.go","viewed":true}`, head))
	if rec.Code != http.StatusOK || review.path != "a.go" || !review.viewed || !strings.Contains(rec.Body.String(), `"viewed":["a.go"]`) {
		t.Errorf("PUT viewed = %d %s, asked for %q %t", rec.Code, rec.Body, review.path, review.viewed)
	}
}

func TestReviewFailures(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   Code
		detail string
	}{
		{
			name:   "not found or not visible",
			err:    store.ErrNotFound,
			status: http.StatusNotFound,
			code:   CodeNotFound,
			detail: "there is no such pull request",
		},
		{
			name: "invalid", err: fmt.Errorf("%w: head_sha is not a commit id", service.ErrInvalid),
			status: http.StatusBadRequest, code: CodeBadRequest, detail: "head_sha is not a commit id",
		},
		{name: "not a person", err: service.ErrNotAPerson, status: http.StatusForbidden, code: CodeForbidden},
		{name: "rate limited", err: &github.RateLimitedError{}, status: http.StatusTooManyRequests, code: CodeRateLimited},
		{name: "revoked", err: auth.ErrNoSession, status: http.StatusUnauthorized, code: CodeUnauthenticated},
		{name: "anything else", err: errors.New("pq: secret detail"), status: http.StatusServiceUnavailable, code: CodeUnavailable},
	}
	calls := []struct{ method, path, body string }{
		{http.MethodGet, pullPath, ""},
		{http.MethodGet, pullPath + "/diff", ""},
		{http.MethodGet, pullPath + "/comments", ""},
		{http.MethodGet, pullPath + "/draft?head_sha=" + head, ""},
		{http.MethodPut, pullPath + "/draft", `{"head_sha":"` + head + `","body":"","comments":[]}`},
		{http.MethodPut, pullPath + "/viewed", `{"head_sha":"` + head + `","path":"a","viewed":true}`},
		{http.MethodPost, pullPath + "/reviews", `{"head_sha":"` + head + `","event":"APPROVE","body":"","comments":[]}`},
		{http.MethodPost, pullPath + "/conversation", `{"body":"hello"}`},
	}
	for _, tt := range tests {
		for _, c := range calls {
			t.Run(tt.name+" "+c.method+" "+c.path, func(t *testing.T) {
				rec := do(t, reviewServer(&fakeReview{err: tt.err}), c.method, c.path, goodSession, c.body)
				var got gen.Problem
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("%d %s is not a problem: %v", rec.Code, rec.Body, err)
				}
				if rec.Code != tt.status || got.Code != string(tt.code) {
					t.Errorf("= %d %s, want %d %s", rec.Code, got.Code, tt.status, tt.code)
				}
				if tt.detail != "" && (got.Detail == nil || *got.Detail != tt.detail) {
					t.Errorf("detail = %v, want %q", got.Detail, tt.detail)
				}
				if strings.Contains(rec.Body.String(), "secret detail") {
					t.Errorf("the answer repeats an internal error: %s", rec.Body)
				}
			})
		}
	}
}

func TestReviewNeedsASessionAndAService(t *testing.T) {
	if rec := do(t, reviewServer(new(fakeReview)), http.MethodGet, pullPath, "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET pull with no session = %d, want 401", rec.Code)
	}
	if rec := do(t, reviewServer(nil), http.MethodGet, pullPath+"/diff", goodSession, ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET diff with no review service = %d, want 503", rec.Code)
	}
	if rec := do(
		t,
		reviewServer(new(fakeReview)),
		http.MethodGet,
		BasePath+"/repos/acme/api/pulls/x",
		goodSession,
		"",
	); rec.Code != http.StatusBadRequest {
		t.Errorf("GET pull x = %d, want 400", rec.Code)
	}
}

func TestSubmitReview(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("x", 3600))
	review := &fakeReview{sent: service.Sent{ID: 55, URL: "https://github.com/acme/api/pull/418#pullrequestreview-55", State: approved, At: at}}
	body := `{"head_sha":"` + head + `","event":"APPROVE","body":"Looks right.","comments":[
		{"id":"c1","path":"a.go","side":"RIGHT","line":12,"start_line":10,"start_side":"RIGHT","body":"Why?"}]}`
	rec := do(t, reviewServer(review), http.MethodPost, pullPath+"/reviews", goodSession, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST reviews = %d %s, want 201", rec.Code, rec.Body)
	}
	var got gen.Sent
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Id != 55 || got.State == nil || *got.State != approved || got.At.Location() != time.UTC || got.Url == "" {
		t.Errorf("POST reviews = %+v, want review 55, approved, in UTC, with its page", got)
	}
	in := review.review
	if review.ref != wantRef || in.HeadSHA != head || in.Event != "APPROVE" || in.Body != "Looks right." || in.RequestID == "" {
		t.Errorf("the service was asked for %+v of %+v, want an approval of %s with the request's id", in, review.ref, head)
	}
	want := store.DraftComment{ID: "c1", Path: "a.go", Side: "RIGHT", Line: 12, StartLine: 10, StartSide: "RIGHT", Body: "Why?"}
	if len(in.Comments) != 1 || in.Comments[0] != want {
		t.Errorf("the service was given comments %+v, want %+v", in.Comments, want)
	}
}

func TestComment(t *testing.T) {
	review := &fakeReview{sent: service.Sent{ID: 9, URL: "https://github.com/acme/api/pull/418#issuecomment-9", At: time.Now()}}
	rec := do(t, reviewServer(review), http.MethodPost, pullPath+"/conversation", goodSession, `{"body":"Thanks."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST conversation = %d %s, want 201", rec.Code, rec.Body)
	}
	var got gen.Sent
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Id != 9 || got.State != nil || review.body != "Thanks." || review.ref != wantRef || review.requestID == "" {
		t.Errorf("POST conversation = %+v after asking for %q of %+v", got, review.body, review.ref)
	}
}

// TestActionRefusals: what stops an action is told apart, and GitHub's
// own refusal is passed on in its words with its status.
func TestActionRefusals(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   Code
		detail string
	}{
		{name: "actions off", err: service.ErrActionsOff, status: http.StatusForbidden, code: CodeForbidden},
		{
			name: "github says no", err: &service.RefusedError{Status: http.StatusForbidden, Message: "Resource protected by SAML."},
			status: http.StatusForbidden, code: CodeGitHubRefused, detail: "Resource protected by SAML.",
		},
		{
			name:   "github cannot take it",
			err:    &service.RefusedError{Status: http.StatusUnprocessableEntity, Message: "Can not approve your own pull request"},
			status: http.StatusUnprocessableEntity,
			code:   CodeGitHubRefused,
			detail: "Can not approve your own pull request",
		},
		{
			name: "head moved", err: &service.HeadMovedError{Shown: head, Head: "beef", URL: "https://github.com/acme/api/pull/418/files/a..b"},
			status: http.StatusConflict, code: CodeHeadMoved,
		},
		{name: "rate limited", err: &github.RateLimitedError{Secondary: true}, status: http.StatusTooManyRequests, code: CodeRateLimited},
	}
	body := `{"head_sha":"` + head + `","event":"APPROVE","body":"","comments":[]}`
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, reviewServer(&fakeReview{err: tt.err}), http.MethodPost, pullPath+"/reviews", goodSession, body)
			var got gen.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("%d %s is not a problem: %v", rec.Code, rec.Body, err)
			}
			if rec.Code != tt.status || got.Code != string(tt.code) || got.Status != tt.status {
				t.Errorf("= %d %s, want %d %s", rec.Code, got.Code, tt.status, tt.code)
			}
			if tt.detail != "" && (got.Detail == nil || *got.Detail != tt.detail) {
				t.Errorf("detail = %v, want %q", got.Detail, tt.detail)
			}
			if moved := tt.code == CodeHeadMoved; moved != (got.HeadSha != nil) || moved != (got.ChangesUrl != nil) {
				t.Errorf("head_sha = %v and changes_url = %v, want them only when the head moved", got.HeadSha, got.ChangesUrl)
			}
		})
	}
}
