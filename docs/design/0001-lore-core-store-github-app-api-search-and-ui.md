---
id: DESIGN-0001
title: "lore core: store, GitHub App, API, search and UI"
status: Draft
author: Donald Gifford
created: 2026-12-11
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# DESIGN-0001: lore core: store, GitHub App, API, search and UI

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
  - [Decisions at a glance](#decisions-at-a-glance)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
  - [What exists to build on](#what-exists-to-build-on)
  - [What is new here](#what-is-new-here)
  - [The GitHub facts the design rests on](#the-github-facts-the-design-rests-on)
- [Detailed Design](#detailed-design)
  - [Components](#components)
  - [Scope](#scope)
  - [The GitHub App](#the-github-app)
  - [Two clients](#two-clients)
  - [The store](#the-store)
  - [Ingestion](#ingestion)
  - [Sign-in and tokens](#sign-in-and-tokens)
  - [Visibility](#visibility)
  - [The inbox](#the-inbox)
  - [Threads and search](#threads-and-search)
  - [Diffs](#diffs)
  - [Review](#review)
  - [Actions](#actions)
  - [Sweeps](#sweeps)
  - [The API](#the-api)
  - [The UI](#the-ui)
  - [Observability](#observability)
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

This is the core of lore ([RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md)):
the service that ingests pull requests and issues from one or more GitHub
organisations, stores them, and serves them to people through an API, a
search index and a UI with an inbox, a review screen and bulk actions.

The design in one paragraph: a GitHub App delivers webhooks to an `ingest`
role, which appends them to a Postgres event log and updates the tables the
UI reads. Meilisearch is a derived index, rebuilt from Postgres at any time.
People sign in by authorising the GitHub App. The API computes, per person,
the set of repositories GitHub lets them access and filters every read and
every search by it. Anything a person does (approve, comment, close, sweep)
is sent to GitHub with that person's own token. Temporal runs the work that
must survive a restart: backfill, repair, index sync and sweeps.

DESIGN-0002 (integrations) and DESIGN-0003 (MCP) build on the store, the
access model and the action layer defined here, and add nothing to them
that this document does not name as an extension point.

### Decisions at a glance

| # | Decision | Section |
| - | -------- | ------- |
| 1 | One binary, `lored`, with roles `api`, `ingest` and `worker`, plus a UI image. Same shape as `boopd` | [Components](#components) |
| 2 | Postgres is the record: an append-only event log plus projections. Meilisearch is derived | [The store](#the-store) |
| 3 | Sign-in is the GitHub App's user authorisation, not the OIDC provider | [Sign-in and tokens](#sign-in-and-tokens) |
| 4 | Visibility is a per-person repository set from GitHub, cached, applied in one middleware and one search filter | [Visibility](#visibility) |
| 5 | Reads use installation tokens narrowed to read-only. Writes use the person's token only | [Two clients](#two-clients) |
| 6 | Webhooks are hints. A debounced GraphQL sync is the truth for pull request state | [Ingestion](#ingestion) |
| 7 | Sweeps are Temporal workflows, paced under GitHub's write limits, with each item pinned to a head commit | [Sweeps](#sweeps) |
| 8 | Diffs are fetched on demand with the person's token and never stored | [Diffs](#diffs) |
| 9 | The API is ConnectRPC. This departs from the OpenAPI convention in boop, repo-guardian and docz-api | [The API](#the-api) |
| 10 | The UI is built on `@donaldgifford/design-system` with the same BFF as boop | [The UI](#the-ui) |

Each row becomes an ADR when this design is approved
([ADRs to record](#adrs-to-record)).
<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Ingest pull requests, issues, reviews, review comments and issue comments
  for every repository in scope, across several organisations and several
  App installations.
- Scope by organisation and repository in configuration, on top of what the
  App installation allows.
- Show a person only repositories GitHub lets them read (RFC-0001 Rule 1).
- An inbox per person: authored, waiting on their review, recently merged or
  closed, with the reason each item is where it is.
- A thread list and thread page in the style of nixlore: number, title,
  author, last activity, reply count, labels, filters for kind and state.
- Search across titles, bodies, comments and changed paths.
- A review screen that renders a diff with `@pierre/diffs`, takes line
  comments, submits a review and moves to the next pull request by keyboard.
- Approve, request changes, comment, close and label, singly or as a sweep,
  performed with the person's own token (RFC-0001 Rule 2).
- Survive webhook loss, restarts and rate limits without manual repair.
- An extension point for integrations (an outbox) and for agents (a service
  layer shared by every transport).
<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- Forgejo or any forge other than github.com and GitHub Enterprise Cloud.
- A mailing-list archive, a cloneable mirror or an Atom feed.
- Replacing GitHub for writing code review suggestions, resolving merge
  conflicts or editing files.
- Merging from lore in the first version ([OQ6](#open-questions)).
- Renovate run data, findings and update assessment. Those are boop's. lore
  links to boop for a pull request boop opened.
- CI detail. lore stores the check rollup (passing, failing, pending) and
  links out for logs.
- Jira, Slack, Discord (DESIGN-0002) and MCP (DESIGN-0003).
- Organisation-level analytics such as review latency dashboards. The data
  supports them and they are a later design.
<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

### What exists to build on

lore is the fourth service of this shape. The earlier three settle most of
the conventions, and this design follows them unless it says otherwise.

| Need | Existing answer | Where |
| ---- | --------------- | ----- |
| Event log with projections, written in one transaction | "Append and apply" | boop DESIGN-0004, `internal/store` |
| Webhook receive, verify, route | `ingest` role | boop DESIGN-0003, `internal/ingest` |
| GitHub App clients, token minting, rate-limit reading, error classes | `internal/platform/github` | boop, copied from renovate-operator |
| Rate budget per installation | `InstallationWorkflow`, budget read from `/rate_limit` | boop ADR-0008, repo-guardian DESIGN-0021 |
| Temporal config, mTLS and OIDC dial, worker options | `internal/temporal` | boop, repo-guardian v2 |
| Per-request allowed-repository set and existence hiding | `authorize.Authorizer`, `AllowedRepos` | docz-api `internal/authorize` |
| GitHub sign-in provider and session store | `internal/auth/github.go`, `internal/session` | docz-api |
| Meilisearch client, index settings, injected filter | `internal/search` | docz-api DESIGN-0001, DESIGN-0005 |
| HCL configuration | `hclkit` | boop `boopd.hcl` |
| BFF and SPA toolchain | Bun, Hono, Vite, React 19, TanStack Router and Query | boop `ui/`, repo-guardian `ui/` |
| Components, tokens, shell | `@donaldgifford/design-system` | boop DESIGN-0004, repo-guardian DESIGN-0039 |
| Fake GitHub for end-to-end tests | `test/fakegithub` | boop |

boop ADR-0007 moves the shared Go pieces into `donaldgifford/x`. lore
imports them from `x` if that extraction has landed when work starts, and
otherwise copies with the source recorded in each package doc, as boop did.
lore does not import boop, repo-guardian or docz-api.

### What is new here

Three things none of those services do:

1. **Repository-level visibility from GitHub.** boop and repo-guardian map
   OIDC groups to organisations. docz-api built the seam and shows every
   repository to every signed-in user. lore has to fill the seam for real.
2. **Acting as the person.** The others write to GitHub as their bot.
3. **Volume and variety of events.** boop reacts to a few event types on
   repositories with a Renovate config. lore takes every pull request,
   issue, review and comment event in scope.

### The GitHub facts the design rests on

- A GitHub App user access token can reach only what both the person and
  the App can reach, and has only the permissions both have. It expires
  after 8 hours and comes with a refresh token valid for 6 months. Using a
  refresh token invalidates it and the old access token.
- `GET /user/installations` and
  `GET /user/installations/{installation_id}/repositories`, called with a
  user access token, list the installations and repositories that person
  can access through the App. Each repository carries the person's
  `permissions`.
- An installation access token can be requested with a subset of the App's
  permissions and a subset of repositories.
- A private GitHub App can be installed only on the account that owns it.
  Installing on other organisations needs the App set to "Any account", or
  an enterprise-owned App.
- GitHub's secondary rate limits cap content-creating requests. The
  documented guidance is no more than 80 per minute and 500 per hour, with
  at least a second between writes.
- Webhook deliveries carry `X-GitHub-Delivery` (unique per delivery) and
  `X-Hub-Signature-256`. Failed deliveries can be listed and redelivered
  through the App's hook deliveries API.

The numbers in the fifth point are GitHub's published guidance at the time
of writing and are read from configuration, not compiled in.
<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Components

```mermaid
flowchart LR
  GH[GitHub]
  subgraph L["lored — one binary, three roles"]
    ING["ingest<br/>webhooks"]
    API["api<br/>ConnectRPC · auth"]
    WRK["worker<br/>Temporal activities"]
  end
  UI["lored-ui<br/>Bun BFF + SPA"]
  PG[(Postgres<br/>events · projections)]
  MS[(Meilisearch)]
  TP[Temporal]
  BAO[OpenBao<br/>transit key]
  U((Person))

  GH -- webhooks --> ING
  ING --> PG
  ING -- signal --> TP
  TP --> WRK
  WRK -- installation token, read only --> GH
  WRK --> PG
  WRK --> MS
  U --> UI --> API
  API --> PG
  API --> MS
  API -- person's token --> GH
  API -- start sweep --> TP
  WRK -- person's token, sweeps --> GH
  API --> BAO
  WRK --> BAO
```

| Role | Does | Holds |
| ---- | ---- | ----- |
| `ingest` | Receives and verifies webhooks, appends events, applies projections, signals sync workflows | Webhook secret, database writer role |
| `api` | Serves ConnectRPC, runs sign-in, resolves visibility, performs single actions, starts sweeps | App client secret, database reader and writer roles, transit access |
| `worker` | Runs Temporal activities: backfill, sync, repair, index, sweeps | App private key, database writer role, Meilisearch key, transit access |
| `lored-ui` | Bun and Hono BFF and the static SPA. Holds the session cookie, proxies to `api` | Session encryption key |

Naming follows boop: repository `lore`, service `lored` (binary, image,
chart, Temporal namespace), GitHub App `lore`. DESIGN-0003 adds a second
App, `lore-agent`.

### Scope

Two layers decide what lore ingests.

1. **The installation.** An organisation owner installs the App on all
   repositories or on selected ones. lore cannot see anything else.
2. **`lored.hcl`.** Narrows each installation. A repository is in scope if
   its installation is listed and it passes that block's filters.

```hcl
app "home" {
  app_id           = 123456
  private_key_file = "/var/run/secrets/lore/home.pem"
}

scope "donaldgifford" {
  app      = "home"
  include  = ["*"]
  exclude  = ["*-test-repo*", "scratch*"]
  archived = false
  forks    = false
}

scope "some-other-org" {
  app     = "home"
  include = ["platform", "infra-live", "docs"]
}

sync {
  backfill_since  = "2024-01-01"   # ignore threads closed before this
  comment_bodies  = true           # false stores metadata only
}
```

`include` and `exclude` are globs on the repository name. A repository
that leaves scope (uninstalled, excluded, archived) is marked `out_of_scope`
and hidden. Its rows are removed by a retention job after a grace period,
so a mistaken exclude is recoverable.

Several `app` blocks are allowed. The work organisation uses a different,
enterprise-owned App from the home one, and one lore deployment per
environment is expected, not one deployment spanning both.

### The GitHub App

Permissions for the `lore` App:

| Permission | Level | Why |
| ---------- | ----- | --- |
| Repository: Metadata | Read | Required. Repository list and visibility |
| Repository: Pull requests | Read and write | Read to ingest. Write so a person's token can review, comment, label and close |
| Repository: Issues | Read and write | Read to ingest. Write so a person's token can comment, label and close |
| Repository: Contents | Read | Diffs, and `CODEOWNERS` for DESIGN-0002 |
| Repository: Checks | Read | Check rollup |
| Repository: Commit statuses | Read | Status rollup |
| Organization: Members | Read | Team membership, for team review requests |
| Account: Email addresses | Read | Identity mapping in DESIGN-0002. Can be left off until then |

The write levels exist because a user access token is the intersection of
the App's permissions and the person's. See [Two clients](#two-clients) for
why the App itself never uses them.

Subscribed events: `pull_request`, `pull_request_review`,
`pull_request_review_comment`, `pull_request_review_thread`, `issues`,
`issue_comment`, `label`, `check_suite`, `status`, `repository`,
`installation`, `installation_repositories`, `member`, `membership`,
`team`, `team_add`, `organization` and `github_app_authorization`.
`check_run` is left off: it is high volume and the rollup is read during
sync.

App settings: "Expire user authorization tokens" on, "Request user
authorization (OAuth) during installation" off, callback URL
`https://<lore>/auth/github/callback`, webhook URL
`https://<lore-ingest>/webhooks/github`.

### Two clients

The code has two GitHub client types and no way to convert one to the
other.

- **`read.Client`** is built from an installation token that `worker`
  requests with `permissions` narrowed to the read levels above. It has no
  methods that write. Ingestion, sync and backfill use it.
- **`act.Client`** is built from one person's user access token. It has the
  write methods. It is constructed only from a `Principal` that came through
  sign-in, and each call records an audit row before it is sent.

No code path in this design writes to GitHub with an installation token.
DESIGN-0003 adds a third client for the `lore-agent` App and does not
change these two.

### The store

Postgres is the record. The shape is boop DESIGN-0004's: an append-only
`events` table and projection tables updated in the same transaction.

- **Append and apply.** `ingest` and `worker` call one function that
  inserts the event and updates the projections it affects, in one
  transaction. A projection can be rebuilt by replaying `events`.
- **Idempotency.** Webhook events are keyed by `X-GitHub-Delivery`. Sync
  results are keyed by `(node_id, updated_at)`. Replays are no-ops.
- **Ordering.** GitHub does not order deliveries. Projections never trust
  a payload to be newer than what they hold: a row is replaced only when the
  incoming `updated_at` is later, and anything stateful about a pull request
  comes from sync, not from payload order.
- **An outbox.** The same transaction writes an `outbox` row for anything
  downstream cares about (index this thread, a review was requested, a pull
  request merged). The index syncer consumes it here. DESIGN-0002 consumes
  it for Jira and notifications.

Tables are listed under [Data Model](#data-model).

### Ingestion

```mermaid
sequenceDiagram
  participant GH as GitHub
  participant I as ingest
  participant PG as Postgres
  participant T as Temporal
  participant W as worker
  GH->>I: webhook (pull_request.synchronize)
  I->>I: verify signature, dedup delivery id
  I->>PG: append event, apply projection, write outbox
  I->>T: SignalWithStart SyncThread(repo, number)
  I-->>GH: 202
  T->>W: SyncThread after debounce
  W->>GH: GraphQL pull request query (read-only token)
  W->>PG: append sync event, apply, write outbox
  W->>T: IndexBatch picks up outbox
```

**Webhooks are hints.** A payload is applied directly where it is complete
and order does not matter: a new comment, a new review, a label. Anything
that is a function of several events (review decision, check rollup,
requested reviewers, mergeability, changed files) is not derived from
payloads. Instead the event signals a `SyncThread` workflow for that pull
request.

**`SyncThread`** is a short workflow keyed `thread/<repo id>/<number>`. It
waits a debounce interval (default 5 s) so a burst of events becomes one
sync, then runs one GraphQL query that returns the pull request's title,
body, state, draft flag, author, labels, assignees, review requests, latest
review per reviewer, `reviewDecision`, `mergeable`, `statusCheckRollup`,
head and base, and the first page of changed files. Further pages of files
are fetched only when the first page is full. Issues use a
smaller query. The result is applied the same way an event is.

**Backfill.** When a repository enters scope, `BackfillRepo` pages through
its pull requests and issues with GraphQL, newest first, back to
`sync.backfill_since`, then comments and reviews for each. It is gated by
the installation's budget so a large backfill cannot starve live sync, and
it checkpoints its cursor so a restart resumes. Threads appear in the UI as
they land, with a banner on the repository until backfill completes.

**Repair.** A scheduled `RepairWorkflow` per installation:

1. lists failed webhook deliveries from the App's hook deliveries API since
   the last run and requests redelivery;
2. lists pull requests and issues updated since the last successful run
   (one search per organisation, by `updated`) and signals `SyncThread` for
   any whose `updated_at` is later than the stored one;
3. reconciles the repository list against the installation and
   `lored.hcl`.

Step 2 is what makes an outage self-healing: lore does not depend on every
webhook arriving.

**Budget.** All `read.Client` traffic for an installation goes through the
`InstallationWorkflow` budget from boop and repo-guardian, which reads
`/rate_limit` for REST and GraphQL and admits work against it. Live sync has
priority over repair, and repair over backfill.

**Teams.** Team review requests need team membership. `member`,
`membership` and `team` events maintain `teams` and `team_members`, with a
full refresh per organisation in the repair workflow.

### Sign-in and tokens

People sign in by authorising the `lore` GitHub App, using the web
application flow with PKCE. The BFF runs the flow, as boop's BFF runs OIDC.

1. The BFF redirects to GitHub's authorise URL with a `state` and a PKCE
   challenge.
2. On callback, the BFF sends the code to `api`, which exchanges it for a
   user access token and refresh token, reads `GET /user`, upserts the
   `users` row and stores the tokens.
3. The BFF sets an encrypted `__Host-lore_session` cookie holding only the
   lore user id and a session id. The browser never holds a GitHub token.

**Token storage.** `user_tokens` holds the access token, refresh token and
both expiries, encrypted with OpenBao's transit engine. The database holds
ciphertext, and the key never leaves OpenBao. `api` and `worker` are the
only roles with transit access.

**Refresh.** A refresh token is single use, so two concurrent refreshes
would invalidate each other. Refresh takes a row lock on `user_tokens`,
re-reads, and refreshes only if the token is still the expiring one. The
loser of the race reads the winner's result.

**Revocation.** A `github_app_authorization` event with action `revoked`
deletes that person's tokens and sessions. A 401 from GitHub on a user
token does the same and sends the person back through sign-in. A refresh
token that has expired (six months without use) has the same effect.

**Why not the OIDC provider.** boop and repo-guardian authenticate against
Keycloak and map groups to organisations. lore needs repository-level
visibility and a token to act with, and both come only from the person
authorising the App. Running OIDC as well would add a second identity to
link without removing the GitHub step. DESIGN-0003 does use the OIDC
provider, for agents.

### Visibility

This is RFC-0001 Rule 1, and it is implemented once.

**The set.** For a person, `AllowedRepos` is the set of repository ids that
are in lore's scope and that GitHub lists for them. It is computed by
calling `GET /user/installations` and, for each,
`GET /user/installations/{id}/repositories` with the person's token, and
intersecting with in-scope repositories. Each entry keeps the person's
`permissions` (`pull`, `push`, `admin`), which the UI uses to grey out
actions GitHub would refuse.

**The cache.** The result is stored in `user_repo_access` with a
`refreshed_at`. It is used for up to 10 minutes (configurable) and
refreshed in the background when older than half that, so a request rarely
waits on GitHub. Events that change access (`member`,
`membership`, `team`, `team_add`, `repository` privatised or transferred,
`installation_repositories`) mark the affected people's rows stale, which
forces a refresh on their next request.

The window is a deliberate trade: someone removed from a repository can
keep seeing lore's copy of its threads for up to the cache age if the
invalidating event is missed. Writes are not affected, because GitHub
checks the person's token on every write.

**Enforcement.** One ConnectRPC interceptor resolves `AllowedRepos` for the
principal and puts it in the request context, as docz-api's
`authorize.Middleware` does. Below it:

- Every store query that returns thread data takes the set as a required
  argument and filters in SQL (`repo_id = ANY($allowed)`). There is no
  query function that omits it.
- A direct fetch of a thread in a repository outside the set returns
  `NOT_FOUND`, identical to a thread that does not exist.
- Search adds `repo_id IN [...]` to every query before it reaches
  Meilisearch. Hits, total counts and facet counts are all computed after
  the filter.
- Counts shown anywhere (inbox badges, repository totals) are computed
  through the same filtered queries. There are no global counters.

**Service principals.** DESIGN-0003 adds principals that are not people.
The interceptor is written against a `Principal` interface with an
`AllowedRepos` method so that a second implementation slots in.

### The inbox

The inbox is a set of named views, each a filtered query over the
projections, all restricted to `AllowedRepos`.

| View | Contains |
| ---- | -------- |
| Needs my review | Open, non-draft pull requests where review is requested from me or a team I am in, and I have not reviewed the current head |
| Changes since my review | Open pull requests I reviewed whose head moved afterwards |
| Mine: needs attention | Open pull requests I authored with changes requested, failing checks or merge conflicts |
| Mine: waiting on others | Open pull requests I authored awaiting review, with who is being waited on and for how long |
| Mine: ready | Open pull requests I authored that are approved with passing checks |
| Mine: drafts | My open draft pull requests |
| Assigned and mentioned | Open issues and pull requests assigned to me or mentioning me since I last looked |
| Recently done | Pull requests I merged, closed or approved in the last 14 days |

Each row shows why it is in that view (for example "requested from
@org/platform 3d ago", "head moved 2h after your approval"). Views can be
narrowed by organisation, repository, author and label, and the narrowing
lives in the URL.

"Needs my review" is checked against GitHub's own
`is:open review-requested:@me` search in the end-to-end tests, since that
is the list people already trust.

### Threads and search

**The thread list** is the nixlore view: one row per pull request or issue
with repository, number, title, author, last activity, reply count and
labels, a kind filter (everything, pull requests, issues) and a state
filter (any, open, merged, closed). It is cursor-paginated on
`(last_activity_at, id)`.

**The thread page** is one chronological conversation: the opening post,
then comments, reviews and review comments in time order, with state
changes (labelled, review requested, merged) as compact rows between them.
A pull request's page links to its review screen.

**Search** uses Meilisearch with two indexes.

| Index | One document per | Searchable | Filterable | Sortable |
| ----- | ---------------- | ---------- | ---------- | -------- |
| `threads` | Pull request or issue | `title`, `body`, `paths`, `labels` | `repo_id`, `owner`, `repo`, `kind`, `state`, `is_draft`, `author`, `labels`, `assignees`, `review_decision`, `checks`, `jira_keys` | `created_at`, `updated_at`, `closed_at` |
| `entries` | Comment, review or review comment | `body` | `repo_id`, `thread_id`, `kind`, `author` | `created_at` |

- `paths` is the list of files a pull request changes, which is what makes
  "every pull request that touched `charts/**`" a search.
- `jira_keys` is filled by DESIGN-0002 and empty until then.
- The query box accepts prefixes that map to filters: `org:`, `repo:`,
  `author:`, `label:`, `path:`, `is:pr`, `is:issue`, `is:open`,
  `is:merged`, `is:closed`, `is:draft`, `review:approved`,
  `checks:failing`, `before:` and `after:`. A leading `-` negates a prefix
  (`-label:wip`). Unprefixed words are the text query. The parser lives in the service layer so the UI, the API and MCP
  share it.
- A search runs against `threads` and `entries` in one multi-search
  request. Entry hits are grouped under their thread.
- Ranking puts `sort` first when a sort is requested, as docz-api
  DESIGN-0005 does, so a requested order is a total order.

**The search key stays in the API.** Browsers and agents never talk to
Meilisearch. The API holds the key and adds the visibility filter, which is
the docz-api decision and the reason this endpoint is safe to put behind
MCP later.

**Index sync.** An `IndexBatch` workflow drains `outbox` rows of kind
`index`, builds documents from Postgres (never from the event payload) and
writes them in batches. Deletes and scope changes produce delete rows. A
`ReindexAll` workflow rebuilds both indexes from Postgres into new index
names and swaps them, for settings changes and for recovery.

### Diffs

Diffs are fetched when a person opens the review screen, with that
person's token, and are not stored.

- `ReviewService.GetDiff` requests the pull request from GitHub with
  `Accept: application/vnd.github.diff`. GitHub checks the person's access
  on that request, independent of lore's cache.
- The response is cached in memory in `api` for a few minutes, keyed by
  `(repo_id, base_sha, head_sha)`, and served from cache only after the
  `AllowedRepos` check. Nothing is written to Postgres or disk.
- GitHub refuses a diff over its size limits. `GetDiff` then falls back to
  the pull request files endpoint, which returns per-file patches (without
  a patch for very large files) for a capped number of files, and the UI
  marks the diff as partial with a link to GitHub.
- Existing review comments and threads come from the store and are attached
  to lines as annotations.

Source code therefore lives in lore only transiently. Comment text does
persist, because search needs it. `sync.comment_bodies = false` turns that
off at the cost of comment search.

### Review

The review screen is a queue: any inbox view or search result can be
opened as one, and the screen walks it.

- **Rendering.** `@pierre/diffs` React components render the patch
  (`parsePatchFiles` then `FileDiff` per file), split or stacked, with its
  worker pool for syntax highlighting and its virtualisation for large
  diffs. The library's annotation slots carry existing comments and the
  draft comment editor.
- **Drafts.** Line comments and the review body are saved to
  `review_drafts` as they are typed, per person and head commit, so closing
  the tab loses nothing. Nothing reaches GitHub until submit.
- **Submit.** One `POST /repos/{owner}/{repo}/pulls/{number}/reviews` with
  the event (`APPROVE`, `REQUEST_CHANGES` or `COMMENT`), the body, the
  comments and `commit_id` set to the head the person was shown. If the
  head moved while they were reading, the screen says so and shows the
  interdiff range before allowing an approval.
- **Viewed files.** Per person and head commit, stored in lore.
- **Prefetch.** The next item's thread and diff are requested while the
  current one is on screen.
- **Keyboard.** `j`/`k` next and previous pull request, `n`/`p` next and
  previous file, `v` mark viewed, `c` comment on the selected lines, `a`
  approve, `r` request changes, `x` add to selection, `o` open on GitHub,
  `?` the list. Approve asks for one confirmation key and no dialog.

**The comment footer.** A review made through lore ends with a configurable
footer, by default `Reviewed in lore`. The review's author in GitHub is the
person, because it was made with their token, so the footer does not need
to name them.

### Actions

Single actions go through `ActionService`, run in `api`, and use
`act.Client`.

| Action | GitHub call | Needs |
| ------ | ----------- | ----- |
| Approve, request changes, comment review | Create a review | Read access. GitHub counts an approval toward requirements only from someone with write access |
| Comment | Create an issue comment | Read access |
| Close, reopen | Update the pull request or issue state | Write access, or authorship |
| Add or remove labels | Issue labels endpoints | Triage access |
| Request reviewers | Requested reviewers endpoint | Write access |

For each: resolve the principal, check `AllowedRepos`, write an
`audit_log` row with the intent, call GitHub, update the row with the
result. lore does not pre-judge permission beyond visibility. GitHub is the
authority, and a 403 is shown as GitHub's answer. The stored `permissions`
only decide what the UI offers.

The BFF forwards action requests only with a matching `Origin` and the
session cookie, as boop's does for its action POSTs.

### Sweeps

A sweep applies one action to many threads.

**Building one.** The person selects rows in any list (or "select all
matching", capped) and picks approve, close, comment or label. lore shows a
confirmation list: each item with its repository, title, author, head
commit, check state and any reason it will be skipped. Confirming starts
the sweep with exactly that list and those head commits.

**Running one.** `SweepWorkflow`, keyed by sweep id:

1. For each item, in order: reload the thread, and skip it if it is no
   longer open, if its head is not the confirmed commit, if the person has
   lost access, or if it fails the sweep policy.
2. Perform the action with the person's token through an activity that
   loads and refreshes the token itself. The token is never in workflow
   history.
3. Record the result on `sweep_items` and wait for the pacing interval.

**Pacing and limits.**

- One write per pacing interval per person (default 1.5 s), which stays
  under GitHub's per-minute guidance, and a per-hour cap below GitHub's
  hourly guidance. A sweep that reaches the hourly cap sleeps and resumes.
- A secondary-limit response (403 or 429 with `retry-after`) pauses the
  whole sweep until the stated time.
- One running sweep per person. A second queues.
- A sweep has a maximum size (default 200 items).
- A sweep can be cancelled. Completed items stay done.

**Sweep policy.** `lored.hcl` can restrict what is sweepable. The default
allows approve only on pull requests that are open, not draft, have passing
checks and have no outstanding "changes requested".

```hcl
sweep {
  max_items    = 200
  pace         = "1500ms"
  hourly_cap   = 400

  approve {
    require_checks_passing = true
    allow_drafts           = false
    # authors = ["boop-bot[bot]", "renovate[bot]"]   # uncomment to limit sweeps to bot PRs
  }
}
```

**What a sweep is not.** A sweep never chooses items itself and never runs
without the confirmation step. lore has no scheduled or automatic approval
as a person. Anything automatic is an agent acting as a bot under
DESIGN-0003.

**Progress.** `ActionService.WatchSweep` is a server stream of item
results. The UI shows the list filling in and a summary at the end: done,
skipped with reasons, failed with GitHub's message.

### The API

The API is ConnectRPC, defined in protobuf under `proto/lore/v1`, generated
with `buf`. Go handlers use `connect-go`. The SPA uses `connect-es` with
`@connectrpc/connect-query` on TanStack Query.

| Service | Methods |
| ------- | ------- |
| `MetaService` | `GetMe`, `ListOwners`, `ListRepos`, `GetConfig` |
| `InboxService` | `GetInbox` (counts per view), `ListView` |
| `ThreadService` | `ListThreads`, `GetThread`, `ListEntries` |
| `SearchService` | `Search`, `ParseQuery` |
| `ReviewService` | `GetDiff`, `GetDraft`, `SaveDraft`, `SubmitReview`, `SetViewed` |
| `ActionService` | `Comment`, `SetState`, `SetLabels`, `RequestReviewers`, `PreviewSweep`, `CreateSweep`, `GetSweep`, `CancelSweep`, `WatchSweep` (server stream) |
| `AdminService` | `ListInstallations`, `GetSyncStatus`, `Resync`, `Reindex` |

Conventions:

- Handlers are thin. Each calls a function in `internal/service` that takes
  a `Principal`. DESIGN-0003's MCP tools call the same functions, so the
  two transports cannot drift apart on access or behaviour.
- Lists are cursor-paginated with an opaque `page_token`.
- Errors use Connect codes. `NOT_FOUND` covers both absent and not
  visible. GitHub's refusal of an action is `PERMISSION_DENIED` with
  GitHub's message in the detail.
- `AdminService` requires the person to be listed under `admins` in
  `lored.hcl`.
- The Connect protocol runs over HTTP/1.1 through the BFF, including the
  one server stream.

**This departs from house convention.** boop, repo-guardian and docz-api
publish OpenAPI 3.1 and generate with `oapi-codegen` and `openapi-fetch`.
ConnectRPC gives typed streaming and one schema for Go and TypeScript, and
costs the `curl`-friendly surface, the shared API test helpers and the
existing BFF proxy rules, which assume REST verbs. Connect's JSON mode over
POST keeps `curl` usable. This is the first ADR to write, and it should be
decided before any handler exists ([OQ1](#open-questions)).

### The UI

The UI lives in `ui/` and follows boop's layout exactly: `ui/server` is the
Bun and Hono BFF, `ui/web` is Vite, React 19 and TypeScript with TanStack
Router and Query, and the look comes from `@donaldgifford/design-system`
with no local tokens.

The BFF differs from boop's in one place: its sign-in handler runs the
GitHub App authorisation flow where boop's runs OIDC. Sessions, the proxy,
the CSP, static serving and health are the same code shape.

| Page | Route | Shows |
| ---- | ----- | ----- |
| Inbox | `/` | View counts and the selected view's rows. The landing page |
| Review | `/review?queue=…` | The review screen over a queue |
| Threads | `/threads` | The thread list with kind, state and scope filters |
| Thread | `/t/:owner/:repo/:number` | The conversation, with a link into review for pull requests |
| Search | `/search?q=…` | Thread hits with grouped entry hits |
| Sweeps | `/sweeps`, `/sweeps/:id` | Past and running sweeps and their item results |
| Repositories | `/repos` | In-scope repositories visible to the person, with sync state |
| Admin | `/admin` | Installations, backfill and repair status, reindex |

- **Shell.** The package's sidebar, top bar and `PageHeader`, composed as
  boop composes them. The top bar's search button opens the query box from
  anywhere.
- **Scope control.** An owner and repository popover on every list page,
  held in the URL, as boop's owner scope is.
- **Mono is semantic**, as in boop: repository slugs, numbers, branch
  names, commit ids, paths and timestamps.
- **Badges.** `open` is `info`, `merged` and `approved` are `success`,
  `draft` and `closed` are `ignored`, `changes requested` and `failing` are
  `destructive`, `pending` checks and `waiting` are `warning`. Unknown
  values are `muted`.
- **The diff view** takes its colours from the package's tokens through the
  library's theming, so it matches in light and dark. If the package needs
  a diff theme or diff annotation components, they are added to the package
  and not to lore.
- **Selection** is a first-class state on every list: checkboxes, `x` to
  toggle, shift-click for ranges, and a bar that appears with the sweep
  actions.

### Observability

OpenTelemetry traces and Prometheus metrics, set up as in boop's
`internal/observability`. The metrics that matter for this service:

- webhook receive count and verify failures, and delay from GitHub's event
  time to applied;
- `SyncThread` lag and GraphQL cost per sync;
- outbox depth and index lag;
- installation budget remaining and admissions deferred;
- visibility cache hits, refreshes and refresh failures;
- actions and sweep items by result, and secondary-limit pauses;
- token refreshes and failures.
<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

Everything here is new.

- **ConnectRPC services** as listed in [The API](#the-api), under
  `/lore.v1.<Service>/<Method>`.
- **HTTP endpoints outside Connect:** `POST /webhooks/github` on `ingest`;
  `GET /auth/github/login`, `GET /auth/github/callback` and
  `POST /auth/logout` on the BFF; `/healthz`, `/readyz` and `/metrics` on
  every role.
- **Commands:** `lored api`, `lored ingest`, `lored worker`,
  `lored migrate`, `lored config validate`.
- **Configuration:** `lored.hcl` with `app`, `scope`, `sync`, `sweep`,
  `visibility` and `admins` blocks, rendered from chart values into a
  ConfigMap as boop renders `boopd.hcl`. Secrets come from mounted files.
- **Chart:** `charts/lored`, with the three roles as separate Deployments,
  the UI, and the Temporal block from boop. Postgres, Meilisearch, Temporal
  and OpenBao are external.
- **Images:** `ghcr.io/donaldgifford/lored` and
  `ghcr.io/donaldgifford/lored-ui`.
<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

Projection tables. Every thread-bearing table carries `repo_id` so the
visibility filter is a single indexed predicate.

| Table | Holds | Notes |
| ----- | ----- | ----- |
| `installations` | App installation id, account, App name, suspended flag | |
| `owners` | Organisation or user account | |
| `repos` | Repository id, owner, name, visibility, archived, default branch, scope state, backfill state | |
| `users` | GitHub user id, login, name, avatar, bot flag | Everyone seen in events, not only people who signed in |
| `teams`, `team_members` | Team id, slug, organisation, members | |
| `threads` | One row per pull request or issue: kind, number, title, body, state, author, timestamps, reply count, last activity | The thread list reads this |
| `pulls` | Pull request extras: draft, head and base ref and commit, review decision, mergeable, checks rollup, additions, deletions, changed file count, merged by | One to one with a `threads` row |
| `pull_files` | Path, status, additions and deletions per changed file | Feeds `paths` in search |
| `entries` | Comments, reviews and review comments: kind, author, body, state, commit, path and line for review comments, timestamps | The thread page reads this |
| `timeline` | State changes worth showing: labelled, review requested, merged, closed, reopened | |
| `labels`, `thread_labels` | | |
| `review_requests` | Requested user or team per pull request | Drives "needs my review" |
| `assignees`, `mentions` | | |

Log, access and action tables:

| Table | Holds |
| ----- | ----- |
| `events` | Append-only: id, source (`webhook`, `sync`, `action`), kind, repo, thread, actor, payload, occurred and recorded times |
| `deliveries` | `X-GitHub-Delivery` ids seen, for dedup, with a short retention |
| `outbox` | Rows for downstream consumers: kind, subject, payload, claimed and done times |
| `user_tokens` | Encrypted access and refresh tokens and expiries, one row per signed-in person |
| `sessions` | Session id, user, created and last seen |
| `user_repo_access` | Person, repository, permissions, refreshed time, stale flag |
| `review_drafts`, `viewed_files` | Per person, pull request and head commit |
| `sweeps`, `sweep_items` | The confirmed list, per-item head commit, result and GitHub's message |
| `audit_log` | Every action attempted through lore: who, what, on which thread and commit, through which surface, result |

Database roles follow boop: a migrator, a writer for `ingest` and `worker`,
and an `api` role that can read projections and write only the access,
draft, sweep and audit tables.

Retention: `events` payloads are trimmed after a configurable period while
the row is kept. `deliveries` are kept for a few days. `audit_log` is
kept indefinitely.
<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

The house preference for end-to-end tests over mocks applies.

- **Visibility, as a property.** A test harness enumerates every RPC from
  the generated service descriptors and, for each, calls it as a user with
  no access to a seeded private repository and asserts that no response
  contains that repository's id, name or any of its thread text. A new RPC
  that returns thread data without a visibility test fails the build. The
  same harness runs against search, including counts and facets.
- **End to end** in k3d against an extended `test/fakegithub` (webhook
  sender, GraphQL pull request query, user installations and repositories,
  reviews) with real Postgres, Meilisearch and Temporal. Scenarios: install
  and backfill, out-of-order and duplicate deliveries, an outage repaired by
  the repair workflow, sign-in and token refresh, revoke, review submit, a
  sweep with a moved head and a secondary-limit pause.
- **Inbox parity.** "Needs my review" compared with the fake's
  `review-requested` search result for the same fixtures.
- **Store.** Integration tests on testcontainers Postgres for append and
  apply, replay, and projection rebuild equality.
- **Search.** Filter injection and sort tests carried over from docz-api's
  `internal/search`, plus the query prefix parser as a table test.
- **Token handling.** Concurrent refresh, revoke during a sweep, and a
  check that no token appears in logs, traces or workflow history.
- **UI.** `bun test` with Testing Library, Playwright against the real API
  with a seeded store, axe checks, and screenshot tests for the review
  screen in light and dark.
- **Load.** Replay a recorded week of deliveries at ten times speed and
  watch lag and budget.
<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

There is nothing to migrate. Rollout is staged so that each stage is used
before the next exists.

1. **Homelab, read only.** Create the `lore` App on the `donaldgifford`
   account, installable by any account. Deploy `ingest`, `worker`, `api`
   and the UI with thread list, thread page and search. Backfill. Confirm
   repair by stopping `ingest` for an hour.
2. **Inbox.** Sign-in, visibility and the inbox views. Invite a second
   GitHub account with partial access to exercise visibility for real.
3. **Review.** The review screen and single actions.
4. **Sweeps.** With the default policy.
5. **A second organisation.** Install on another organisation with a
   narrowed `scope` block.
6. **Work.** A separate deployment with an enterprise-owned App, after
   [OQ3](#open-questions) and [OQ4](#open-questions) are answered there.

Turning a stage off is a chart value: actions and sweeps each have a
switch, and with both off lore is a read-only archive.
<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

| # | Question | Leaning |
| - | -------- | ------- |
| OQ1 | ConnectRPC, or OpenAPI as in boop, repo-guardian and docz-api? | ConnectRPC, as stated at the outset, recorded as an ADR with the costs above. Worth a short INV to confirm the BFF proxy and one server stream behave through the ingress |
| OQ2 | Use `donaldgifford/x`, or copy from boop? | Depends on whether boop ADR-0007's Phase 0 has landed when work starts |
| OQ3 | SAML SSO at work: does a user access token reach organisation resources without a fresh SSO session, and what does the person see when it does not? | Needs a test in a scratch organisation with SSO enforced |
| OQ4 | How large can the Meilisearch `repo_id IN [...]` filter get before it hurts? A person at work may have thousands of repositories | Measure at 1k, 5k and 20k ids. Fallback: filter by `owner` for organisations where the person can see everything, and by `repo_id` only for the rest |
| OQ5 | Is a 10 minute visibility cache acceptable, given the invalidating events? | Yes for home. Revisit for work, where a shorter age or a check on thread open may be wanted |
| OQ6 | Should lore merge pull requests? It needs Contents write on the App | Not in the first version. GitHub auto-merge and Renovate automerge cover the bot case once approved |
| OQ7 | Transit encryption through OpenBao, or a key from a mounted Secret for the first version? | OpenBao, since the sandbox platform already runs it. A mounted key is the fallback for local development |
| OQ8 | Does GitHub mark a review made with an App user token with the App's badge, and is that enough attribution without the footer? | Check on the first real approval. The footer stays configurable either way |
| OQ9 | Do diff annotation and theming components belong in the design system package? | Yes if a second app will render diffs. boop's UI is the likely second |
| OQ10 | Store review-comment diff hunks? They are source code | Store them: GitHub includes them in the comment and the thread page is unreadable without them. `sync.comment_bodies = false` drops them too |
| OQ11 | One lore deployment across home and work, or one each? | One each. Different Apps, different trust, different Jira and chat |
<!--docz:open-questions:end-->

## ADRs to record

On approval, each of these becomes an ADR in `docs/adr/`:

1. ConnectRPC for the API, departing from the OpenAPI convention.
2. Postgres event log with projections is the record. Meilisearch is
   derived.
3. People sign in by authorising the GitHub App. The OIDC provider is not
   used for people.
4. Visibility is a cached per-person repository set from GitHub, enforced
   in one interceptor and one search filter.
5. lore writes to GitHub only with the acting person's token. Installation
   tokens are requested read-only.
6. Webhooks are hints. Debounced GraphQL sync is the source of pull request
   state.
7. Temporal runs backfill, repair, index sync and sweeps.
8. Diffs are fetched on demand and not stored.
9. Sweeps require an explicit confirmed list pinned to head commits.
10. One deployment per trust environment.

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md)
- [DESIGN-0002](0002-integrations-jira-transitions-and-slack-and-discord-notifications.md),
  [DESIGN-0003](0003-mcp-gateway-agent-identity-policy-and-tools.md)
- [boop DESIGN-0003](https://github.com/donaldgifford/boop/blob/main/docs/design/0003-webhook-ingest-github-events-to-repoworkflow-signals.md)
  (webhook ingest),
  [boop DESIGN-0004](https://github.com/donaldgifford/boop/blob/main/docs/design/0004-boopd-api-and-management-ui-event-store-pr-inventory-and-estate.md)
  (event store, API, UI),
  [boop ADR-0007](https://github.com/donaldgifford/boop/blob/main/docs/adr/0007-share-code-through-x-after-the-spike.md)
  (shared code),
  [boop ADR-0008](https://github.com/donaldgifford/boop/blob/main/docs/adr/0008-scale-runs-within-the-installation-budget.md)
  (installation budget)
- [repo-guardian DESIGN-0021](https://github.com/donaldgifford/repo-guardian/blob/main/docs/design/0021-delayed-requeue-job-contract-and-rate-limit-consolidation.md)
  (rate limits),
  [repo-guardian DESIGN-0039](https://github.com/donaldgifford/repo-guardian/blob/main/docs/design/0039-adopting-donaldgifforddesign-system-in-the-ui.md)
  (design system in the UI)
- [docz-api DESIGN-0001](https://github.com/donaldgifford/docz-api/blob/main/docs/design/0001-docz-api-cross-repo-docz-registry-and-ingestion-service.md)
  (authorisation seam, search proxy),
  [docz-api DESIGN-0005](https://github.com/donaldgifford/docz-api/blob/main/docs/design/0005-timestamped-and-sortable-search-hits.md)
  (sortable search)
- GitHub:
  [Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app),
  [Refreshing user access tokens](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/refreshing-user-access-tokens),
  [Rate limits for the REST API](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api),
  [Best practices for using the REST API](https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api)
- [Diffs, from Pierre](https://diffs.com/docs) and
  [pierrecomputer/pierre](https://github.com/pierrecomputer/pierre)
- [ConnectRPC](https://connectrpc.com/)
- [Meilisearch documentation](https://www.meilisearch.com/docs) (filtering,
  multi-search, index swap)
<!--docz:references:end-->
