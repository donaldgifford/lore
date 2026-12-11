---
id: DESIGN-0002
title: "Integrations: Jira transitions and Slack and Discord notifications"
status: Draft
author: Donald Gifford
created: 2026-12-11
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# DESIGN-0002: Integrations: Jira transitions and Slack and Discord notifications

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
  - [Decisions at a glance](#decisions-at-a-glance)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
  - [What the core provides](#what-the-core-provides)
  - [Jira facts the design rests on](#jira-facts-the-design-rests-on)
  - [The noise problem](#the-noise-problem)
- [Detailed Design](#detailed-design)
  - [Architecture](#architecture)
  - [Jira](#jira)
    - [Finding keys](#finding-keys)
    - [Displaying status](#displaying-status)
    - [Closing phrases](#closing-phrases)
    - [When a transition fires](#when-a-transition-fires)
    - [Choosing a transition](#choosing-a-transition)
    - [Idempotency and failure](#idempotency-and-failure)
    - [Jira identity](#jira-identity)
    - [Creating tickets](#creating-tickets)
  - [Notification model](#notification-model)
  - [Visibility](#visibility)
  - [Identity mapping](#identity-mapping)
  - [CODEOWNERS routing](#codeowners-routing)
  - [Slack](#slack)
  - [Discord](#discord)
  - [The notifier interface](#the-notifier-interface)
- [API / Interface Changes](#api--interface-changes)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
- [Migration / Rollout Plan](#migration--rollout-plan)
- [Open Questions](#open-questions)
- [ADRs to record](#adrs-to-record)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

This design connects lore to the places work is tracked and discussed. It
builds on [DESIGN-0001](0001-lore-core-store-github-app-api-search-and-ui.md):
everything here is a consumer of the core's `outbox`, reads through the
core's service layer, and sends nothing to anyone the core's visibility
rule would not show it to.

Three pieces:

- **Jira.** lore finds Jira keys in pull requests and issues, shows each
  ticket's status beside the thread, and moves the ticket when a merged
  pull request carries a closing phrase. Because Jira statuses differ per
  project, lore targets a status *category* and lets a project override
  that with a named transition. It also creates tickets on request, which
  DESIGN-0003 exposes to agents.
- **Notifications.** A person is told directly, in Slack or Discord, when
  something needs them: a review request, a verdict on their pull request,
  an escalation from an agent. Channels receive only what configuration
  routes to them. Nothing is a firehose by default.
- **Identity and routing.** The mapping from a GitHub user to a Slack or
  Discord user, and from a `CODEOWNERS` entry to a person or a channel.

All delivery runs as Temporal workflows, so a Jira or Slack outage delays
messages and does not lose them.

### Decisions at a glance

| # | Decision | Section |
| - | -------- | ------- |
| 1 | Integrations consume the core `outbox`. They add no path into the core's tables other than their own | [Architecture](#architecture) |
| 2 | Linking pull requests to tickets stays with Atlassian's GitHub integration. lore adds status display and transitions | [Jira](#jira) |
| 3 | Jira keys are matched only against known project keys | [Finding keys](#finding-keys) |
| 4 | A transition is chosen by target status category, with a per-project override. Ambiguity means no transition and a visible flag | [Choosing a transition](#choosing-a-transition) |
| 5 | Transitions fire on merge to a configured branch, never on the phrase alone | [When a transition fires](#when-a-transition-fires) |
| 6 | lore acts in Jira as one service account and names the GitHub actor in a comment | [Jira identity](#jira-identity) |
| 7 | Direct messages by default. Channels are opt-in by route. Digests replace per-event messages where a person chooses | [Notification model](#notification-model) |
| 8 | A direct message is sent only if the recipient can see the repository | [Visibility](#visibility) |
| 9 | Slack identity comes from verified email with a manual link as fallback. Discord identity is always a manual link | [Identity mapping](#identity-mapping) |
| 10 | Chat messages link into lore. They carry no approve button and nothing else that writes to GitHub | [Slack](#slack) |
<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Detect Jira keys in titles, branch names and bodies, without false
  positives on things that look like keys.
- Show a ticket's summary and status on the thread and make `jira:KEY` a
  search filter.
- Move a ticket to done when a pull request that says it closes the ticket
  merges, and optionally to an in-review state when the pull request opens.
- Never guess a transition. Say what could not be done and why.
- Create a Jira ticket for a thread and put its key in the title.
- Tell the right person, once, in the tool they use.
- Route by `CODEOWNERS` for escalations.
- Per-person control over what arrives and how.
- Work at home (Discord, no Jira) and at work (Slack and Jira) from the
  same code with different configuration.
<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- Two-way sync. Jira changes do not alter pull requests.
- Replacing the Atlassian GitHub integration, or Atlassian smart commits
  where a team already uses them.
- Jira Data Center. Jira Cloud's REST API v3 only.
- Acting on a pull request from Slack or Discord
  ([OQ5](#open-questions)).
- Email, Teams, PagerDuty. The notifier interface allows them later.
- Posting every merge or review event to a channel.
- Managing Jira workflows, or creating transitions that do not exist.
<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

### What the core provides

From DESIGN-0001:

- `outbox` rows written in the same transaction as each state change:
  `pull.opened`, `pull.ready_for_review`, `pull.merged`, `pull.closed`,
  `review.requested`, `review.submitted`, `comment.created`,
  `mention.created`, `thread.assigned`, `sweep.finished`. This design adds
  consumers, and adds the kinds `agent.escalated` and `jira.needs_mapping`
  for DESIGN-0003 and itself.
- The service layer, with `Principal` and `AllowedRepos`.
- `act.Client`, for editing a pull request title as the acting person.
- `threads`, `pulls`, `pull_files`, `users`, `teams`, `team_members`.
- Contents read on the App, for `CODEOWNERS`.

### Jira facts the design rests on

- A Jira issue cannot be set to a status. It is moved by executing a
  **transition**, and the transitions available depend on the project's
  workflow and the issue's current status.
  `GET /rest/api/3/issue/{key}/transitions` lists what is available now,
  each with the status it leads `to`.
- Every status belongs to one of three **status categories**, whose keys
  are `new` (To Do), `indeterminate` (In Progress) and `done` (Done). The
  categories are fixed across Jira. Status names are not.
- A transition can require fields, most often `resolution`. Asking for
  `expand=transitions.fields` shows which.
- `POST /rest/api/3/issue/{key}/transitions` executes one by id.

### The noise problem

The existing practice of piping merge and review events into a channel
produces messages nobody acts on. The model here starts from the opposite
end: a message exists because a named person has something to do, and it
goes to that person.
<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Architecture

```mermaid
flowchart LR
  OB[(core outbox)]
  subgraph W["lored worker"]
    D[Dispatcher]
    JW[JiraWorkflow]
    NW[NotifyWorkflow]
    DG[DigestWorkflow]
  end
  JIRA[Jira Cloud]
  SL[Slack]
  DC[Discord]
  ING["lored ingest<br/>/slack/interactions"]
  PG[(Postgres<br/>integration tables)]

  OB --> D
  D --> JW --> JIRA
  D --> NW
  NW --> SL
  NW --> DC
  DG --> SL
  DG --> DC
  JW --> PG
  NW --> PG
  SL -- interactions --> ING --> PG
```

- **Dispatcher.** An activity loop that claims `outbox` rows of the kinds
  above and starts a workflow per row, with the row id as the workflow id
  so a row is handled once.
- **Integration packages** live under `internal/integrations/{jira,slack,discord}`
  and depend on the service layer. The core does not import them. With no
  integration configured, the dispatcher marks rows done and nothing else
  runs.
- **Secrets** (Jira credentials, Slack bot token and signing secret,
  Discord bot token and webhook URLs) are mounted files, sourced from
  OpenBao.

### Jira

#### Finding keys

A candidate key matches `\b[A-Z][A-Z0-9_]{1,9}-[1-9][0-9]*\b`. A candidate
is a key only if its prefix is a project key lore knows. Without that
check, `CVE-2026-1234`, `UTF-8` and `SHA-256` are all "tickets".

- Known projects are the union of `jira.projects` in configuration and, if
  `jira.discover_projects` is on, the list from
  `GET /rest/api/3/project/search`, refreshed daily.
- Sources, in order: pull request title, head branch name, body. Issue
  titles and bodies are scanned too.
- Results are stored in `thread_jira_keys` with the source, and written to
  the `jira_keys` attribute of the `threads` search index, so `jira:PLAT-123`
  finds every thread for a ticket.

Scanning runs when a `pull.opened`, title-change or body-change event is
dispatched.

#### Displaying status

The thread page and the list rows show each key as a chip with the
ticket's summary and status. lore fetches the issue
(`fields=summary,status,issuetype,assignee`) on first view and caches it
for five minutes in `jira_issue_cache`. A ticket the service account cannot
read shows as the bare key.

#### Closing phrases

A transition is requested by a phrase in the pull request title or body:
a closing word, optionally the words "jira ticket" or "jira issue", then a
key.

```text
closes PLAT-123
Fixes jira ticket PLAT-123
this closes jira ticket PLAT-123
resolves PLAT-123, PLAT-124
```

The closing words are GitHub's own: `close`, `closes`, `closed`, `fix`,
`fixes`, `fixed`, `resolve`, `resolves`, `resolved`, case-insensitive. A
comma-separated list of keys after one closing word applies to all of
them. A key that merely appears, as in a title prefix `PLAT-123: add
retry`, is a link and not a close request.

The parser is one function with a table test, and the thread page shows
what it understood ("will close PLAT-123 on merge") so nobody has to guess
whether a phrase took.

#### When a transition fires

| Trigger | Intent | Default |
| ------- | ------ | ------- |
| Pull request with a linked key is opened or marked ready | `in_review` | Off |
| Pull request with a closing phrase is merged into a configured branch | `done` | On |
| Pull request is closed without merging | none | Never transitions |

`done` fires only for merges into the repository's default branch unless
`jira.done_branches` lists others. A merge into a release branch or a
stacked pull request's parent does not close a ticket.

#### Choosing a transition

For a ticket and an intent:

1. Fetch the ticket's available transitions with their fields.
2. If the ticket's current status is already in the intent's target
   category, do nothing and record `already_there`.
3. If the project has an override for this intent, use the transition it
   names (by id or name). If that transition is not currently available,
   stop with `needs_mapping`.
4. Otherwise take the transitions whose `to` status is in the target
   category (`done` for the `done` intent, `indeterminate` for
   `in_review`).
   - Exactly one: use it.
   - None, or more than one: stop with `needs_mapping`.
5. If the chosen transition requires fields, fill them from the override's
   `fields`. A required field with no configured value is `needs_mapping`.
6. Execute the transition, then add a comment (see
   [Jira identity](#jira-identity)).

"More than one" is the common real case: a workflow with both Done and
Won't Do has two transitions into the `done` category. lore does not pick.

```hcl
jira "work" {
  site              = "https://example.atlassian.net"
  credentials_file  = "/var/run/secrets/lore/jira.json"
  discover_projects = true
  done_branches     = ["main", "master"]

  project "PLAT" {
    done {
      transition = "Done"
      fields     = { resolution = "Done" }
    }
    in_review {
      transition = "In Review"
    }
  }

  project "SEC" {
    done { transition = "Resolve Issue" }
    # no in_review block: opening a pull request never moves SEC tickets
  }
}
```

**`needs_mapping`** is a first-class outcome. It writes a
`jira.needs_mapping` outbox row, shows on the thread ("PLAT-123 was not
moved: two transitions lead to a done status, Done and Won't Do"), lists
the candidates on the admin page with the HCL to add, and notifies whoever
merged. Once the override exists, the transition can be retried from the
thread.

#### Idempotency and failure

- `JiraWorkflow` is keyed `(thread id, key, intent, merge commit)`. A
  redelivered merge event starts nothing new.
- Each attempt is a row in `jira_transitions` with the outcome: `done`,
  `already_there`, `needs_mapping`, `not_found`, `forbidden` or `failed`.
- 429 and 5xx responses retry with backoff, honouring `Retry-After`. 403
  and 404 do not retry.

#### Jira identity

lore authenticates to Jira as one service account per site, with
permission to browse, transition and comment in the configured projects,
and to create issues where ticket creation is enabled.

Jira's history will show the service account as the one who moved the
ticket, so lore adds a comment after each transition:

```text
Moved to Done by lore: pull request org/repo#412 was merged by @octocat.
https://github.com/org/repo/pull/412
```

Acting as the individual in Jira would need every person to authorise lore
against Atlassian separately. That is deferred ([OQ1](#open-questions)).

#### Creating tickets

`JiraService.CreateIssueForThread(thread, project, issue type, summary)`:

1. creates the issue, with a description that links the thread;
2. edits the pull request or issue title to `KEY: <title>`, through the
   acting principal's client (a person's token for a person; DESIGN-0003
   defines the agent case);
3. records the key in `thread_jira_keys`.

Allowed projects and the default issue type come from configuration
(`project "PLAT" { create { issue_type = "Task" } }`). If step 2 fails, the
ticket exists and the thread shows it as linked with a "title not updated"
note.

**Missing-key rule.** A `scope` can declare `require_jira_key = true`.
Threads in those repositories without a key are flagged in the inbox and
filterable (`jira:none`). lore does not block anything. Enforcement, if
wanted, is a repo-guardian control.

### Notification model

**An event becomes zero or more notifications.** The dispatcher starts a
`NotifyWorkflow` for an outbox row, which:

1. computes the audience from the event;
2. drops the actor (nobody is told about their own action) and drops bot
   users;
3. drops any recipient who cannot see the repository
   ([Visibility](#visibility));
4. applies each recipient's preference for that kind: `dm`, `digest` or
   `off`;
5. collapses duplicates inside a window (default 10 minutes) into one
   message, so five review comments are one notification;
6. resolves each recipient's chat identity and sends, or queues for the
   digest;
7. applies channel routes, independently of the per-person steps.

| Event | Audience | Default |
| ----- | -------- | ------- |
| Review requested from a person | That person | `dm` |
| Review requested from a team | Team members, or the team's route if one exists | `digest` |
| Review submitted on my pull request (approved, changes requested) | Author | `dm` |
| Comment on my pull request, or a reply in a thread I am in | Author and participants | `digest` |
| Mentioned or assigned | That person | `dm` |
| My pull request's checks failed after being green | Author | `dm` |
| Pull request merged | Author if someone else merged it | `off` |
| Sweep finished | Whoever started it | `dm` |
| Agent escalated a pull request (DESIGN-0003) | Code owners of the changed paths | `dm` |
| Jira transition needs mapping | Whoever merged, and admins | `dm` |

**Digests.** `DigestWorkflow` runs per person on a schedule they pick
(default weekdays, 09:00 in their time zone). It sends one message with
their inbox counts and the items queued since the last digest, grouped by
view, each linking into lore. An empty digest is not sent.

**Preferences** live in `notification_prefs` and are edited on a settings
page: per kind `dm`, `digest` or `off`, the digest schedule, quiet hours
(messages are held, not dropped) and which connected chat is primary.

**Channel routes** are configuration, because posting a repository's
activity to a channel is an administrator's decision about who may see it.

```hcl
route "platform-reviews" {
  match {
    owners = ["donaldgifford"]
    repos  = ["platform*", "homelab"]
    kinds  = ["agent.escalated", "review.requested.team"]
    teams  = ["platform"]
  }
  slack   { channel = "C0123456789" }
  discord { webhook_file = "/var/run/secrets/lore/discord-platform" }
}
```

A route with no `kinds` matches nothing. There is no "all events" setting.

### Visibility

A direct message about a thread is sent only if the recipient's
`AllowedRepos` contains the repository, resolved the same way the API
resolves it. A recipient who has never signed in to lore has no access set
and receives nothing except through a channel route. This is deliberate:
it keeps RFC-0001 Rule 1 intact for people outside lore, at the cost of
not notifying them until they sign in once.

Channel routes bypass per-person visibility by design. The safeguards are
that a route must name its repositories or owners and its kinds, and that
`lored config validate` prints, for each route, which repositories it would
expose to which channel.

Message content is kept to what is needed to decide whether to click:
repository, number, title, who and what. No diff text and no comment
bodies are sent to chat.

### Identity mapping

`identity_links` maps a lore user to an external id per provider, with the
source of the link.

| Provider | Automatic | Manual |
| -------- | --------- | ------ |
| Slack | Verified GitHub email looked up with `users.lookupByEmail`. Needs the App's Email addresses permission and the bot's `users:read.email` scope | "Connect Slack" on the settings page, using Sign in with Slack |
| Discord | None. Discord offers no lookup by email | "Connect Discord" with the `identify` scope, or a static map in configuration for a small server |
| Jira | Not mapped in this version | |

- Automatic Slack mapping runs when a person first signs in to lore and
  when a notification finds no link. A miss is cached for a day.
- Where GitHub emails do not match Slack emails (personal GitHub accounts
  at work), the manual link is the answer. For Enterprise Managed Users or
  SAML, the identity provider's name id is a better key
  ([OQ3](#open-questions)).
- A person with no link for any configured provider gets nothing by direct
  message. Their settings page says so.

### CODEOWNERS routing

Escalations and "who should look at this" need owners for a set of paths.

- lore reads `CODEOWNERS` from the default branch, from the first of
  `.github/CODEOWNERS`, `CODEOWNERS` and `docs/CODEOWNERS` that exists,
  with `read.Client`, and caches the parsed file per repository and commit.
- For each changed path, the last matching pattern wins, as in GitHub.
- Owners are users or teams. A user resolves through `identity_links`. A
  team resolves to a route whose `match.teams` names it, and otherwise to
  its members, capped (default 5) so a large team is not paged by direct
  message.
- No `CODEOWNERS` file, or no match: fall back to the route for the
  repository, then to the repository's admins as GitHub reports them.

### Slack

- **App.** A Slack app installed to the workspace with a bot user. Scopes:
  `chat:write`, `im:write`, `users:read`, `users:read.email`. The channel
  ids in routes are channels the bot has been invited to.
- **Sending.** `chat.postMessage` with Block Kit: a context line with the
  repository and number in mono, the title as a link into lore, one line
  saying what happened and who did it, and an "Open in lore" button that is
  a plain link.
- **Updating.** For collapsed notifications, lore keeps the message
  timestamp and uses `chat.update` so the message grows without adding new
  ones.
- **Interactions.** `POST /slack/interactions` on the `ingest` role
  verifies Slack's signing secret and timestamp. In this version it
  handles only "mute this thread" and "snooze", which write to
  `notification_prefs`.
- **Rate limits.** `chat.postMessage` is limited per channel at roughly one
  message a second. The send activity honours `Retry-After` on 429, and
  Temporal's retry policy does the waiting.

### Discord

Discord is the home deployment's chat.

- **Channel routes** use channel webhooks. A webhook URL is a secret and is
  read from a file.
- **Direct messages** need a bot that shares a server with the recipient.
  The bot token is optional. Without it, Discord delivery is channel-only,
  and per-person notifications mention the user (`<@id>`) in the route's
  channel if a link exists.
- **Format.** One embed: repository and number as the author line, the
  thread title as the linked title, one description line.
- **Rate limits.** Discord returns per-route limits in response headers and
  a `retry_after` on 429. The send activity honours both.

### The notifier interface

```go
type Notifier interface {
    Provider() string
    // Resolve returns the provider's id for a lore user, or ok=false.
    Resolve(ctx context.Context, user UserID) (id string, ok bool, err error)
    SendDirect(ctx context.Context, to string, m Message) (Receipt, error)
    SendChannel(ctx context.Context, target ChannelTarget, m Message) (Receipt, error)
    Update(ctx context.Context, r Receipt, m Message) error
}
```

`Message` is provider-neutral (subject thread, actor, verb, summary line,
link, severity). Each provider renders it. Adding a provider is one
package and one configuration block.
<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

- **ConnectRPC.** New `IntegrationService`: `ListConnections`,
  `StartConnect` and `Disconnect` for Slack and Discord links,
  `GetNotificationPrefs`, `SetNotificationPrefs`, `MuteThread`,
  `ListJiraKeys`, `CreateJiraIssueForThread`, `RetryJiraTransition`.
  `AdminService` gains `ListJiraNeedsMapping` and `PreviewRoutes`.
- **Thread and list responses** gain `jira` (keys with cached summary and
  status, and the parsed close intent).
- **Search** gains the `jira:` prefix, including `jira:none`.
- **HTTP.** `POST /slack/interactions` on `ingest`.
  `GET /auth/slack/callback` and `GET /auth/discord/callback` on the BFF.
- **Configuration.** New `jira`, `slack`, `discord` and `route` blocks, and
  `require_jira_key` on `scope`. `lored config validate` reports what each
  route exposes.
- **UI.** A settings page (connections, preferences, digest schedule), the
  Jira chip and close-intent line on threads, a `jira:none` inbox flag, and
  the admin needs-mapping list.
- **GitHub App.** Account permission Email addresses: read, if automatic
  Slack mapping is wanted.
- **Metrics.** Notifications by provider, kind and result; dispatcher lag;
  Jira transitions by outcome; identity lookups by result.
<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

| Table | Holds |
| ----- | ----- |
| `thread_jira_keys` | Thread, key, source (`title`, `branch`, `body`), close intent flag |
| `jira_issue_cache` | Key, summary, status, status category, fetched time |
| `jira_transitions` | Thread, key, intent, merge commit, chosen transition, outcome, detail, time |
| `identity_links` | Lore user, provider, external id, source (`email`, `oauth`, `config`), verified time |
| `identity_misses` | Lore user, provider, last tried. Stops repeated lookups |
| `notification_prefs` | Lore user, kind, mode, plus digest schedule, quiet hours, primary provider |
| `thread_mutes` | Lore user, thread, until |
| `notifications` | Outbox row, recipient or route, provider, state (`queued`, `sent`, `held`, `dropped` with reason), provider receipt, times |
| `codeowners_cache` | Repository, commit, parsed rules |

`notifications` records drops as well as sends, with the reason
(`not_visible`, `no_identity`, `pref_off`, `actor`, `muted`), so "why did
I not hear about this" has an answer.
<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

- **Key and phrase parsing.** Table tests, including the false-positive
  set (`CVE-…`, `UTF-8`, `SHA-256`, a key inside a URL, a key in a code
  block) and the phrase variants above.
- **Transition choice.** Table tests over recorded `transitions` responses:
  one done transition, two, none, an override that is unavailable, a
  required `resolution` with and without a configured value, already done.
- **Jira end to end.** A stub Jira in the k3d suite serving the endpoints
  used, with a workflow that has both Done and Won't Do, to assert that
  lore stops and reports.
- **Notification pipeline.** Given an event and fixtures, assert the exact
  set of `notifications` rows, including drops and their reasons. The
  visibility drop has its own test with a recipient who lacks access.
- **Collapse and digest.** Time-skipping Temporal tests.
- **Slack and Discord.** Stub servers for send, update, 429 handling and
  Slack signature verification, including a replayed and an expired
  timestamp.
- **CODEOWNERS.** GitHub's documented matching examples as a table, plus
  team fallback and the cap.
- **Route exposure.** A golden test of `lored config validate` output.
<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

Each integration is off until its block exists in configuration.

1. **Discord at home**, channel webhook only: one route for agent
   escalations and team review requests. Confirms the dispatcher and
   workflows end to end with the least setup.
2. **Per-person notifications at home.** Discord bot and manual links.
   Preferences and digests.
3. **Jira, display only.** Key detection, chips and `jira:` search, with
   transitions switched off (`jira.transitions = false`). Run until the
   detected keys look right.
4. **Jira transitions in report-only mode.** lore computes what it would
   do and records it in `jira_transitions` with outcome `dry_run`, without
   calling the transition endpoint. Review the needs-mapping list and write
   the overrides.
5. **Jira transitions on**, one project at a time.
6. **Slack**, in the work deployment, starting with direct messages for
   review requests only.
<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

| # | Question | Leaning |
| - | -------- | ------- |
| OQ1 | Should transitions be made as the individual, through per-person Atlassian authorisation, instead of a service account? | Service account plus comment for now. Revisit if Jira audit needs the person as the actor |
| OQ2 | Which Jira credential: a service account with a scoped API token, or an OAuth 2.0 app? | Whichever the Atlassian organisation allows. The client hides the difference |
| OQ3 | At work, is GitHub email to Slack email reliable, or should the SAML name id be the join key? | Measure the hit rate with a one-off script before choosing |
| OQ4 | Should the `in_review` intent exist at all, given the Atlassian integration can trigger automation rules on pull request events? | Keep it off by default. Teams with Jira automation should use that |
| OQ5 | Approve from Slack? The identity link and the stored GitHub token make it possible | Not yet. An approval should follow reading the diff, and the diff is in lore |
| OQ6 | Should a person who has never signed in to lore get direct messages? | No, per [Visibility](#visibility). Revisit if adoption stalls on it |
| OQ7 | Does lore need Jira webhooks to keep chips fresh? | No. A five minute cache on view is enough until someone complains |
| OQ8 | Should team review requests default to `digest` or to the team's channel? | Channel where a route exists, else digest |
<!--docz:open-questions:end-->

## ADRs to record

1. Integrations consume the core outbox and own only their own tables.
2. Jira transitions target a status category with per-project overrides,
   and never guess.
3. Transitions fire on merge to configured branches.
4. lore acts in Jira as a service account and attributes in a comment.
5. Direct messages require recipient visibility. Channel routes are
   explicit configuration.
6. Chat messages link to lore and carry no action that writes to GitHub.

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md),
  [DESIGN-0001](0001-lore-core-store-github-app-api-search-and-ui.md),
  [DESIGN-0003](0003-mcp-gateway-agent-identity-policy-and-tools.md)
- Jira Cloud REST API v3:
  [Issues, including transitions](https://developer.atlassian.com/cloud/jira/platform/rest/v3/api-group-issues/)
- [Atlassian: integrate Jira with GitHub](https://support.atlassian.com/jira-cloud-administration/docs/integrate-with-github/)
- GitHub:
  [Linking a pull request to an issue](https://docs.github.com/en/issues/tracking-your-work-with-issues/using-issues/linking-a-pull-request-to-an-issue)
  (the closing keywords),
  [About code owners](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners)
- Slack: [`chat.postMessage`](https://api.slack.com/methods/chat.postMessage),
  [`users.lookupByEmail`](https://api.slack.com/methods/users.lookupByEmail),
  [Verifying requests from Slack](https://api.slack.com/authentication/verifying-requests-from-slack)
- Discord: [Webhooks](https://discord.com/developers/docs/resources/webhook),
  [Rate limits](https://discord.com/developers/docs/topics/rate-limits)
<!--docz:references:end-->
