package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/act"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
)

// Actions a person can ask for, as the audit log names them.
const (
	ActionApprove        = "review.approve"
	ActionRequestChanges = "review.request_changes"
	ActionReviewComment  = "review.comment"
	ActionComment        = "comment"
)

// How long a request waits out GitHub's secondary rate limit before it
// gives up, and how many times it tries again.
const (
	DefaultMaxPause = 45 * time.Second
	maxPauses       = 2
	// detailPauses is where an audit row says how often GitHub asked
	// for a pause.
	detailPauses = "pauses"
	// auditTimeout bounds recording a result after the request that
	// asked has gone away.
	auditTimeout = 5 * time.Second
)

// ErrActionsOff is returned for every action when actions.enabled is
// false: the service is read only.
var ErrActionsOff = errors.New("actions are turned off")

// HeadMovedError is returned for an approval of a commit that is no
// longer the pull request's head: the person has not seen what they
// would be approving.
type HeadMovedError struct {
	// Shown is the commit the person was shown and Head the one the
	// branch is at now.
	Shown string
	Head  string
	// URL is what changed between the two, on GitHub.
	URL string
}

// Error implements error.
func (e *HeadMovedError) Error() string {
	return fmt.Sprintf("the head moved from %s to %s", e.Shown, e.Head)
}

// RefusedError is GitHub's refusal of an action. GitHub decides what a
// person may do, and this is its answer, in its words.
type RefusedError struct {
	// Status is the status GitHub answered with.
	Status int
	// Message is GitHub's own.
	Message string
}

// Error implements error.
func (e *RefusedError) Error() string {
	return fmt.Sprintf("github refused (%d): %s", e.Status, e.Message)
}

// AuditLog is where actions are recorded. *store.Audit implements it.
type AuditLog interface {
	Begin(ctx context.Context, in *store.Intent, now time.Time) (int64, error)
	Complete(ctx context.Context, id int64, res *store.AuditResult, now time.Time) error
}

// Actor lends a client that writes to GitHub as a person who signed in.
// act.As, on the tokens people were issued, is the one there is.
type Actor func(ctx context.Context, p *auth.Person, fn func(context.Context, *act.Client) error) error

// Hinter asks the worker to read a thread someone has just acted on, so
// the inbox does not wait for GitHub's webhook. *dispatch.Starter does
// it.
type Hinter interface {
	Acted(ctx context.Context, ref store.ThreadRef) error
}

// ActionOptions are what a Review needs to act. Without them it is read
// only.
type ActionOptions struct {
	// Enabled is actions.enabled.
	Enabled bool
	// Footer is actions.review_footer: the last line of a review, its
	// placeholders filled from the pull request.
	Footer string
	Audit  AuditLog
	Actor  Actor
	Hinter Hinter
	// MaxPause is the longest wait GitHub may ask for that a request
	// sits out, DefaultMaxPause when zero.
	MaxPause time.Duration
	// Sleep waits, or returns the context's error. Tests replace it.
	Sleep  func(ctx context.Context, d time.Duration) error
	Logger *slog.Logger
	// Metrics counts actions and pauses; nothing is counted when nil.
	Metrics ActionMetrics
}

// ActionMetrics is what acting records. *observability.Metrics
// implements it.
type ActionMetrics interface {
	// Action counts an attempt by its audit action and outcome.
	Action(action, outcome string)
	// SecondaryPause counts a wait for GitHub's secondary rate limit.
	SecondaryPause()
}

type nopActionMetrics struct{}

func (nopActionMetrics) Action(string, string) {}
func (nopActionMetrics) SecondaryPause()       {}

func (o *ActionOptions) defaults() {
	if o.MaxPause == 0 {
		o.MaxPause = DefaultMaxPause
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Metrics == nil {
		o.Metrics = nopActionMetrics{}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ReviewInput is a review to submit.
type ReviewInput struct {
	// HeadSHA is the head commit the person was shown.
	HeadSHA string
	// Event is act.EventApprove, act.EventRequestChanges or
	// act.EventComment.
	Event    string
	Body     string
	Comments []store.DraftComment
	// RequestID is the request's id, for the audit log.
	RequestID string
}

// Sent is what GitHub made of an action.
type Sent struct {
	// ID is GitHub's id of the review or the comment.
	ID int64
	// URL is its page on GitHub.
	URL string
	// State is a review's state on GitHub, such as APPROVED.
	State string
	At    time.Time
}

// reviewAction is the audit log's name for a review event, or "".
func reviewAction(event string) string {
	switch event {
	case act.EventApprove:
		return ActionApprove
	case act.EventRequestChanges:
		return ActionRequestChanges
	case act.EventComment:
		return ActionReviewComment
	}
	return ""
}

// checkReview says what is wrong with a review before anything is
// attempted.
func checkReview(in *ReviewInput) error {
	if reviewAction(in.Event) == "" {
		return fmt.Errorf("%w: event is none of APPROVE, REQUEST_CHANGES and COMMENT", ErrInvalid)
	}
	if !shaRE.MatchString(in.HeadSHA) {
		return fmt.Errorf("%w: head_sha is not a commit id", ErrInvalid)
	}
	if err := checkDraft(in.Body, in.Comments); err != nil {
		return err
	}
	for i := range in.Comments {
		if strings.TrimSpace(in.Comments[i].Body) == "" {
			return fmt.Errorf("%w: comment %d says nothing", ErrInvalid, i)
		}
	}
	said := strings.TrimSpace(in.Body) != ""
	switch {
	case in.Event == act.EventRequestChanges && !said:
		return fmt.Errorf("%w: asking for changes needs a summary of what to change", ErrInvalid)
	case in.Event == act.EventComment && !said && len(in.Comments) == 0:
		return fmt.Errorf("%w: a comment-only review needs a summary or a line comment", ErrInvalid)
	}
	return nil
}

// footerFor fills a footer's placeholders from the reviewed pull request.
// GitHub's owner and repository names hold nothing markdown or a URL
// reads specially, so they go in as they are.
func footerFor(footer string, ref PullRef) string {
	return strings.NewReplacer(
		config.FooterOwner, ref.Owner,
		config.FooterRepo, ref.Repo,
		config.FooterNumber, strconv.Itoa(ref.Number),
	).Replace(footer)
}

// withFooter is a review's body as it is sent.
func withFooter(body, footer string) string {
	body = strings.TrimSpace(body)
	switch {
	case footer == "":
		return body
	case body == "":
		return footer
	}
	return body + "\n\n" + footer
}

// attempt is one action on its way through: who, what, and the audit
// row that follows it.
type attempt struct {
	person *auth.Person
	pull   *Pull
	row    int64
	// action is the audit row's action, the metric's label.
	action string
}

// begin resolves who is acting and on what, and writes the audit row
// before anything else is decided: an attempt lore refuses is in the
// log like one GitHub refuses. A pull request the person cannot see is
// recorded as an attempt on no thread, and answers as one that does not
// exist.
func (r *Review) begin(ctx context.Context, p auth.Principal, ref PullRef, in *store.Intent) (*attempt, error) {
	if r.act.Audit == nil || r.act.Actor == nil {
		return nil, ErrActionsOff
	}
	person, ok := p.(*auth.Person)
	if !ok {
		return nil, ErrNotAPerson
	}
	in.UserID, in.Login = person.ID, person.Login()
	_, pull, findErr := r.find(ctx, p, ref)
	if findErr == nil {
		in.RepoID, in.Number = pull.RepoID, pull.Number
	} else {
		in.Detail["owner"], in.Detail["repo"], in.Detail["number"] = ref.Owner, ref.Repo, ref.Number
	}
	row, err := r.act.Audit.Begin(ctx, in, r.now())
	if err != nil {
		return nil, err
	}
	a := &attempt{person: person, pull: pull, row: row, action: in.Action}
	if findErr != nil {
		return nil, r.end(ctx, a, nil, findErr)
	}
	return a, nil
}

// end records how a failed attempt went and returns err.
func (r *Review) end(ctx context.Context, a *attempt, detail map[string]any, err error) error {
	r.record(ctx, a, detail, err)
	return err
}

// record completes the attempt's audit row from how it went: done when
// err is nil. A result that cannot be recorded is logged: the action
// has happened or not by now, and the row stays an intent, which says
// its end is unknown.
func (r *Review) record(ctx context.Context, a *attempt, detail map[string]any, err error) {
	res := &store.AuditResult{Outcome: store.AuditDone, GitHubStatus: http.StatusOK, Detail: detail}
	if err != nil {
		res.Outcome, res.GitHubStatus, res.Error = outcomeOf(err)
	}
	r.act.Metrics.Action(a.action, res.Outcome)
	// The person may have gone, and the row still wants its end.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if cerr := r.act.Audit.Complete(ctx, a.row, res, r.now()); cerr != nil {
		r.act.Logger.ErrorContext(ctx, "audit row not completed",
			slog.Int64("audit_id", a.row), slog.String(observability.FieldOutcome, res.Outcome), slog.Any(observability.FieldError, cerr))
	}
}

// took is what the audit row says of a write GitHub took.
func took(pauses int, out *act.Written) map[string]any {
	return map[string]any{detailPauses: pauses, "github_id": out.ID, "url": out.URL}
}

// outcomeOf is how an attempt that ended in err is recorded.
func outcomeOf(err error) (outcome string, status int, text string) {
	var (
		refused *RefusedError
		moved   *HeadMovedError
		limited *github.RateLimitedError
	)
	switch {
	case errors.As(err, &refused):
		return store.AuditRefused, refused.Status, refused.Message
	case errors.As(err, &moved):
		return store.AuditRefused, 0, moved.Error()
	case errors.Is(err, ErrActionsOff), errors.Is(err, ErrInvalid):
		return store.AuditRefused, 0, err.Error()
	case errors.Is(err, store.ErrNotFound):
		return store.AuditRefused, 0, "no such pull request"
	case errors.As(err, &limited):
		return store.AuditFailed, 0, limited.Error()
	}
	return store.AuditFailed, 0, clip(err.Error())
}

// clip keeps an error's text to what an audit row should carry.
func clip(s string) string {
	const limit = 500
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}

// refusal turns GitHub's answer to a write into what the person is
// told. GitHub is the authority on what they may do: lore passes its
// refusal on and decides nothing itself.
func refusal(err error) error {
	status := 0
	switch {
	case errors.Is(err, github.ErrNotFound):
		// GitHub no longer shows them the repository.
		return store.ErrNotFound
	case errors.Is(err, github.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, github.ErrUnprocessable):
		status = http.StatusUnprocessableEntity
	default:
		return err
	}
	msg := github.Message(err)
	if msg == "" {
		msg = http.StatusText(status)
	}
	return &RefusedError{Status: status, Message: msg}
}

// write runs fn as the person. When GitHub asks for a pause for pace (a
// secondary rate limit) it waits as long as it was told and tries
// again, a few times, instead of failing what the person wrote. It
// returns how many times it waited.
func (r *Review) write(ctx context.Context, p *auth.Person, fn func(context.Context, *act.Client) error) (int, error) {
	for pauses := 0; ; pauses++ {
		err := r.act.Actor(ctx, p, fn)
		limited, ok := errors.AsType[*github.RateLimitedError](err)
		if !ok || !limited.Secondary || pauses == maxPauses || limited.RetryAfter <= 0 || limited.RetryAfter > r.act.MaxPause {
			return pauses, err
		}
		r.act.Metrics.SecondaryPause()
		if err := r.act.Sleep(ctx, limited.RetryAfter); err != nil {
			return pauses, err
		}
	}
}

// headNow is the pull request's head on GitHub at this moment, as the
// person sees it.
func (r *Review) headNow(ctx context.Context, a *attempt) (string, error) {
	var head string
	err := r.tokens.Do(ctx, a.person.ID, func(ctx context.Context, gh *user.Client) error {
		var err error
		head, err = gh.Head(ctx, a.pull.Owner, a.pull.Repo, a.pull.Number)
		return err
	})
	if errors.Is(err, github.ErrNotFound) || errors.Is(err, github.ErrForbidden) {
		return "", store.ErrNotFound
	}
	return head, err
}

// checkHead refuses an approval of a commit that is not the head. The
// store may be a webhook behind, so GitHub is asked too.
func (r *Review) checkHead(ctx context.Context, a *attempt, shown string) error {
	head := a.pull.HeadSHA
	if head == shown {
		var err error
		if head, err = r.headNow(ctx, a); err != nil {
			return err
		}
	}
	if head == shown {
		return nil
	}
	return &HeadMovedError{
		Shown: shown, Head: head,
		URL: fmt.Sprintf("%s/files/%s..%s", a.pull.URL, shown, head),
	}
}

// after tidies up once GitHub has taken an action: the worker is asked
// to read the thread now. Failing to ask is not failing the action; the
// webhook will say the same a little later.
func (r *Review) after(ctx context.Context, a *attempt) {
	if r.act.Hinter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	ref := store.ThreadRef{
		InstallationID: a.pull.InstallationID, RepoID: a.pull.RepoID,
		Owner: a.pull.Owner, Repo: a.pull.Repo, Number: a.pull.Number,
	}
	if err := r.act.Hinter.Acted(ctx, ref); err != nil {
		r.act.Logger.WarnContext(
			ctx,
			"thread not hinted after an action",
			slog.Int64(
				observability.FieldRepoID,
				ref.RepoID,
			),
			slog.Int(observability.FieldNumber, ref.Number),
			slog.Any(observability.FieldError, err),
		)
	}
}

// SubmitReview sends one review to GitHub as the person: the event, the
// summary and the line comments together, on the commit they were shown
// (ADR-0005). The attempt is in the audit log before GitHub is called
// and its result after.
//
// An approval of a commit that is no longer the head is refused with a
// *HeadMovedError. GitHub's own refusal comes back as a *RefusedError.
// Once GitHub has the review, the draft it was written in is removed.
func (r *Review) SubmitReview(ctx context.Context, p auth.Principal, ref PullRef, in *ReviewInput) (*Sent, error) {
	action := reviewAction(in.Event)
	if action == "" {
		action = "review"
	}
	a, err := r.begin(ctx, p, ref, &store.Intent{
		Action: action, CommitSHA: in.HeadSHA, RequestID: in.RequestID,
		Detail: map[string]any{"comments": len(in.Comments), "body_chars": utf8.RuneCountInString(in.Body)},
	})
	if err != nil {
		return nil, err
	}
	if err := r.mayReview(ctx, a, in); err != nil {
		return nil, r.end(ctx, a, nil, err)
	}

	review := &act.Review{
		CommitID: in.HeadSHA, Event: in.Event, Body: withFooter(in.Body, footerFor(r.act.Footer, ref)),
		Comments: make([]act.ReviewComment, 0, len(in.Comments)),
	}
	for i := range in.Comments {
		c := &in.Comments[i]
		review.Comments = append(review.Comments, act.ReviewComment{
			Path: c.Path, Body: c.Body, Line: c.Line, Side: c.Side, StartLine: c.StartLine, StartSide: c.StartSide,
		})
	}
	var out *act.Written
	pauses, err := r.write(ctx, a.person, func(ctx context.Context, c *act.Client) error {
		var err error
		out, err = c.CreateReview(ctx, a.pull.Owner, a.pull.Repo, a.pull.Number, review)
		return err
	})
	if err != nil {
		return nil, r.end(ctx, a, map[string]any{detailPauses: pauses}, refusal(err))
	}
	r.record(ctx, a, took(pauses, out), nil)

	// What was sent is no longer a draft. Losing this is a stale draft,
	// which the person can see and clear; it does not undo the review.
	key := store.ReviewKey{UserID: a.person.ID, RepoID: a.pull.RepoID, Number: a.pull.Number, HeadSHA: in.HeadSHA}
	if err := r.state.SaveDraft(context.WithoutCancel(ctx), key, new(store.Draft), r.now()); err != nil {
		r.act.Logger.WarnContext(ctx, "draft not removed after its review was sent", slog.Any(observability.FieldError, err))
	}
	r.after(ctx, a)
	return &Sent{ID: out.ID, URL: out.URL, State: out.State, At: out.SubmittedAt}, nil
}

// mayReview is everything lore itself checks before a review goes to
// GitHub.
func (r *Review) mayReview(ctx context.Context, a *attempt, in *ReviewInput) error {
	if !r.act.Enabled {
		return ErrActionsOff
	}
	if err := checkReview(in); err != nil {
		return err
	}
	if in.Event != act.EventApprove {
		return nil
	}
	return r.checkHead(ctx, a, in.HeadSHA)
}

// Comment adds a comment to the pull request's conversation as the
// person, audited like a review.
func (r *Review) Comment(ctx context.Context, p auth.Principal, ref PullRef, body, requestID string) (*Sent, error) {
	a, err := r.begin(ctx, p, ref, &store.Intent{
		Action: ActionComment, RequestID: requestID,
		Detail: map[string]any{"body_chars": utf8.RuneCountInString(body)},
	})
	if err != nil {
		return nil, err
	}
	switch {
	case !r.act.Enabled:
		err = ErrActionsOff
	case strings.TrimSpace(body) == "":
		err = fmt.Errorf("%w: the comment says nothing", ErrInvalid)
	case utf8.RuneCountInString(body) > MaxBodyLen:
		err = fmt.Errorf("%w: the comment is longer than %d characters", ErrInvalid, MaxBodyLen)
	}
	if err != nil {
		return nil, r.end(ctx, a, nil, err)
	}
	var out *act.Written
	pauses, err := r.write(ctx, a.person, func(ctx context.Context, c *act.Client) error {
		var err error
		out, err = c.CreateIssueComment(ctx, a.pull.Owner, a.pull.Repo, a.pull.Number, body)
		return err
	})
	if err != nil {
		return nil, r.end(ctx, a, map[string]any{detailPauses: pauses}, refusal(err))
	}
	r.record(ctx, a, took(pauses, out), nil)
	r.after(ctx, a)
	return &Sent{ID: out.ID, URL: out.URL, At: out.CreatedAt}, nil
}
