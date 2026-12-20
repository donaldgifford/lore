package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/github/act"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
)

const shownHead = "d31467b0000000000000000000000000000000aa"

func TestWithFooter(t *testing.T) {
	tests := []struct {
		body, footer, want string
	}{
		{body: "Looks right.", footer: "Reviewed in lore", want: "Looks right.\n\nReviewed in lore"},
		{body: "  Looks right.\n", footer: "", want: "Looks right."},
		{body: "", footer: "Reviewed in lore", want: "Reviewed in lore"},
		{body: " \n", footer: "", want: ""},
	}
	for _, tt := range tests {
		if got := withFooter(tt.body, tt.footer); got != tt.want {
			t.Errorf("withFooter(%q, %q) = %q, want %q", tt.body, tt.footer, got, tt.want)
		}
	}
}

func TestFooterFor(t *testing.T) {
	ref := PullRef{Owner: "acme", Repo: "api", Number: 42}
	tests := []struct{ footer, want string }{
		{footer: "Reviewed in lore", want: "Reviewed in lore"},
		{
			footer: "[lore](https://lore.example/t/{owner}/{repo}/{number})",
			want:   "[lore](https://lore.example/t/acme/api/42)",
		},
		{footer: "{repo}#{number} {repo}#{number}", want: "api#42 api#42"},
		{footer: "", want: ""},
	}
	for _, tt := range tests {
		if got := footerFor(tt.footer, ref); got != tt.want {
			t.Errorf("footerFor(%q) = %q, want %q", tt.footer, got, tt.want)
		}
	}
}

func TestCheckReview(t *testing.T) {
	line := store.DraftComment{ID: "c", Path: "a.go", Side: SideRight, Line: 1, Body: "x"}
	tests := []struct {
		name string
		in   ReviewInput
		want string // "" when the review may go
	}{
		{name: "an approval needs nothing said", in: ReviewInput{HeadSHA: shownHead, Event: act.EventApprove}},
		{name: "changes with a summary", in: ReviewInput{HeadSHA: shownHead, Event: act.EventRequestChanges, Body: "Not yet."}},
		{name: "a comment on a line alone", in: ReviewInput{HeadSHA: shownHead, Event: act.EventComment, Comments: []store.DraftComment{line}}},
		{name: "no event", in: ReviewInput{HeadSHA: shownHead}, want: "event"},
		{name: "an event GitHub has not", in: ReviewInput{HeadSHA: shownHead, Event: "MERGE"}, want: "event"},
		{name: "no commit", in: ReviewInput{Event: act.EventApprove}, want: "head_sha"},
		{name: "changes with no summary", in: ReviewInput{HeadSHA: shownHead, Event: act.EventRequestChanges, Body: " "}, want: "summary"},
		{name: "a comment with nothing", in: ReviewInput{HeadSHA: shownHead, Event: act.EventComment}, want: "summary or a line comment"},
		{
			name: "a line comment that says nothing",
			in: ReviewInput{HeadSHA: shownHead, Event: act.EventApprove, Comments: []store.DraftComment{
				{ID: "c", Path: "a.go", Side: SideRight, Line: 1, Body: " "},
			}},
			want: "says nothing",
		},
		{
			name: "a line comment on no side",
			in: ReviewInput{HeadSHA: shownHead, Event: act.EventApprove, Comments: []store.DraftComment{
				{ID: "c", Path: "a.go", Side: "UP", Line: 1, Body: "x"},
			}},
			want: "neither LEFT nor RIGHT",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkReview(&tt.in)
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("checkReview() error = %v, want none", err)
			case tt.want != "" && (!errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("checkReview() error = %v, want ErrInvalid about %q", err, tt.want)
			}
		})
	}
}

func TestRefusalIsGitHubsAnswer(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int // 0 when the error is not a refusal
	}{
		{name: "forbidden", err: fmt.Errorf("post: %w", github.ErrForbidden), status: http.StatusForbidden},
		{name: "unprocessable", err: fmt.Errorf("post: %w", github.ErrUnprocessable), status: http.StatusUnprocessableEntity},
		{name: "transient", err: github.ErrTransient},
		{name: "rate limited", err: &github.RateLimitedError{Secondary: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refusal(tt.err)
			refused, ok := errors.AsType[*RefusedError](got)
			if ok != (tt.status != 0) {
				t.Fatalf("refusal(%v) = %v, a refusal: %t, want %t", tt.err, got, ok, tt.status != 0)
			}
			if ok && (refused.Status != tt.status || refused.Message == "") {
				t.Errorf("refusal(%v) = %+v, want status %d with something said", tt.err, refused, tt.status)
			}
			if !ok && !errors.Is(got, tt.err) {
				t.Errorf("refusal(%v) = %v, want the error as it was", tt.err, got)
			}
		})
	}
	if got := refusal(fmt.Errorf("post: %w", github.ErrNotFound)); !errors.Is(got, store.ErrNotFound) {
		t.Errorf("refusal(not found) = %v, want store.ErrNotFound: GitHub no longer shows them the repository", got)
	}
}

func TestOutcomeOf(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		outcome string
		status  int
	}{
		{name: "github refused", err: &RefusedError{Status: 403, Message: "no"}, outcome: store.AuditRefused, status: 403},
		{name: "head moved", err: &HeadMovedError{Shown: "a", Head: "b"}, outcome: store.AuditRefused},
		{name: "actions off", err: ErrActionsOff, outcome: store.AuditRefused},
		{name: "bad input", err: fmt.Errorf("%w: no", ErrInvalid), outcome: store.AuditRefused},
		{name: "not visible", err: store.ErrNotFound, outcome: store.AuditRefused},
		{name: "rate limited", err: &github.RateLimitedError{Secondary: true}, outcome: store.AuditFailed},
		{name: "anything else", err: errors.New(strings.Repeat("x", 2000)), outcome: store.AuditFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome, status, text := outcomeOf(tt.err)
			if outcome != tt.outcome || status != tt.status || text == "" || len(text) > 500 {
				t.Errorf(
					"outcomeOf(%.40v) = %s, %d, %d chars, want %s, %d and a short text",
					tt.err,
					outcome,
					status,
					len(text),
					tt.outcome,
					tt.status,
				)
			}
		})
	}
}

// pauser is an Actor that GitHub asks to slow down a number of times
// before it lets a write through.
type pauser struct {
	limits []time.Duration
	calls  int
}

func (p *pauser) as(context.Context, *auth.Person, func(context.Context, *act.Client) error) error {
	p.calls++
	if p.calls > len(p.limits) {
		return nil
	}
	return &github.RateLimitedError{Secondary: true, RetryAfter: p.limits[p.calls-1]}
}

func TestWriteWaitsOutAPause(t *testing.T) {
	tests := []struct {
		name   string
		limits []time.Duration
		waited []time.Duration
		calls  int
		fails  bool
	}{
		{name: "no limit", calls: 1},
		{name: "one pause", limits: []time.Duration{2 * time.Second}, waited: []time.Duration{2 * time.Second}, calls: 2},
		{
			name: "two pauses", limits: []time.Duration{time.Second, 3 * time.Second},
			waited: []time.Duration{time.Second, 3 * time.Second}, calls: 3,
		},
		{
			name: "a third is not waited for", limits: []time.Duration{time.Second, time.Second, time.Second},
			waited: []time.Duration{time.Second, time.Second}, calls: 3, fails: true,
		},
		{name: "too long to sit out", limits: []time.Duration{time.Hour}, calls: 1, fails: true},
		{name: "no wait stated", limits: []time.Duration{0}, calls: 1, fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actor := &pauser{limits: tt.limits}
			var waited []time.Duration
			m := new(actionCounts)
			r := NewReview(&ReviewOptions{Actions: ActionOptions{
				Actor: actor.as,
				Sleep: func(_ context.Context, d time.Duration) error {
					waited = append(waited, d)
					return nil
				},
				Metrics: m,
			}})
			pauses, err := r.write(t.Context(), nil, nil)
			if (err != nil) != tt.fails || actor.calls != tt.calls || pauses != len(tt.waited) || fmt.Sprint(waited) != fmt.Sprint(tt.waited) {
				t.Errorf("write() = %d pauses, %v after %d calls waiting %v, want %d calls waiting %v, failing: %t",
					pauses, err, actor.calls, waited, tt.calls, tt.waited, tt.fails)
			}
			if m.pauses != len(tt.waited) {
				t.Errorf("pauses counted = %d, want %d", m.pauses, len(tt.waited))
			}
		})
	}
}

type actionCounts struct {
	actions []string
	pauses  int
}

func (c *actionCounts) Action(action, outcome string) {
	c.actions = append(c.actions, action+"/"+outcome)
}
func (c *actionCounts) SecondaryPause() { c.pauses++ }

type okAudit struct{}

func (okAudit) Begin(context.Context, *store.Intent, time.Time) (int64, error) { return 1, nil }
func (okAudit) Complete(context.Context, int64, *store.AuditResult, time.Time) error {
	return nil
}

func TestRecordCountsTheOutcome(t *testing.T) {
	m := new(actionCounts)
	r := NewReview(&ReviewOptions{Actions: ActionOptions{Audit: okAudit{}, Metrics: m}})
	r.record(t.Context(), &attempt{action: ActionComment}, nil, nil)
	r.record(t.Context(), &attempt{action: ActionComment}, nil, &RefusedError{Status: 403, Message: "no"})
	r.record(t.Context(), &attempt{action: ActionComment}, nil, errors.New("boom"))
	want := []string{ActionComment + "/" + store.AuditDone, ActionComment + "/" + store.AuditRefused, ActionComment + "/" + store.AuditFailed}
	if fmt.Sprint(m.actions) != fmt.Sprint(want) {
		t.Errorf("actions counted = %v, want %v", m.actions, want)
	}
}

// TestOnlyAPersonActs: a principal that is not someone who signed in is
// refused before anything is recorded or sent.
func TestOnlyAPersonActs(t *testing.T) {
	called := false
	r := NewReview(&ReviewOptions{
		Reader: &pulls{}, State: newState(),
		Actions: ActionOptions{
			Enabled: true, Audit: noAudit{t},
			Actor: func(context.Context, *auth.Person, func(context.Context, *act.Client) error) error {
				called = true
				return nil
			},
		},
	})
	_, err := r.SubmitReview(t.Context(), notAPerson{}, api1, &ReviewInput{HeadSHA: shownHead, Event: act.EventApprove})
	if !errors.Is(err, ErrNotAPerson) || called {
		t.Errorf("SubmitReview(not a person) error = %v, acted: %t, want ErrNotAPerson and nothing sent", err, called)
	}
	// A Review with nothing to act with is read only.
	_, err = NewReview(&ReviewOptions{Reader: &pulls{}, State: newState()}).Comment(t.Context(), notAPerson{}, api1, "x", "")
	if !errors.Is(err, ErrActionsOff) {
		t.Errorf("Comment() on a Review with no actions error = %v, want ErrActionsOff", err)
	}
}

type noAudit struct{ t *testing.T }

func (a noAudit) Begin(context.Context, *store.Intent, time.Time) (int64, error) {
	a.t.Error("an audit row was begun for no one")
	return 0, nil
}

func (noAudit) Complete(context.Context, int64, *store.AuditResult, time.Time) error { return nil }

type notAPerson struct{}

func (notAPerson) Login() string         { return "an-agent" }
func (notAPerson) Admin() bool           { return false }
func (notAPerson) UserID() (int64, bool) { return 0, false }
func (notAPerson) AllowedRepos(context.Context) (store.RepoSet, error) {
	return store.RepoSet{}, nil
}
