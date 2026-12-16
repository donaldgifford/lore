package ingest

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/store"
)

// Meta is what the request's headers say about a delivery.
type Meta struct {
	// GUID is X-GitHub-Delivery.
	GUID string
	// Event is X-GitHub-Event.
	Event string
	// App is the name of the app block whose secret verified the
	// delivery.
	App string
	// ReceivedAt is when the delivery arrived. It is the observation
	// time of every event the delivery produces.
	ReceivedAt time.Time
}

// Translation is what a delivery amounts to: the events to record and
// the work to hand on. A delivery lore has no use for has neither.
type Translation struct {
	// Action is the payload's action, empty for events that have none.
	Action         string
	InstallationID int64
	RepoID         int64
	Events         []store.Event
	// Outbox is work that belongs to none of the events.
	Outbox []store.OutboxItem
	// Access is what the delivery does to what people may see.
	Access store.AccessEffect
}

// Translator turns webhook payloads into store events. It reads lore.hcl
// for one thing: whether a repository is in scope.
type Translator struct {
	cfg *config.Config
}

// NewTranslator returns a Translator for cfg.
func NewTranslator(cfg *config.Config) *Translator {
	return &Translator{cfg: cfg}
}

// envelope is what every payload may carry beside its own object.
type envelope struct {
	Action       string             `json:"action"`
	Installation *wire.Installation `json:"installation"`
	Repository   *wire.Repository   `json:"repository"`
	Organization *wire.User         `json:"organization"`
	Sender       *wire.User         `json:"sender"`
}

// delivery is one payload being translated.
type delivery struct {
	meta *Meta
	env  envelope
	body []byte
	cfg  *config.Config
	out  Translation
}

// Event names, as X-GitHub-Event carries them.
const (
	eventPullRequest       = "pull_request"
	eventReview            = "pull_request_review"
	eventReviewComment     = "pull_request_review_comment"
	eventIssueComment      = "issue_comment"
	eventIssues            = "issues"
	eventLabel             = "label"
	eventCheckSuite        = "check_suite"
	eventCheckRun          = "check_run"
	eventStatus            = "status"
	eventInstallation      = "installation"
	eventInstallationRepos = "installation_repositories"
	eventRepository        = "repository"
	eventTeam              = "team"
)

// handlers maps X-GitHub-Event to what lore does with it. An event that
// is not here is recorded as ignored.
var handlers = map[string]func(*delivery) error{
	eventPullRequest:             (*delivery).pullRequest,
	eventReview:                  (*delivery).review,
	eventReviewComment:           (*delivery).reviewComment,
	"pull_request_review_thread": (*delivery).note,
	eventIssueComment:            (*delivery).issueComment,
	eventIssues:                  (*delivery).issues,
	eventLabel:                   (*delivery).label,
	eventCheckSuite:              (*delivery).checkSuite,
	eventCheckRun:                (*delivery).checkRun,
	eventStatus:                  (*delivery).status,
	eventInstallation:            (*delivery).installation,
	eventInstallationRepos:       (*delivery).reconcile,
	eventRepository:              (*delivery).repository,
	eventTeam:                    (*delivery).team,
	eventMembership:              (*delivery).membership,
	eventMember:                  (*delivery).note,
	eventTeamAdd:                 (*delivery).note,
	eventOrganization:            (*delivery).note,
}

// threadEvents are the events about a thread, which lore takes only from
// a repository that is in scope.
var threadEvents = map[string]bool{
	eventPullRequest:             true,
	eventReview:                  true,
	eventReviewComment:           true,
	"pull_request_review_thread": true,
	eventIssueComment:            true,
	eventIssues:                  true,
	eventLabel:                   true,
	eventCheckSuite:              true,
	eventCheckRun:                true,
	eventStatus:                  true,
}

// Translate decodes one verified payload. An error means the payload was
// not what its event name promised; the caller records the delivery as
// failed.
func (t *Translator) Translate(meta *Meta, body []byte) (Translation, error) {
	d := delivery{meta: meta, body: body, cfg: t.cfg}
	if err := json.Unmarshal(body, &d.env); err != nil {
		return Translation{}, fmt.Errorf("decode %s payload: %w", meta.Event, err)
	}
	d.out.Action = d.env.Action
	if d.env.Installation != nil {
		d.out.InstallationID = d.env.Installation.ID
	}
	if d.env.Repository != nil {
		d.out.RepoID = d.env.Repository.ID
	}

	d.out.Access = d.access()

	handle, ok := handlers[meta.Event]
	if !ok {
		return d.out, nil
	}
	if threadEvents[meta.Event] && !d.inScope() {
		return d.out, nil
	}
	if err := handle(&d); err != nil {
		return d.out, fmt.Errorf("%s.%s: %w", meta.Event, d.env.Action, err)
	}
	return d.out, nil
}

// inScope reports whether the payload's repository is one lore ingests.
func (d *delivery) inScope() bool { return d.repoInScope(d.env.Repository) }

// repoInScope reports whether a repository is one lore ingests.
func (d *delivery) repoInScope(r *wire.Repository) bool {
	return r != nil && d.cfg.InScope(config.Repo{
		Owner: r.Owner.Login, Name: r.Name, Archived: r.Archived, Fork: r.Fork,
	})
}

func (d *delivery) decode(v any) error {
	if err := json.Unmarshal(d.body, v); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	return nil
}

// add records a mutation as an event of this delivery.
func (d *delivery) add(m store.Mutation) {
	e := store.Event{
		Key:            store.DeliveryKey(d.meta.GUID, m),
		Source:         store.SourceWebhook,
		InstallationID: d.out.InstallationID,
		ObservedAt:     d.meta.ReceivedAt,
		Mutation:       m,
	}
	if d.env.Sender != nil {
		e.ActorLogin = d.env.Sender.Login
	}
	d.out.Events = append(d.out.Events, e)
}

// sync asks for a pull request of the payload's repository to be synced.
func (d *delivery) sync(number int) { d.syncThread(number, "") }

// syncIssue asks for an issue of the payload's repository to be synced.
func (d *delivery) syncIssue(number int) { d.syncThread(number, store.ThreadIssue) }

func (d *delivery) syncThread(number int, kind store.ThreadKind) {
	r := d.env.Repository
	d.out.Outbox = append(d.out.Outbox, store.SyncThreadItem(store.ThreadRef{
		InstallationID: d.out.InstallationID,
		RepoID:         r.ID,
		Owner:          r.Owner.Login,
		Repo:           r.Name,
		Number:         number,
		Kind:           kind,
	}))
}

// activities maps a pull_request action to the timeline row it leaves.
// An action that is not here changes the thread without a row of its own.
var activities = map[string]string{
	actionOpened:             actionOpened,
	actionReopened:           actionReopened,
	actionSynchronize:        "head_changed",
	"ready_for_review":       "ready_for_review",
	"converted_to_draft":     "converted_to_draft",
	actionReviewRequested:    actionReviewRequested,
	"review_request_removed": "review_request_removed",
	actionLabeled:            actionLabeled,
	actionUnlabeled:          actionUnlabeled,
	actionAssigned:           actionAssigned,
	actionUnassigned:         actionUnassigned,
	actionEdited:             actionEdited,
}

type pullRequestPayload struct {
	PullRequest       *wire.PullRequest `json:"pull_request"`
	Label             *wire.Label       `json:"label"`
	Assignee          *wire.User        `json:"assignee"`
	RequestedReviewer *wire.User        `json:"requested_reviewer"`
	RequestedTeam     *wire.Team        `json:"requested_team"`
}

// subject is what the action was about: a label, a person, a commit.
func (p *pullRequestPayload) subject(action string) string {
	switch {
	case action == actionSynchronize:
		return p.PullRequest.Head.SHA
	case p.Label != nil:
		return p.Label.Name
	case p.RequestedReviewer != nil:
		return p.RequestedReviewer.Login
	case p.RequestedTeam != nil:
		return p.RequestedTeam.Slug
	case p.Assignee != nil:
		return p.Assignee.Login
	}
	return ""
}

// pullRequest records the pull request as the payload shows it and asks
// for a sync: almost every action can change what only GitHub computes
// (mergeability, the review decision, the checks).
func (d *delivery) pullRequest() error {
	var p pullRequestPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.PullRequest == nil {
		return fmt.Errorf("no pull_request object")
	}

	hint := p.PullRequest.Hinted(d.env.Repository.ID)
	action := d.env.Action
	switch action {
	case actionOpened:
		hint.HeadChangedAt = &hint.CreatedAt
	case actionSynchronize:
		hint.HeadChangedAt = &hint.UpdatedAt
	}

	kind, ok := activities[action]
	if action == actionClosed {
		kind, ok = actionClosed, true
		if hint.State == store.StateMerged {
			kind = "merged"
		}
	}
	if ok {
		hint.Activity = []store.Activity{{Kind: kind, Subject: p.subject(action)}}
	}

	d.add(hint)
	d.sync(p.PullRequest.Number)
	return nil
}

// hintFrom records the pull request an event about something else
// carries. It moves the thread's updated_at at once, so the inbox orders
// by the new activity before the sync lands.
func (d *delivery) hintFrom(pr *wire.PullRequest) {
	if pr == nil || pr.UpdatedAt.IsZero() {
		return
	}
	d.add(pr.Hinted(d.env.Repository.ID))
}

type reviewPayload struct {
	Review      *wire.Review      `json:"review"`
	PullRequest *wire.PullRequest `json:"pull_request"`
}

func (d *delivery) review() error {
	var p reviewPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Review == nil || p.PullRequest == nil {
		return fmt.Errorf("no review or pull_request object")
	}

	d.hintFrom(p.PullRequest)
	if entry, ok := p.Review.Entry(d.env.Repository.ID, p.PullRequest.Number); ok {
		d.add(&store.EntryUpserted{Entry: entry})
	}
	d.sync(p.PullRequest.Number)
	return nil
}

type reviewCommentPayload struct {
	Comment     *wire.ReviewComment `json:"comment"`
	PullRequest *wire.PullRequest   `json:"pull_request"`
}

func (d *delivery) reviewComment() error {
	var p reviewCommentPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Comment == nil || p.PullRequest == nil {
		return fmt.Errorf("no comment or pull_request object")
	}

	repoID, number := d.env.Repository.ID, p.PullRequest.Number
	d.hintFrom(p.PullRequest)
	if d.env.Action == actionDeleted {
		d.add(&store.EntryDeleted{EntryKind: store.EntryReviewComment, ID: p.Comment.ID, RepoID: repoID, Number: number})
	} else {
		d.add(&store.EntryUpserted{Entry: p.Comment.Entry(repoID, number)})
	}
	d.sync(number)
	return nil
}

type issueCommentPayload struct {
	Comment *wire.IssueComment `json:"comment"`
	Issue   *wire.Issue        `json:"issue"`
}

// issueComment records a comment on a conversation: a pull request's,
// or an issue's.
func (d *delivery) issueComment() error {
	var p issueCommentPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Comment == nil || p.Issue == nil {
		return fmt.Errorf("no comment or issue object")
	}

	repoID, number := d.env.Repository.ID, p.Issue.Number
	issue := !p.Issue.IsPull()
	if issue {
		// The issue object is the whole issue: its updated_at and its
		// comment count move with the comment.
		d.issueHint(p.Issue)
	}
	if d.env.Action == actionDeleted {
		d.add(&store.EntryDeleted{EntryKind: store.EntryComment, ID: p.Comment.ID, RepoID: repoID, Number: number})
	} else {
		d.add(&store.EntryUpserted{Entry: p.Comment.Entry(repoID, number)})
	}
	if !issue {
		// The payload has no pull request object: only a sync can move
		// the thread's updated_at and its comment count.
		d.sync(number)
	}
	return nil
}

// issueActivities maps an issues action to the timeline row it leaves.
var issueActivities = map[string]string{
	actionOpened:     actionOpened,
	actionReopened:   actionReopened,
	actionClosed:     actionClosed,
	actionLabeled:    actionLabeled,
	actionUnlabeled:  actionUnlabeled,
	actionAssigned:   actionAssigned,
	actionUnassigned: actionUnassigned,
	actionEdited:     actionEdited,
}

type issuesPayload struct {
	Issue    *wire.Issue `json:"issue"`
	Label    *wire.Label `json:"label"`
	Assignee *wire.User  `json:"assignee"`
	// Changes, for a transfer, is the issue as it is in its new
	// repository.
	Changes struct {
		NewIssue      *wire.Issue      `json:"new_issue"`
		NewRepository *wire.Repository `json:"new_repository"`
	} `json:"changes"`
}

// issues records an issue as the payload shows it. The payload carries
// everything the store keeps of an issue, so no sync is asked for.
func (d *delivery) issues() error {
	var p issuesPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Issue == nil {
		return fmt.Errorf("no issue object")
	}
	switch d.env.Action {
	case actionDeleted:
		d.add(&store.ThreadRemoved{RepoID: d.env.Repository.ID, Number: p.Issue.Number, Reason: actionDeleted})
		return nil
	case actionTransferred:
		d.transferred(&p)
		return nil
	}
	h := d.issueHint(p.Issue)
	if kind, ok := issueActivities[d.env.Action]; ok && h != nil {
		subject := ""
		switch {
		case p.Label != nil:
			subject = p.Label.Name
		case p.Assignee != nil:
			subject = p.Assignee.Login
		}
		h.Activity = []store.Activity{{Kind: kind, Subject: subject}}
	}
	return nil
}

// transferred removes an issue from the repository it left and, when the
// repository it moved to is in scope, records it there. That repository
// may be another installation's: its own sync finds the issue if this
// one cannot.
func (d *delivery) transferred(p *issuesPayload) {
	d.add(&store.ThreadRemoved{RepoID: d.env.Repository.ID, Number: p.Issue.Number, Reason: actionTransferred})
	to, is := p.Changes.NewRepository, p.Changes.NewIssue
	if to == nil || is == nil || !d.repoInScope(to) || is.UpdatedAt.IsZero() {
		return
	}
	d.add(is.Hinted(to.ID))
}

// issueHint records the issue a payload carries, and returns the hint.
// An issue object without its update time is not enough to apply: a
// sync reads the issue instead.
func (d *delivery) issueHint(is *wire.Issue) *store.ThreadHinted {
	if is.UpdatedAt.IsZero() {
		d.syncIssue(is.Number)
		return nil
	}
	h := is.Hinted(d.env.Repository.ID)
	d.add(h)
	return h
}

// note keeps a delivery lore has no projection for, so a later build can
// use it.
func (d *delivery) note() error {
	var p struct {
		Issue *struct {
			Number int `json:"number"`
		} `json:"issue"`
	}
	if err := d.decode(&p); err != nil {
		return err
	}
	number := 0
	if p.Issue != nil {
		number = p.Issue.Number
	}
	d.noteThread(number)
	return nil
}

func (d *delivery) noteThread(number int) {
	d.add(&store.Noted{
		Event:   d.meta.Event,
		Action:  d.env.Action,
		RepoID:  d.out.RepoID,
		Number:  number,
		Payload: d.body,
	})
}

// Actions lore tells apart. An action's name is also the kind of the
// timeline row it leaves, where it leaves one.
const (
	actionAssigned        = "assigned"
	actionClosed          = "closed"
	actionCreated         = "created"
	actionDeleted         = "deleted"
	actionEdited          = "edited"
	actionLabeled         = "labeled"
	actionOpened          = "opened"
	actionReopened        = "reopened"
	actionReviewRequested = "review_requested"
	actionSynchronize     = "synchronize"
	actionUnassigned      = "unassigned"
	actionUnlabeled       = "unlabeled"
)

type labelPayload struct {
	Label   *wire.Label `json:"label"`
	Changes struct {
		Name *struct {
			From string `json:"from"`
		} `json:"name"`
	} `json:"changes"`
}

func (d *delivery) label() error {
	var p labelPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Label == nil {
		return fmt.Errorf("no label object")
	}

	repoID := d.env.Repository.ID
	if d.env.Action == actionDeleted {
		d.add(&store.LabelDeleted{RepoID: repoID, Name: p.Label.Name})
		return nil
	}
	m := &store.LabelUpserted{RepoID: repoID, Label: p.Label.Store()}
	if p.Changes.Name != nil {
		m.PreviousName = p.Changes.Name.From
	}
	d.add(m)
	return nil
}

type pullNumbers []struct {
	Number int `json:"number"`
}

// checkSuite asks for a sync of each pull request the suite ran for. A
// check changes nothing the payload could carry: only the roll-up GitHub
// computes.
func (d *delivery) checkSuite() error {
	var p struct {
		CheckSuite struct {
			PullRequests pullNumbers `json:"pull_requests"`
		} `json:"check_suite"`
	}
	if err := d.decode(&p); err != nil {
		return err
	}
	for _, pr := range p.CheckSuite.PullRequests {
		d.sync(pr.Number)
	}
	return nil
}

func (d *delivery) checkRun() error {
	var p struct {
		CheckRun struct {
			PullRequests pullNumbers `json:"pull_requests"`
		} `json:"check_run"`
	}
	if err := d.decode(&p); err != nil {
		return err
	}
	for _, pr := range p.CheckRun.PullRequests {
		d.sync(pr.Number)
	}
	return nil
}

// status asks for the threads whose head is the commit to be synced. The
// payload names a commit and no pull request, so the worker looks them
// up.
func (d *delivery) status() error {
	var p struct {
		SHA string `json:"sha"`
	}
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.SHA == "" {
		return fmt.Errorf("no sha")
	}
	r := d.env.Repository
	d.out.Outbox = append(d.out.Outbox, store.SyncHeadItem(store.HeadRef{
		InstallationID: d.out.InstallationID,
		RepoID:         r.ID,
		Owner:          r.Owner.Login,
		Repo:           r.Name,
		SHA:            p.SHA,
	}))
	return nil
}

// reconcile asks for the installation's repository list to be read
// again. Which repositories an installation covers is GitHub's to say,
// in full, not something to piece together from events.
func (d *delivery) reconcile() error {
	if d.out.InstallationID == 0 {
		return fmt.Errorf("no installation id")
	}
	d.out.Outbox = append(d.out.Outbox, store.ReconcileItem(d.out.InstallationID))
	return nil
}

func (d *delivery) installation() error {
	in := d.env.Installation
	if in == nil || in.ID == 0 {
		return fmt.Errorf("no installation object")
	}
	if d.env.Action == actionDeleted {
		d.add(&store.InstallationRemoved{ID: in.ID})
		return nil
	}
	d.add(&store.InstallationUpserted{Installation: in.Store(d.meta.App)})
	return d.reconcile()
}

// repository records the repository as the payload shows it, at once: a
// repository made private must leave other people's view now, not at the
// next reconciliation. The reconciliation still follows.
func (d *delivery) repository() error {
	r := d.env.Repository
	if r == nil || r.ID == 0 {
		return fmt.Errorf("no repository object")
	}
	if d.env.Action == actionDeleted {
		d.add(&store.RepoRemoved{ID: r.ID})
	} else {
		d.add(&store.RepoUpserted{Repo: r.Store(d.out.InstallationID, d.inScope())})
	}
	return d.reconcile()
}

type teamPayload struct {
	Team   *wire.Team `json:"team"`
	Member *wire.User `json:"member"`
	Scope  string     `json:"scope"`
}

func (d *delivery) team() error {
	var p teamPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Team == nil || d.env.Organization == nil {
		return fmt.Errorf("no team or organization object")
	}
	switch d.env.Action {
	case actionDeleted:
		d.add(&store.TeamDeleted{ID: p.Team.ID})
	case actionCreated, actionEdited:
		d.add(&store.TeamUpserted{Team: p.Team.Store(d.env.Organization.ID)})
	default:
		// added_to_repository and removed_from_repository change what
		// people can see, which is not the team tables' to record.
		return d.note()
	}
	return nil
}

func (d *delivery) membership() error {
	var p teamPayload
	if err := d.decode(&p); err != nil {
		return err
	}
	if p.Scope != eventTeam || p.Team == nil || d.env.Organization == nil {
		return d.note()
	}
	member := p.Member.Store()
	if member == nil {
		return fmt.Errorf("no member object")
	}
	d.add(&store.TeamMemberChanged{
		Team:    p.Team.Store(d.env.Organization.ID),
		Member:  *member,
		Removed: d.env.Action == actionRemoved,
	})
	return nil
}
