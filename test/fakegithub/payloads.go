package fakegithub

import (
	"strconv"
	"strings"
)

// Payload builders for the webhook events lore subscribes to (DESIGN-0001
// § The GitHub App), in GitHub's shape and trimmed to the fields that
// matter. Each takes the fake's own types, so a test changes a pull
// request on the fake and delivers the matching event, and returns a
// value for Deliver. Every payload carries installation.id and sender,
// and repository where GitHub sends one. Timestamps are RFC 3339 in UTC.

// Payload keys the builders repeat.
const (
	keyInstallation = "installation"
	keyPull         = "pull_request"
	keyChanges      = "changes"
	keyComment      = "comment"
	keyLabel        = "label"
	keyTeam         = "team"
	keyOrg          = "organization"
)

// zeroSHA is the commit id GitHub writes for no commit.
const zeroSHA = "0000000000000000000000000000000000000000"

// Actions of a pull_request event that carry more than the pull request.
const (
	actionLabeled              = "labeled"
	actionUnlabeled            = "unlabeled"
	actionReviewRequested      = "review_requested"
	actionReviewRequestRemoved = "review_request_removed"
	actionSynchronize          = "synchronize"
	actionAssigned             = "assigned"
	actionUnassigned           = "unassigned"
	actionClosed               = "closed"
	actionTransferred          = "transferred"
	actionRemoved              = "removed"
)

// EventOption names what one action of a pull_request event is about.
type EventOption func(*eventOptions)

type eventOptions struct {
	label    *Label
	assignee *User
	reviewer *User
	team     *Team
	before   string
	toRepo   *Repo
	toIssue  *Issue
}

// WithTransfer names where a transferred issue went: the repository and
// the issue as it is numbered there.
func WithTransfer(repo *Repo, issue *Issue) EventOption {
	return func(o *eventOptions) { o.toRepo, o.toIssue = repo, issue }
}

// WithLabel names the label of a labeled or unlabeled event. Without it a
// labeled event carries the pull request's last label.
func WithLabel(l Label) EventOption { return func(o *eventOptions) { o.label = &l } }

// WithAssignee names the person of an assigned or unassigned event.
// Without it an assigned event carries the pull request's last assignee.
func WithAssignee(u User) EventOption { return func(o *eventOptions) { o.assignee = &u } }

// WithRequestedReviewer names the person of a review_requested or
// review_request_removed event. Without it, and without
// WithRequestedTeam, the event carries the pull request's last requested
// user or, when it has none, its last requested team.
func WithRequestedReviewer(u User) EventOption { return func(o *eventOptions) { o.reviewer = &u } }

// WithRequestedTeam names the team of a review_requested or
// review_request_removed event.
func WithRequestedTeam(t *Team) EventOption { return func(o *eventOptions) { o.team = t } }

// WithBefore names the head commit a synchronize event replaced. Without
// it before is the all-zero commit id.
func WithBefore(sha string) EventOption { return func(o *eventOptions) { o.before = sha } }

// base is what every payload carries: the installation's id, the sender
// and, when given, the action and the repository.
func base(action string, repo *Repo, installationID int64, sender User) map[string]any {
	p := map[string]any{keyInstallation: map[string]any{"id": installationID}, "sender": userJSON(sender)}
	if action != "" {
		p[keyAction] = action
	}
	if repo != nil {
		p[keyRepository] = repoJSON(repo)
	}
	return p
}

// Ping is the event GitHub sends when the webhook is set up.
func Ping(appID int64) map[string]any {
	return map[string]any{
		"zen": "Design for failure.", "hook_id": 1,
		"hook": map[string]any{keyType: "App", "app_id": appID, "events": []string{
			keyPull, "pull_request_review", "pull_request_review_comment", keyIssues, "issue_comment",
			keyLabel, "check_suite", keyStatus, keyRepository, keyInstallation, "installation_repositories",
			"membership", keyTeam,
		}},
	}
}

// refJSON is a pull request's head or base.
func refJSON(ref, sha string) map[string]any { return map[string]any{"ref": ref, "sha": sha} }

// slimPullJSON is the pull_request object of a review or review comment
// event: the pull request without what GitHub leaves out of it there, the
// merge and the sizes.
func slimPullJSON(pr *PR) map[string]any {
	labels := make([]map[string]any, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		labels = append(labels, labelJSON(l))
	}
	teams := make([]map[string]any, 0, len(pr.RequestedTeams))
	for i := range pr.RequestedTeams {
		teams = append(teams, teamJSON(&pr.RequestedTeams[i]))
	}
	return map[string]any{
		"id": pr.databaseID(), keyNodeID: pr.nodeID(), keyNumber: pr.Number,
		keyTitle: pr.Title, keyBody: stringOrNil(pr.Body), keyState: pr.restState(),
		"draft": pr.Draft, "locked": pr.Locked, keyUser: userJSON(pr.Author),
		keyCreatedAt: formatTime(pr.CreatedAt), keyUpdatedAt: formatTime(pr.UpdatedAt),
		"closed_at": timeOrNil(pr.ClosedAt), "merged_at": timeOrNil(pr.MergedAt),
		"head": refJSON(pr.HeadRef, pr.HeadSHA), "base": refJSON(pr.BaseRef, pr.BaseSHA),
		"labels": labels, "assignees": usersJSON(pr.Assignees),
		"requested_reviewers": usersJSON(pr.RequestedUsers), "requested_teams": teams,
	}
}

// pullJSON is the pull_request object of a pull_request event.
func pullJSON(pr *PR) map[string]any {
	p := slimPullJSON(pr)
	p["merged"] = pr.state() == StateMerged
	p["merged_by"] = nil
	if pr.MergedBy != nil {
		p["merged_by"] = userJSON(*pr.MergedBy)
	}
	p["additions"] = pr.Additions
	p["deletions"] = pr.Deletions
	p["changed_files"] = len(pr.Files)
	p["comments"] = len(pr.Comments)
	p["review_comments"] = len(pr.ReviewComments)
	return p
}

// PullRequestEvent is a pull_request event (opened, edited, closed,
// reopened, labeled, assigned, review_requested, synchronize, ...) with
// the full pull_request object. A labeled or unlabeled event also carries
// label, an assigned or unassigned one assignee, a review_requested or
// review_request_removed one requested_reviewer or requested_team, and a
// synchronize one before and after; the options say which.
func PullRequestEvent(action string, repo *Repo, installationID int64, pr *PR, sender User, opts ...EventOption) map[string]any {
	var o eventOptions
	for _, opt := range opts {
		opt(&o)
	}
	p := base(action, repo, installationID, sender)
	p[keyNumber] = pr.Number
	p[keyPull] = pullJSON(pr)
	switch action {
	case actionLabeled, actionUnlabeled:
		if o.label == nil && action == actionLabeled && len(pr.Labels) > 0 {
			o.label = &pr.Labels[len(pr.Labels)-1]
		}
		if o.label != nil {
			p[keyLabel] = labelJSON(*o.label)
		}
	case actionAssigned, actionUnassigned:
		if o.assignee == nil && action == actionAssigned && len(pr.Assignees) > 0 {
			o.assignee = &pr.Assignees[len(pr.Assignees)-1]
		}
		if o.assignee != nil {
			p["assignee"] = userJSON(*o.assignee)
		}
	case actionReviewRequested, actionReviewRequestRemoved:
		addRequested(p, pr, &o)
	case actionSynchronize:
		p["before"] = orDefault(o.before, zeroSHA)
		p["after"] = pr.HeadSHA
	}
	return p
}

// addRequested adds the reviewer a review request event is about.
func addRequested(p map[string]any, pr *PR, o *eventOptions) {
	const reviewer, team = "requested_reviewer", "requested_team"
	switch {
	case o.team != nil:
		p[team] = teamJSON(o.team)
	case o.reviewer != nil:
		p[reviewer] = userJSON(*o.reviewer)
	case len(pr.RequestedUsers) > 0:
		p[reviewer] = userJSON(pr.RequestedUsers[len(pr.RequestedUsers)-1])
	case len(pr.RequestedTeams) > 0:
		p[team] = teamJSON(&pr.RequestedTeams[len(pr.RequestedTeams)-1])
	}
}

// PullRequestReviewEvent is a pull_request_review event (submitted,
// edited, dismissed): the review, its state in lower case as a webhook
// has it, and the pull_request without its merge and sizes.
func PullRequestReviewEvent(action string, repo *Repo, installationID int64, pr *PR, review *Review, sender User) map[string]any {
	p := base(action, repo, installationID, sender)
	rv := reviewJSON(review)
	rv[keyState] = strings.ToLower(review.State)
	p["review"] = rv
	p[keyPull] = slimPullJSON(pr)
	return p
}

// PullRequestReviewCommentEvent is a pull_request_review_comment event
// (created, edited, deleted): the comment and the pull_request without
// its merge and sizes.
func PullRequestReviewCommentEvent(
	action string, repo *Repo, installationID int64, pr *PR, comment *ReviewComment, sender User,
) map[string]any {
	p := base(action, repo, installationID, sender)
	p[keyComment] = reviewCommentJSON(comment)
	p[keyPull] = slimPullJSON(pr)
	return p
}

// IssueCommentEvent is an issue_comment event (created, edited, deleted)
// on a pull request's conversation. GitHub sends the pull request as an
// issue whose pull_request key marks it as one.
func IssueCommentEvent(action string, repo *Repo, installationID int64, pr *PR, comment *Comment, sender User) map[string]any {
	p := base(action, repo, installationID, sender)
	number := strconv.Itoa(pr.Number)
	p[keyIssue] = map[string]any{
		keyNumber: pr.Number, keyTitle: pr.Title, keyState: pr.restState(), keyUser: userJSON(pr.Author),
		keyUpdatedAt: formatTime(pr.UpdatedAt),
		keyPull: map[string]any{
			"url":       "https://api.github.com/repos/" + repo.FullName() + "/pulls/" + number,
			keyHTMLURL:  "https://github.com/" + repo.FullName() + "/pull/" + number,
			"merged_at": timeOrNil(pr.MergedAt),
		},
	}
	p[keyComment] = commentJSON(comment)
	return p
}

// issueJSON is the issue object of an issues or issue_comment event: a
// plain issue has no pull_request key. Its state reason is lower case, as
// REST has it.
func issueJSON(is *Issue) map[string]any {
	labels := make([]map[string]any, 0, len(is.Labels))
	for _, l := range is.Labels {
		labels = append(labels, labelJSON(l))
	}
	return map[string]any{
		"id": is.databaseID(), keyNodeID: is.nodeID(), keyNumber: is.Number,
		keyTitle: is.Title, keyBody: stringOrNil(is.Body), keyState: strings.ToLower(is.state()),
		"state_reason": stringOrNil(strings.ToLower(is.StateReason)),
		"locked":       is.Locked, keyUser: userJSON(is.Author), "comments": len(is.Comments),
		keyCreatedAt: formatTime(is.CreatedAt), keyUpdatedAt: formatTime(is.UpdatedAt),
		"closed_at": timeOrNil(is.ClosedAt), "labels": labels, "assignees": usersJSON(is.Assignees),
	}
}

// IssuesEvent is an issues event (opened, edited, closed, reopened,
// labeled, assigned, deleted, transferred, ...) on a plain issue, which
// is not a pull request. A labeled or unlabeled event also carries label
// and an assigned or unassigned one assignee, as for PullRequestEvent; a
// transferred one carries changes.new_issue and changes.new_repository,
// from WithTransfer.
func IssuesEvent(action string, repo *Repo, installationID int64, is *Issue, sender User, opts ...EventOption) map[string]any {
	var o eventOptions
	for _, opt := range opts {
		opt(&o)
	}
	p := base(action, repo, installationID, sender)
	p[keyIssue] = issueJSON(is)
	switch action {
	case actionLabeled, actionUnlabeled:
		if o.label == nil && action == actionLabeled && len(is.Labels) > 0 {
			o.label = &is.Labels[len(is.Labels)-1]
		}
		if o.label != nil {
			p[keyLabel] = labelJSON(*o.label)
		}
	case actionAssigned, actionUnassigned:
		if o.assignee == nil && action == actionAssigned && len(is.Assignees) > 0 {
			o.assignee = &is.Assignees[len(is.Assignees)-1]
		}
		if o.assignee != nil {
			p["assignee"] = userJSON(*o.assignee)
		}
	case actionTransferred:
		if o.toRepo != nil && o.toIssue != nil {
			p[keyChanges] = map[string]any{"new_issue": issueJSON(o.toIssue), "new_repository": repoJSON(o.toRepo)}
		}
	}
	return p
}

// IssueCommentOnIssueEvent is an issue_comment event (created, edited,
// deleted) on a plain issue: the whole issue, and the comment.
func IssueCommentOnIssueEvent(action string, repo *Repo, installationID int64, is *Issue, comment *Comment, sender User) map[string]any {
	p := base(action, repo, installationID, sender)
	p[keyIssue] = issueJSON(is)
	p[keyComment] = commentJSON(comment)
	return p
}

// LabelEvent is a label event (created, edited, deleted) on a
// repository's label. previousName, when not empty, is the name an edited
// label had before, sent as changes.name.from.
func LabelEvent(action string, repo *Repo, installationID int64, label Label, previousName string, sender User) map[string]any {
	p := base(action, repo, installationID, sender)
	p[keyLabel] = labelJSON(label)
	if previousName != "" {
		p[keyChanges] = map[string]any{keyName: map[string]any{keyFrom: previousName}}
	}
	return p
}

// InstallationEvent is an installation event (created, deleted, suspend,
// unsuspend, new_permissions_accepted) listing repos.
func InstallationEvent(action string, in *Installation, sender User, repos ...Repo) map[string]any {
	p := base(action, nil, in.ID, sender)
	p[keyInstallation] = installationJSON(in, in.AppID)
	p["repositories"] = shortRepos(repos)
	return p
}

// InstallationRepositoriesEvent is an installation_repositories event:
// added lists repos under repositories_added, removed under
// repositories_removed.
func InstallationRepositoriesEvent(action string, in *Installation, sender User, repos ...Repo) map[string]any {
	p := base(action, nil, in.ID, sender)
	p[keyInstallation] = installationJSON(in, in.AppID)
	p["repository_selection"] = SelectionSelected
	key, other := "repositories_added", "repositories_removed"
	if action == actionRemoved {
		key, other = other, key
	}
	p[key] = shortRepos(repos)
	p[other] = []map[string]any{}
	return p
}

// shortRepos is the repository list installation events carry.
func shortRepos(repos []Repo) []map[string]any {
	out := make([]map[string]any, 0, len(repos))
	for i := range repos {
		r := &repos[i]
		out = append(out, map[string]any{"id": r.ID, keyName: r.Name, keyFullName: r.FullName(), keyPrivate: r.Private})
	}
	return out
}

// RepositoryEvent is a repository event (created, deleted, archived,
// unarchived, privatized, publicized, edited, renamed, transferred);
// edited carries a default branch change from "master", renamed a name
// change from "old-name".
func RepositoryEvent(action string, repo *Repo, installationID int64, sender User) map[string]any {
	p := base(action, repo, installationID, sender)
	switch action {
	case "edited":
		p[keyChanges] = map[string]any{"default_branch": map[string]any{keyFrom: "master"}}
	case "renamed":
		p[keyChanges] = map[string]any{keyRepository: map[string]any{keyName: map[string]any{keyFrom: "old-name"}}}
	}
	return p
}

// orgJSON is the organization an organisation-wide event carries.
func orgJSON(org User) map[string]any { return map[string]any{keyLogin: org.Login, "id": org.ID} }

// TeamEvent is a team event (created, deleted, edited) in organisation
// org.
func TeamEvent(action string, org User, installationID int64, team *Team, sender User) map[string]any {
	p := base(action, nil, installationID, sender)
	p[keyTeam] = teamJSON(team)
	p[keyOrg] = orgJSON(org)
	return p
}

// MembershipEvent is a membership event: member was added to or removed
// from team. action is "added" or "removed".
func MembershipEvent(action string, org User, installationID int64, team *Team, member, sender User) map[string]any {
	p := base(action, nil, installationID, sender)
	p["scope"] = keyTeam
	p["member"] = userJSON(member)
	p[keyTeam] = teamJSON(team)
	p[keyOrg] = orgJSON(org)
	return p
}

// CheckSuiteEvent is a check_suite completed event for the commit
// headSHA, naming the pull requests whose head it is.
func CheckSuiteEvent(repo *Repo, installationID int64, headSHA string, prNumbers []int, sender User) map[string]any {
	p := base("completed", repo, installationID, sender)
	pulls := make([]map[string]any, 0, len(prNumbers))
	for _, n := range prNumbers {
		pulls = append(pulls, map[string]any{keyNumber: n})
	}
	p["check_suite"] = map[string]any{"head_sha": headSHA, "pull_requests": pulls}
	return p
}

// StatusEvent is a status event for the commit sha. It has no action and
// names no pull request; its state is always "success".
func StatusEvent(repo *Repo, installationID int64, sha string, sender User) map[string]any {
	p := base("", repo, installationID, sender)
	p["sha"] = sha
	p[keyState] = "success"
	p["context"] = "fakegithub"
	return p
}
