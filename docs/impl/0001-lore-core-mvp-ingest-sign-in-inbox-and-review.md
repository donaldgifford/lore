---
id: IMPL-0001
title: "lore core MVP: ingest, sign-in, inbox and review"
status: Completed
author: Donald Gifford
created: 2026-12-11
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# IMPL-0001: lore core MVP: ingest, sign-in, inbox and review

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Objective](#objective)
- [Scope](#scope)
  - [In Scope](#in-scope)
  - [Out of Scope](#out-of-scope)
- [Decisions already made](#decisions-already-made)
- [What the mockup settled about the API](#what-the-mockup-settled-about-the-api)
- [Implementation Phases](#implementation-phases)
  - [Phase 1: Decisions and spikes](#phase-1-decisions-and-spikes)
    - [Tasks](#tasks)
    - [Success Criteria](#success-criteria)
  - [Phase 2: Service skeleton and local stack](#phase-2-service-skeleton-and-local-stack)
    - [Tasks](#tasks-1)
    - [Success Criteria](#success-criteria-1)
  - [Phase 3: The store](#phase-3-the-store)
    - [Tasks](#tasks-2)
    - [Success Criteria](#success-criteria-2)
  - [Phase 4: Ingestion, sync, backfill and repair](#phase-4-ingestion-sync-backfill-and-repair)
    - [Tasks](#tasks-3)
    - [Success Criteria](#success-criteria-3)
  - [Phase 5: Sign-in, sessions and visibility](#phase-5-sign-in-sessions-and-visibility)
    - [Tasks](#tasks-4)
    - [Success Criteria](#success-criteria-4)
  - [Phase 6: The inbox on real data](#phase-6-the-inbox-on-real-data)
    - [Tasks](#tasks-5)
    - [Success Criteria](#success-criteria-5)
  - [Phase 7: The review screen, read only](#phase-7-the-review-screen-read-only)
    - [Tasks](#tasks-6)
    - [Success Criteria](#success-criteria-6)
  - [Phase 8: Review actions as the person](#phase-8-review-actions-as-the-person)
    - [Tasks](#tasks-7)
    - [Success Criteria](#success-criteria-7)
  - [Phase 9: Deploy to the homelab and harden](#phase-9-deploy-to-the-homelab-and-harden)
    - [Tasks](#tasks-8)
    - [Success Criteria](#success-criteria-8)
- [Open Questions](#open-questions)
  - [1. How much of DESIGN-0001 does this plan cover?](#1-how-much-of-design-0001-does-this-plan-cover)
  - [2. Which API transport?](#2-which-api-transport)
  - [3. How are stored GitHub tokens encrypted?](#3-how-are-stored-github-tokens-encrypted)
  - [4. Is the binary and image lore or lored?](#4-is-the-binary-and-image-lore-or-lored)
  - [5. Are issues ingested in this plan?](#5-are-issues-ingested-in-this-plan)
  - [6. Who sees a public repository that is in scope?](#6-who-sees-a-public-repository-that-is-in-scope)
  - [7. Who may sign in?](#7-who-may-sign-in)
  - [8. How does the API trust a request from the BFF?](#8-how-does-the-api-trust-a-request-from-the-bff)
  - [9. What is the local development stack?](#9-what-is-the-local-development-stack)
  - [10. What happens to the "Assigned and mentioned" view?](#10-what-happens-to-the-assigned-and-mentioned-view)
  - [11. Is the chart work in this plan?](#11-is-the-chart-work-in-this-plan)
  - [12. Where do sweeps come?](#12-where-do-sweeps-come)
  - [13. Is the GitHub App private or installable by any account?](#13-is-the-github-app-private-or-installable-by-any-account)
  - [14. Where do review drafts live while typing?](#14-where-do-review-drafts-live-while-typing)
- [File Changes](#file-changes)
- [Testing Plan](#testing-plan)
- [Dependencies](#dependencies)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:objective:start-->
## Objective

Build the first usable lore: a person signs in with GitHub, sees an inbox
of the pull requests waiting on them and of their own that are waiting on
someone else, opens one in a keyboard-driven review screen with a real
diff, and approves, requests changes or comments as themselves. Behind
that, a GitHub App feeds webhooks into a Postgres record that repairs
itself after an outage.

This is a cut of DESIGN-0001, not all of it. The inbox and review screens
already exist as a mockup over fixture data (`ui/`, branch
`feat/ui-mockup`); this plan replaces the fixtures with the real service,
one phase at a time, so the mockup stays runnable until each screen has an
API behind it.

**Implements:** [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
(the MVP cut), for
[RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md)

<!--docz:objective:end-->

<!--docz:scope:start-->
## Scope

<!--docz:in-scope:start-->
### In Scope

- The `lore` GitHub App, webhook receive and verify, and the event log
  with projections for pull requests, reviews, review comments, issue
  comments on pull requests, labels, review requests and teams.
- Debounced GraphQL sync, backfill and repair on Temporal, under the
  installation rate budget.
- Scope from the installation plus `lore.hcl`.
- Sign-in by authorising the GitHub App, stored and refreshed user
  tokens, sessions, and revocation.
- Per-person visibility (RFC-0001 Rule 1), enforced once and tested as a
  property over every endpoint.
- The inbox views and the review screen from the mockup, on real data.
- Review actions as the person (RFC-0001 Rule 2): approve, request
  changes, comment, with line comments, pinned to the head commit shown.
- Drafts and viewed files that survive a closed tab.
- The audit log for every action attempted.
- Running it in the homelab against the `donaldgifford` account.

<!--docz:in-scope:end-->

<!--docz:out-of-scope:start-->
### Out of Scope

Each of these is in DESIGN-0001 and is left for a follow-on plan
([OQ1](#open-questions)):

- Meilisearch, the search page and search by changed path.
- The thread list and the thread page.
- Issues as first-class threads.
- Sweeps (bulk approve, close, comment, label).
- Close, reopen, label and request-reviewers actions.
- The admin page, beyond a sync status endpoint used by the tests.
- A second organisation and the work deployment.

Also out, because they belong to other designs: Jira, Slack and Discord
(DESIGN-0002), and the MCP endpoint and agents (DESIGN-0003). The
`outbox` table and the `Principal` interface are built here because both
later designs extend them.

<!--docz:out-of-scope:end-->
<!--docz:scope:end-->

## Decisions already made

These differ from DESIGN-0001 as written, or settle something it left
open. Phase 1 amends the design to match.

| Decision | Source |
| -------- | ------ |
| The chart stays `charts/lore`. The config file is `lore.hcl`, not `lored.hcl` | Decided 2026-12-11 |
| The chart is a templated starting point and is not needed until deployment | Decided 2026-12-11 |
| Sign-in and visibility come before any page is served, not after a read-only stage. The design's rollout stage 1 has no answer for who may see a private repository | Review of DESIGN-0001 |
| The sidebar is the person's inbox: its entries are the inbox views with counts | Mockup review |
| `j` and `k` are next and previous, in the inbox and in the review queue | Mockup review |
| Diffs render with `@pierre/diffs`, themed from the design system's tokens. The BFF's CSP allows inline styles for it (`style-src 'self' 'unsafe-inline'`), to be revisited before the work deployment | Mockup review |
| Shared Go code is copied from boop with the source recorded in each package doc. `donaldgifford/x` is not published | DESIGN-0001 OQ2, checked 2026-12-11 |

## What the mockup settled about the API

Building the two screens over fixtures showed what each response has to
carry. These are requirements on Phases 6 to 8.

- Every inbox row carries a server-computed **reason** string ("requested
  from @org/team 5h ago", "head moved 2h after your approval"). The UI
  does not derive it.
- Every pull request carries its **head commit**. The review panel shows
  it, and a review is submitted against it.
- Inbox counts for all views come in **one call**, because the sidebar
  shows them on every page.
- Review comments are keyed by **path, side and line**, and group into
  threads on a line.
- A pull request says whether the signed-in person is its **author**, so
  the UI can leave approve and request changes off.
- The review **queue is fixed when it opens** (a list of ids). An item
  reviewed mid-queue stays in place, marked done.
- The diff is one **unified patch per pull request**, as GitHub returns
  it. The UI splits it into files.

## Implementation Phases

Each phase builds on the previous one. A phase is complete when all its tasks
are checked off and its success criteria are met.

---

<!--docz:phase:start-->
### Phase 1: Decisions and spikes

Settle what the code cannot be started without, and check the GitHub
behaviours the design rests on against the real API. Nothing here is
product code. Each spike is a throwaway script or a short INV document.

<!--docz:tasks:start-->
#### Tasks

- [x] Answer the [Open Questions](#open-questions) in this document and
      record each answer beside its question
- [x] Write the ADR for the API transport before any handler exists, as
      DESIGN-0001 requires: OpenAPI 3.1 with `oapi-codegen` and
      `openapi-fetch` ([OQ2](#open-questions)), and what would bring
      ConnectRPC back
      (ADR-0001)
- [x] Write the ADRs for decisions that are already firm: Postgres event
      log with projections; sign-in by authorising the GitHub App;
      visibility as a cached per-person repository set; writes only with
      the acting person's token; webhooks as hints with debounced sync;
      Temporal for backfill, sync and repair; diffs fetched on demand
      (ADR-0002 to ADR-0008)
- [x] Amend DESIGN-0001 for the decisions above: `lore.hcl`, the chart
      name, the rollout order, the CSP, and one consistent list of ADRs
- [x] Create the `lore` GitHub App on the `donaldgifford` account with the
      permissions and events in DESIGN-0001, expiring user tokens on, and
      record its id and where its secrets live
      (`lore-fartlab-dev`, id 6190074. Secrets are in the 1Password item
      `lore-fartlab-dev` in the `homelab` vault. See INV-0001)
- [ ] Spike: with a user access token, call `GET /user/installations` and
      `GET /user/installations/{id}/repositories` and record what is
      listed for a private repository, a public repository the person
      owns, and a public repository they have no role on
      ([OQ6](#open-questions))
      **Deferred - human required:** the owned public and private cases
      are recorded in INV-0001. The no-role case needs a second GitHub
      account
- [x] Spike: time the same two calls for the largest account available
      and record the number of requests per refresh
      (4 requests, about 3 s for 216 repositories. INV-0001)
- [ ] Spike: submit a review with a user access token and record how
      GitHub attributes it (DESIGN-0001 OQ8), and that it counts toward a
      required approval
      **Deferred - human required:** writes a review to a real pull
      request, and the required-approval check needs a second account
- [ ] Spike: confirm whether a GitHub user who is not allowed can
      authorise the App at all while it is private to the owning account
      ([OQ7](#open-questions))
      **Deferred - human required:** needs a GitHub account with no
      access
- [x] Collect the numbers RFC-0001's Supporting Data table asks for (open
      pull requests waiting on one person, share opened by bots, total
      threads to backfill), since they size backfill and decide how soon
      sweeps follow ([OQ12](#open-questions))
      (INV-0001. Timing ten approvals by hand and a week of webhook
      volume remain for a person to measure)

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Every open question below has a recorded answer
- The transport ADR is Accepted
- The GitHub App exists and a webhook delivery from it can be seen in its
  delivery log
- Each spike has a written result, and any result that contradicts
  DESIGN-0001 has changed the design or this plan

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 2: Service skeleton and local stack

Turn the template's stub into a service with roles, configuration and
observability, and give it somewhere to run on a laptop. Nothing talks to
GitHub yet.

<!--docz:tasks:start-->
#### Tasks

- [x] Replace `cmd/lore/main.go` with subcommands `api`, `ingest`,
      `worker`, `migrate` and `config validate`, each thin and calling
      into `internal/`
- [x] Add `internal/config`: load and validate `lore.hcl` with `hclkit`
      (`app`, `scope`, `sync`, `visibility` and `admins` blocks), secrets
      from files, and `config validate` printing every problem at once
- [x] Keep the chart's environment contract for what it already manages
      (`LISTEN_ADDR`, `METRICS_ADDR`, `LOG_LEVEL`, `POD_NAME`) and add
      `LORE_CONFIG` for the path to `lore.hcl`
- [x] Add `examples/lore.hcl` and a table test that it validates
- [x] Copy `internal/observability` from boop (slog JSON, OpenTelemetry,
      Prometheus) and serve `/healthz`, `/readyz` and `/metrics` on every
      role
- [x] Copy `internal/platform/github` from boop (App clients, token
      minting, rate-limit reading, error classes), trimmed to what lore
      uses, with the source recorded in the package doc
- [x] Copy `internal/temporal` from boop (config, dial, worker options)
- [x] Add the local stack ([OQ9](#open-questions)): Docker Compose with
      Postgres and a Temporal dev server, with `just dev-up`, `just dev-down` and
      recipes to run each role against it
- [x] Add `api/openapi.yaml`, with `go:generate` and `just generate`
      wiring for `oapi-codegen` (Go server) and `openapi-typescript`
      (UI client types), and a drift check in CI
- [x] Extend CI: the new packages under `go` paths, generated-code drift,
      and integration tests behind a build tag with their own job
- [x] Unit tests for config loading and validation, including every
      rejected shape

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- `just check` passes
- `lore config validate` accepts `examples/lore.hcl` and names every
  problem in a deliberately broken file
- `just dev-up` followed by `lore api`, `lore ingest` and `lore worker`
  leaves three processes answering `/healthz` and `/readyz`
- `just docker-build` still produces an image that starts

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 3: The store

The record: an append-only event log and the projections the inbox and
review screen read, written in one transaction.

<!--docz:tasks:start-->
#### Tasks

- [x] Add goose migrations and `lore migrate`, with the database roles
      from DESIGN-0001: a migrator, a writer for `ingest` and `worker`,
      and an `api` role that reads projections and writes only the
      access, draft and audit tables
- [x] Add sqlc for queries, generated into `internal/store/db`, with
      `sqlc vet` in CI
- [x] Log tables: `events`, `deliveries`, `outbox`
- [x] Projection tables: `installations`, `owners`, `repos`, `users`,
      `teams`, `team_members`, `threads` (pull requests only),
      `pulls`, `pull_files`, `entries`, `timeline`, `labels`,
      `thread_labels`, `review_requests`, `assignees`
- [x] Access and action tables: `user_tokens`, `sessions`,
      `user_repo_access`, `review_drafts`, `viewed_files`, `audit_log`
- [x] Put `repo_id` on every thread-bearing table, indexed, so the
      visibility filter is one predicate
- [x] `AppendAndApply`: insert the event, update the projections it
      affects and write `outbox` rows, in one transaction
- [x] Idempotency: webhook events keyed by delivery id, sync results by
      `(node_id, updated_at)`. A replay is a no-op. **Changed while
      building:** a sync result is keyed by the observation, and a
      digest of the snapshot makes a repeated read append nothing. A
      check run changes a pull request without moving `updated_at`, so
      `(node_id, updated_at)` would have dropped real changes. ADR-0002
      and DESIGN-0001 say so now
- [x] Ordering: a projection row is replaced only when the incoming
      `updated_at` is later, or the same and observed later
- [x] A projection rebuild that replays `events` into empty tables
- [x] Every query that returns thread data takes the allowed repository
      set as a required argument. There is no variant without it
- [x] Retention jobs for `deliveries` and for `events` payloads, off by
      default. The store functions and the `retention` block are here.
      The schedule that calls them comes with the worker's workflows in
      Phase 4
- [x] Integration tests on testcontainers Postgres: append and apply,
      duplicate and out-of-order events, replay, and rebuild equality

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- `lore migrate` builds the schema from empty and is a no-op when run
  again
- The rebuild test passes: replaying `events` produces projections equal
  to the ones built incrementally
- Applying the same event twice, and two events in the wrong order,
  leaves the same rows as applying them once in order
- The `api` database role cannot write to a projection table (asserted
  in a test)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 4: Ingestion, sync, backfill and repair

Connect the store to GitHub: webhooks as hints, a debounced GraphQL sync
as the truth, backfill when a repository enters scope, and a repair loop
that makes an outage self-healing.

<!--docz:tasks:start-->
#### Tasks

- [x] Copy `test/fakegithub` from boop and extend it: webhook sender,
      the pull request GraphQL query, hook deliveries, and the search
      used by repair
- [x] `POST /webhooks/github` on `ingest`: verify the signature, dedup
      on the delivery id, append and apply, answer 202
- [x] Apply payloads directly where they are complete: comments, reviews,
      review comments, labels, review requests
- [x] Route `installation`, `installation_repositories` and `repository`
      events to scope reconciliation, and `member`, `membership` and
      `team` events to the team tables
- [x] `read.Client`: built from an installation token requested with
      read-only permissions, with no write methods
- [x] `InstallationWorkflow` rate budget from boop, with live sync ahead
      of repair and repair ahead of backfill
      (three classes, each with a floor of the hourly limit it may not
      spend below: live 2%, repair 25%, backfill 50%)
- [x] `SyncThread` workflow keyed `thread/<repo id>/<number>`: debounce,
      one GraphQL query for state, draft, labels, review requests, latest
      review per reviewer, review decision, mergeable, check rollup, head
      and base and changed files, with further file pages only when the
      first is full
      (`internal/workflows`, `internal/activities`; a workflow ends when
      it has no hint left, so an idle thread costs nothing)
- [x] `ingest` signals `SyncThread` with SignalWithStart for every event
      whose effect depends on more than its own payload
      (through the outbox: `internal/dispatch` runs in `ingest` and
      drains it, so a hint survives Temporal being down)
- [x] Scope: a repository is in scope if its installation is listed and
      it passes the `scope` block's `include`, `exclude`, `archived` and
      `forks` filters. A repository that leaves scope is marked and
      hidden, and its rows are removed after a grace period
- [x] `BackfillRepo`: page pull requests newest first back to
      `sync.backfill_since`, then their comments and reviews,
      checkpointing the cursor so a restart resumes
      (three passes: open ones whatever their age, closed and merged
      back to `sync.backfill_since`, then whatever changed while the
      backfill ran; each pull request is read with its comments and
      reviews, and the cursor is saved in `repo_sync` after each page)
- [x] `RepairWorkflow` per installation on a schedule: redeliver failed
      deliveries, find threads updated since the last successful run and
      signal `SyncThread` for the stale ones, reconcile the repository
      list, refresh teams
      (one schedule per `app` block, `repair/<app>`, which starts a
      `RepairInstallation` child for each installation; an hourly
      `maintenance` schedule trims the log and purges repositories out
      of scope past `sync.grace_period`)
- [x] Window the repair search by `updated` range so a long outage in a
      busy account cannot run into the 1,000-result search cap
- [x] `sync.comment_bodies = false` stores metadata only, and strips
      bodies from stored `events` payloads as well
- [x] Metrics: webhook count and verify failures, event-to-applied delay,
      `SyncThread` lag and GraphQL cost, outbox depth, budget remaining
      (`lore_webhooks_total`, `lore_webhook_applied_seconds`,
      `lore_sync_lag_seconds`, `lore_graphql_points_total`,
      `lore_outbox_depth`, `lore_budget_limit`, `lore_budget_remaining`,
      `lore_budget_open_leases`)
- [x] End-to-end tests against the fake: install and backfill, duplicate
      and out-of-order deliveries, a burst collapsing into one sync, and
      an outage repaired without a manual step
      (`test/e2e`, behind the `integration` tag: real Postgres and a
      Temporal dev server, GitHub faked)

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Installing the real App on `donaldgifford` backfills every in-scope
  repository, and the pull request counts in Postgres match
  `gh search prs` for the same scope
- A pull request opened, pushed to, reviewed and merged on GitHub shows
  the right state in the projections within the debounce interval plus a
  few seconds
- With `ingest` stopped for an hour while pull requests change, the next
  repair run brings every one of them up to date with no manual step
- A backfill in progress does not delay live sync past its normal lag
- No code path writes to GitHub: `read.Client` has no write method

Met against the fake by `test/e2e` and `internal/github/read`'s tests:
the install and backfill counts, a burst costing one read, an outage
repaired from the schedule, and no request that writes.
**Deferred - human required:** the first three criteria against the real
App need `ingest` reachable from GitHub and the App's key, which is the
homelab deployment of Phase 9; "does not delay live sync" is held by the
budget's unit tests and wants watching `lore_sync_lag_seconds` during a
real backfill.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 5: Sign-in, sessions and visibility

Who the person is and what they may see. This lands before any page
shows real data, because every read after it depends on it.

<!--docz:tasks:start-->
#### Tasks

- [x] BFF: `GET /auth/github/login` and `GET /auth/github/callback`
      running the App's web flow with `state` and PKCE, and
      `POST /auth/logout` checked against `Origin`
- [x] API: exchange the code, read `GET /user`, upsert `users`, store
      the tokens, create the session
- [x] Token storage: access and refresh tokens and both expiries in
      `user_tokens`, encrypted behind a `Sealer` interface: OpenBao
      transit in every deployment, a mounted key for local development
      only ([OQ3](#open-questions))
- [x] Refresh under a row lock: re-read, refresh only if the token is
      still the expiring one, and let the loser of a race read the
      winner's result
- [x] Revocation: a `github_app_authorization` revoked event, a 401 on a
      user token, or an expired refresh token deletes that person's
      tokens and sessions
- [x] The session cookie: `__Host-lore_session`, sealed, holding only the
      user id and session id. The browser never holds a GitHub token
- [x] BFF to API trust as decided in [OQ8](#open-questions), and the
      `/api` proxy with the mutating-request `Origin` check
- [x] Sign-in gate as decided in [OQ7](#open-questions)
- [x] `AllowedRepos`: list the person's installations and repositories
      with their token, intersect with in-scope repositories, keep their
      `permissions`, and apply the public-repository rule from
      [OQ6](#open-questions)
- [x] The cache in `user_repo_access`: used for up to
      `visibility.max_age`, refreshed in the background past half of it,
      and marked stale by `member`, `membership`, `team`, `team_add`,
      `repository` and `installation_repositories` events
- [x] The `Principal` interface with an `AllowedRepos` method, and one
      middleware that resolves it into the request context
- [x] A direct fetch of anything in a repository outside the set answers
      not found, identical to something that does not exist
- [x] `GetMe` for the UI: login, name, avatar, and whether they are an
      admin
- [x] The visibility harness: enumerate every API operation from
      `api/openapi.yaml`, call each as a user with no access to a
      seeded private repository, and fail if any response contains that
      repository's id, name or text. A method that returns thread data
      without being covered fails the build
- [x] Tests: concurrent refresh, revoke mid-request, and a check that no
      token appears in logs or traces
- [x] UI: the sign-in redirect, the account menu in the sidebar foot,
      sign out, and a "no repositories visible" page
- [x] Extend the fake GitHub with the user authorisation flow and the
      user installations and repositories endpoints

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Signing in through the real App lands on the UI with a session, and
  the browser holds no GitHub token (checked in the cookie and in
  network traffic)
- A second GitHub account with access to some repositories and not
  others gets an `AllowedRepos` set that matches what GitHub shows them
- The visibility harness passes and fails the build when a deliberately
  unfiltered method is added
- Two concurrent refreshes of one token leave one valid token pair
- Revoking the App on GitHub signs the person out within one request

Met against the fake by `test/e2e` (`TestSignIn`, `TestConcurrentRefresh`,
`TestRevocation`, `TestAccessChanges`, `TestNothingLeaks`,
`TestNoSecretInLogs`), the BFF's and the SPA's `bun test` suites, and
the guards in `internal/store` and `test/e2e/probes_test.go`.

As built: the BFF hands the code to `api` (`POST /session`) and keeps
only the session id, sealed with AES-256-GCM into `__Host-lore_session`;
it sends the id to `api` as `Authorization: Bearer lore_sess_…`
([OQ8](#open-questions)) and `api` stores its SHA-256. The sign-in list
is the `signin` block of `lore.hcl` plus the admins
([OQ7](#open-questions)), checked at sign-in and at every visibility
refresh. A private repository is visible only while the person's listing
is fresh; otherwise the set degrades to the public in-scope repositories
([OQ6](#open-questions)). No operation returns thread data yet, so
"outside the set is not found" is held where it will be read: every
`store.Reader` method takes a `RepoSet` and every query in `read.sql`
filters on it, and `TestEveryOperationIsProbed` fails the build when
`api/openapi.yaml` gains an operation the leak test does not call. lore
has no tracing yet, so the token check covers logs at debug level.

**Deferred - human required:** signing in through the real App needs
`http://localhost:5173/auth/github/callback` (and the deployed origin's,
in Phase 9) among the App's callback URLs, then a look at the cookie and
the network traffic; the `AllowedRepos` comparison needs a second GitHub
account with access to some repositories and not others; revoking on
GitHub needs the real App too (against the fake it signs out by webhook
and by a refused token). `GET /user/memberships/orgs/{org}` with a real
App user token, which `signin.orgs` relies on, is unverified. A
deployment needs an OpenBao transit key and token (Phase 9); local
development seals with `dev/secrets/tokens/key`.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 6: The inbox on real data

Replace the mockup's fixtures for the inbox and the sidebar with the API.

<!--docz:tasks:start-->
#### Tasks

- [x] `internal/service`: inbox functions that take a `Principal`, shared
      by every transport that will ever call them
- [x] One query per view over the projections, each restricted to
      `AllowedRepos`: needs my review, changes since my review, mine needs
      attention, mine waiting on others, mine ready, mine drafts, recently
      done ([OQ10](#open-questions) for assigned and mentioned)
- [x] "Needs my review" counts a team request when the person is in the
      team, and drops a pull request once they have reviewed its current
      head
- [x] Compute the reason string for each row on the server
- [x] `GetInbox` returning the count for every view in one call, and
      `ListView` returning rows with a cursor on `(last_activity_at, id)`
- [x] Rows carry repository, number, title, author and bot flag, state,
      draft, check rollup, review decision, labels, additions, deletions,
      file count, head commit, last activity and the reason
- [x] UI: the API client and TanStack Query, replacing
      `web/src/mock/store` for the inbox and the sidebar counts
- [x] UI: loading, empty and error states for the list, and polling at
      the interval boop uses for lists
- [x] UI: narrowing a view by organisation and repository, held in the
      URL
- [x] Keep the fixtures as the test data for the UI's own tests, shaped
      like the API's responses
- [x] Inbox parity test: "needs my review" compared with the fake's
      `is:open review-requested:@me` result for the same fixtures
- [x] Run every inbox method through the visibility harness

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Signed in as yourself, "Needs my review" lists the same pull requests
  as GitHub's `is:open review-requested:@me` search across the in-scope
  repositories
- Every row's reason is true when checked against the pull request on
  GitHub, for at least one row in each view
- A second account sees counts and rows only for repositories it can
  access, including in the sidebar
- The inbox answers in under 300 ms at the homelab's data size with a
  warm visibility cache
- No inbox page imports from `web/src/mock`

Met against the fake: `TestNeedsReviewMatchesGitHub` holds "needs my
review" to the fake's `review-requested` search after a real backfill and
repair; `TestInbox` in `internal/store` holds every view's rows, its
count and the facts behind each reason, with and without the private
repository; `TestNothingLeaks` probes every view as someone with no
access to a private repository seeded for every view of their inbox.
The inbox page, the sidebar and the badges import nothing from
`web/src/mock`; the review screen still does, until Phase 7.

As built: `internal/service.Inbox` takes the `Principal`, which now says
which GitHub user it is (`UserID`). The store has one query per view
plus one for the seven counts and one for what a row shows; a guard test
wants an `@allowed` filter for every read of threads. "Changes since my
review" leaves out a pull request that asks for the person's review
again, which is in "needs my review". "Recently done" counts a pull
request the person merged, one of their own that was closed, and one
they approved at the head it still has. When someone was asked for
review is known only from a webhook, so a row from the backfill reads
"requested from you" without a time. Narrowing is by owner and
repository in the URL (`?owner=&repo=`), chosen by clicking a row's
repository; author and label narrowing are not in this phase's tasks.
"Assigned and mentioned" is out of the sidebar ([OQ10](#open-questions)).

**Deferred - human required:** the comparison with GitHub's own search,
the truth of each reason on GitHub and the second account's counts need
the real App and a second GitHub account; the 300 ms target needs the
homelab's data (Phase 9).

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 7: The review screen, read only

Real diffs, real comments, and the reviewer's own state (drafts, viewed
files) kept on the server. Nothing is sent to GitHub yet.

<!--docz:tasks:start-->
#### Tasks

- [x] `GetPull`: the header the review screen shows, with base and head,
      body, labels, check rollup, review decision and whether the
      signed-in person is the author
- [x] `GetDiff`: request the pull request from GitHub with the diff media
      type and the person's own token, after the `AllowedRepos` check
- [x] Cache the diff in memory in `api` for a few minutes keyed by
      `(repo_id, base_sha, head_sha)`. Nothing is written to Postgres or
      disk
- [x] Fall back to the pull request files endpoint when GitHub refuses
      the diff for size, and mark the result partial
- [x] `ListReviewComments`: existing review comments from the store,
      keyed by path, side and line, with their diff hunks
      (DESIGN-0001 OQ10)
- [x] `GetDraft` and `SaveDraft`: the review body and line comments per
      person and head commit, saved as they are typed
- [x] `SetViewed`: viewed files per person and head commit
- [x] The queue: the review route takes a view or an explicit list of
      ids, resolved once when the screen opens
- [x] UI: replace the review screen's fixtures with these calls
- [x] UI: a partial-diff notice with a link to GitHub
- [x] UI: prefetch the next item's header and diff while the current one
      is on screen
- [x] UI: a worker pool for highlighting and the library's
      virtualisation, and the diff library split out of the main bundle
- [ ] UI: check the diff theme in light and dark, with screenshot tests
      for the review screen in both
- [x] Tests: diff fetch with the person's token, the cache never serving
      someone who fails the access check, the size fallback, drafts
      surviving a reload

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Any pull request in the inbox opens with the same diff GitHub shows,
  including one large enough to trigger the fallback
- Existing review comments appear on the lines they were made on
- A draft comment and a viewed mark survive closing the tab and signing
  in again
- Moving to the next pull request in a queue shows it without a visible
  load when the prefetch has finished
- A person who loses access to a repository cannot fetch its diff, even
  while a cached copy exists
- No diff text is in Postgres (checked by a query in the test suite)

Met against the fake: `TestReview` in `test/e2e` opens a pull request
through the API and gets the diff the fake serves, once from GitHub with
the person's token and then from memory; a pull request the fake refuses
for size comes back partial, from the files listing, with the files that
have no patch named. Review comments come back with their path, side,
line and hunk. A draft and a viewed mark are there after a new sign-in.
A person taken out of a repository gets 404 for its diff while the cached
copy exists, and no column of any table holds the diff's text.
`TestNothingLeaks` probes the six operations. In the UI's tests the
comments sit on their lines, the draft and the viewed mark survive a
remount, and the next pull request's header and diff are asked for once,
ahead of time.

As built: `internal/service.Review` finds the pull request in the
person's repositories before it reads GitHub, the cache or the draft, so
a pull request that is absent and one that is not visible answer alike.
The cache holds the diff's content only, for five minutes and up to
64 MiB; the links are made per request. The files fallback reads at most
300 files. A draft and the viewed files are kept per person, pull
request and head commit; `getDraft` returns both. The queue is at most
300 pull requests, resolved once from the view or the `only` list in the
URL. The diff follows the page's theme, not the operating system's. The
review panel's buttons are there and disabled until Phase 8, and say so.
`web/src/mock` and the "fixture data" badge are gone already: the
fixtures are under `web/testing`, for tests and `scripts/fixtures-server.ts`.

**Deferred - human required:** the screenshot tests need
`@playwright/test` as a dev dependency, and adding it was declined in
this session: the theme was checked by hand in light and dark from
screenshots of the built SPA. "The same diff GitHub shows", a real pull
request large enough for the fallback, and whether the next pull request
appears without a visible load need the real App and real pull requests.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 8: Review actions as the person

The first writes. Everything here goes to GitHub with the acting
person's own token and is recorded before it is sent.

<!--docz:tasks:start-->
#### Tasks

- [x] `act.Client`: built only from a `Principal` that came through
      sign-in, holding the write methods, with no conversion to or from
      `read.Client`
- [x] `audit_log`: write the intent before the call and the result after,
      with who, what, which thread and commit, and the surface
- [x] `SubmitReview`: one review with the event, the body, the line
      comments and `commit_id` set to the head the person was shown
- [x] Head moved: when the head changed while the person was reading,
      refuse the approval, say so, and show what changed since
- [x] `Comment`: an issue comment on the pull request
- [x] The configurable review footer, `Reviewed in lore` by default
- [x] GitHub is the authority on permission: a 403 is shown as GitHub's
      answer, and stored `permissions` only decide what the UI offers
- [x] A secondary rate limit response pauses and retries with the stated
      delay instead of failing the review
- [x] An `actions.enabled` switch in `lore.hcl`. With it off the service
      is read only
- [x] After a successful action, append an `action` event so the
      projections and the inbox update without waiting for the webhook
- [x] UI: wire approve (two presses of `a`), request changes, comment
      only, and the line comment editor to the API, replacing the
      in-memory store
- [x] UI: the sent state on the review panel, the failure state with
      GitHub's message, and the head-moved state
- [x] Delete `web/src/mock/store` and the "fixture data" badge
- [x] End-to-end tests against the fake: approve, request changes,
      comment with line comments, a moved head, a 403, a revoked token
      mid-submit
- [x] A test that `act.Client` cannot be constructed from an installation
      token

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- An approval made in lore shows on GitHub as a review by the person, at
  the commit they were shown
- A pull request whose head moved between reading and approving is not
  approved, and the screen says why
- Every action attempted, including refused ones, has an `audit_log` row
- With `actions.enabled = false` no write reaches GitHub from any path
- After approving, the pull request leaves "Needs my review" and appears
  in "Recently done" without a page reload
- Nothing under `ui/web/src` imports from `mock/`, apart from tests

Met against the fake: `TestActions` in `test/e2e` signs in and sends
reviews through the API. An approval is on the fake GitHub as the
person's review at the commit they were shown, with the footer; a
request for changes carries its line comments in the same request. An
approval after the head moved on GitHub, before lore's store has heard,
answers `head_moved` with the new head and sends nothing. GitHub's 403
and its 422 for an author approving their own come back as
`github_refused` in GitHub's words. A secondary rate limit is waited out
and the review is made. A token revoked before the submit signs the
person out and sends nothing. With actions off neither a review nor a
comment reaches GitHub. Every one of those attempts, and one on a pull
request the person cannot see, has its `audit_log` row with its outcome.
`TestActionIsReadAtOnce` holds the worker to its half: told that someone
acted, it reads the thread without the debounce and records an event of
source `action`, after which the review request is gone and the review
is in the store, with no webhook. In the UI's tests the second press of
`a` sends the approval and the sidebar's counts follow without a
reload. Nothing under `ui/web/src` imports from `mock/`: the directory
went in Phase 7.

As built: `act.As` is the only way to an `act.Client`, and takes the
person sign-in resolved and the tokens they were issued; a test holds
the package to one exported function and keeps it out of the worker's
imports. The audit row is written by `internal/service` before anything
else is decided, so lore's own refusals are in the log, and it holds no
text the person wrote. The `api` role cannot write the event log
(the grants of Phase 3), so "append an `action` event" is a hint to the
thread's `SyncThread` that a person acted, and the worker appends the
event. The moved-head check asks GitHub for the head with the person's
token; only an approval is refused for it. A pause longer than 45
seconds, or a third one, fails the request with `rate_limited`. The
footer is `actions.review_footer`, and `""` adds none. The header says
`viewer_can_push` and `actions_enabled`; the first only adds a sentence
about what an approval counts for. `r` asks for two presses like `a`.
The `comment` operation is in the API and has no control on the review
screen: "Comment only" there is a review without a verdict.

**Deferred - human required:** an approval "shows on GitHub as a review
by the person" has to be seen on GitHub, with the real App and a pull
request chosen for it (the Phase 1 attribution spike, INV-0001, is the
same check). The inbox following an approval "without a page reload"
end to end needs the local stack with the real App.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 9: Deploy to the homelab and harden

Run it for real, on the chart, and prove the parts that only show up
under real use.

<!--docz:tasks:start-->
#### Tasks

- [x] Reshape `charts/lore` for the service as built
      ([OQ11](#open-questions)): `api`, `ingest` and `worker` Deployments
      from one image, the UI Deployment, `lore.hcl` rendered into a
      ConfigMap, secrets as mounted files, the migrate hook, and
      helm-unittest suites for each
- [x] Publish the `lore-ui` image from the release train: a
      `ui-release` bake target, and image, signing and provenance jobs
      beside the existing ones
- [x] Ingress for the UI and for the webhook endpoint, and nothing else
      reachable from outside
- [x] End-to-end suite in k3d with the fake GitHub, real Postgres and
      real Temporal, in CI
- [ ] Playwright flows against that stack: sign in, inbox, open a review,
      approve, and axe checks on both screens
- [x] Deploy to the homelab, install the App on `donaldgifford`, backfill
- [ ] Prove repair in the homelab by stopping `ingest` for an hour
- [ ] Invite a second GitHub account with partial access and confirm
      what it can and cannot see
- [ ] Load: replay a recorded week of deliveries at ten times speed and
      watch lag and budget
- [x] Dashboards and alerts for the metrics in DESIGN-0001
- [x] A runbook: rotate the App key and the token key, resync a
      repository, rebuild projections, revoke a person
- [x] Use it for a week of real review and write down what is wrong
- [x] Update DESIGN-0001 with what changed during the build, and set this
      document's status

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- A week of your own reviews done in lore, with every approval
  attributed to you on GitHub
- The hour-long `ingest` outage is repaired with no manual step
- The second account cannot find any trace of a private repository it
  lacks access to, in the UI or the API
- The k3d end-to-end suite and the Playwright flows pass in CI
- A release publishes the service image, the UI image and the chart at
  one version, all signed
- RFC-0001's success criteria for the inbox, single review and repair
  are met. The ones for sweeps, search, Jira and agents are untouched

The chart, the release train's `lore-ui` jobs, the k3d suite and the
alerts are built and pass locally: `just helm-test`, and `just k3d-e2e`
against a k3d cluster with the three images. The runbook is
[RUNBOOK-0001](../runbook/0001-operate-lore.md); it needed entry points
that did not exist, so `lore admin rebuild`, `resync` and `revoke` were
added (`cmd/lore/admin.go`) and run in the k3d stack. The chart also has
an HTTPRoute beside each Ingress, a NetworkPolicy and `extraObjects`.

**As of 2026-12-31.** lore has run in the homelab since 2026-12-15 and
has been used for review since. What that use found wrong was fixed as
it came up: the first deploy's findings (#5), then IMPL-0002's
operability work and the fixes after it (#18, #19). The k3d suite passes
in CI on `main`, and the release train has published every version up to
v0.5.1.

Decided on 2026-12-31, by Donald:

- **Dropped for now:** the Playwright flows, their axe checks and the
  screenshot tests of Phase 7. The k3d suite walks the same flow (sign
  in, inbox, approve, sign out) over HTTP through the BFF, without a
  browser
- **Deferred to the stage that adds a second person or organisation**
  (DESIGN-0001's rollout, stage 4): the second account with partial
  access, and with it the three open spikes of Phase 1 and the
  comparisons of Phases 5 and 6 that need it. Until then the visibility
  harness holds the same property over every API method against the
  fake, and nobody but the owner signs in

- **Deferred while the major features are still going in:** the
  hour-long `ingest` outage in the homelab (`test/e2e` repairs an outage
  from the schedule against the fake), and the load replay, which needs
  a recorder and a replayer for a week of deliveries that do not exist
  yet

The tasks these decisions leave unchecked stay unchecked: they were not
done. This document is **Completed** with them carried forward, to be
picked up by a later plan.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

## Open Questions

Each question has lettered options. **a** is the recommendation. Write
the chosen letter, or your own answer, on the **Answer** line.

### 1. How much of DESIGN-0001 does this plan cover?

- **a.** The MVP cut above. Search, the thread list and page, issues and
  sweeps go into IMPL-0002 once this is in use.
- **b.** All of DESIGN-0001 in this document, with those as later phases.
- **c.** The MVP cut plus sweeps (see question 12).

**Answer:** a (2026-12-11)

### 2. Which API transport?

DESIGN-0001 leans to ConnectRPC and names it as the first ADR. The only
streaming method in the design is `WatchSweep`, which is outside this
plan.

- **a.** ConnectRPC, as the design states, with a short spike in Phase 1
  that the BFF proxy carries it. One schema for Go and TypeScript.
- **b.** OpenAPI 3.1 with `oapi-codegen` and `openapi-fetch`, as boop,
  repo-guardian and docz-api do. The BFF proxy, `check-api` and the API
  test helpers carry over unchanged.
- **c.** OpenAPI now, and revisit ConnectRPC when sweeps need a stream.

**Answer:** b (2026-12-11)

### 3. How are stored GitHub tokens encrypted?

- **a.** A key from a mounted Secret (AES-GCM, with a key id so it can be
  rotated), behind a `Sealer` interface. OpenBao transit becomes a second
  implementation before the work deployment.
- **b.** OpenBao transit from the start, as DESIGN-0001 leans, with the
  mounted key only for local development.

**Answer:** b (2026-12-11)

### 4. Is the binary and image `lore` or `lored`?

The chart is `lore`. DESIGN-0001 names the binary and image `lored`,
after `boopd`. The template and the release train use `lore`.

- **a.** `lore` everywhere: binary `lore`, images `lore` and `lore-ui`,
  Temporal namespace `lore`. Nothing to rename.
- **b.** `lored` for the binary, image and Temporal namespace, keeping
  the chart as `lore`.

**Answer:** a (2026-12-11)

### 5. Are issues ingested in this plan?

- **a.** Pull requests only. Issue events are still appended to `events`
  as they arrive, so the later projection can be built by replay.
- **b.** Issues too, as rows in `threads`, with no page for them yet.
- **c.** Do not subscribe to issue events until they are needed.

**Answer:** a (2026-12-11)

### 6. Who sees a public repository that is in scope?

To be confirmed by the Phase 1 spike: GitHub's user repositories endpoint
appears to list only repositories the person has an explicit role on.

- **a.** Any signed-in person sees in-scope public repositories, since
  GitHub shows them to everyone. Private ones need the explicit role.
- **b.** Only what the endpoint lists. Stricter and simpler, and a public
  repository is invisible in lore to someone with no role on it.

**Answer:** a (2026-12-11)

### 7. Who may sign in?

- **a.** An allow-list in `lore.hcl`: named logins, or membership of a
  named organisation. Anyone else is refused before a token is stored.
- **b.** Anyone whose `AllowedRepos` is not empty.
- **c.** Anyone who authorises the App. Someone with no access sees an
  empty inbox, and their tokens are stored.

**Answer:** a (2026-12-11)

### 8. How does the API trust a request from the BFF?

DESIGN-0001 does not say. The API will later be reachable directly for
MCP, so the network alone is not enough.

- **a.** The API owns sessions. The BFF's sealed cookie carries a session
  id, the BFF forwards it, and the API looks it up in `sessions` on every
  request. A NetworkPolicy also limits who can reach the API.
- **b.** The BFF mints a short-lived signed token per request, and the
  API verifies the signature.
- **c.** A shared secret header between BFF and API, plus the
  NetworkPolicy.

**Answer:** a (2026-12-11)

### 9. What is the local development stack?

- **a.** Docker Compose for Postgres and a Temporal dev server, with the
  roles run from source by `just` recipes. k3d is kept for the end-to-end
  suite and the chart.
- **b.** k3d for everything, as the template's `just k3d-install` does.

**Answer:** a (2026-12-11)

### 10. What happens to the "Assigned and mentioned" view?

The design defines it over issues and pull requests, with "since I last
looked". Issues are out of this plan under question 5a.

- **a.** Leave it out of the sidebar until issues land. Seven views ship.
- **b.** Ship it for pull requests only, with a last-seen marker per
  person.

**Answer:** a (2026-12-11)

### 11. Is the chart work in this plan?

You said the chart is not needed yet. It is needed to run in the
homelab, which is Phase 9.

- **a.** In Phase 9, as written: the chart is reshaped once, for the
  service that exists by then.
- **b.** A separate IMPL for the chart and deployment, and this plan ends
  at Phase 8 running on the local stack.
- **c.** Deploy to the homelab without the chart at first.

**Answer:** a (2026-12-11)

### 12. Where do sweeps come?

Sweeps are the bulk-approve feature. If most of the review load is
Renovate and Dependabot pull requests, they are the main reason to use
lore. Phase 1 collects the numbers that say.

- **a.** Not in this plan. They open IMPL-0002, ahead of search, if the
  Phase 1 numbers show bots are most of the queue.
- **b.** Add a Phase 9 for sweeps here, before deployment.
- **c.** Decide after Phase 1's numbers are in.

**Answer:** a (2026-12-11)

### 13. Is the GitHub App private or installable by any account?

A private App can be installed only on the account that owns it. The
design's rollout creates it as installable by any account, for the
second-organisation stage that is outside this plan.

- **a.** Private to `donaldgifford` for this plan. Make it public when a
  second organisation is added.
- **b.** Installable by any account from the start, with question 7
  deciding who gets in.

**Answer:** a (2026-12-11)

### 14. Where do review drafts live while typing?

- **a.** On the server, saved after a short pause in typing, as
  DESIGN-0001 says. A draft follows the person across machines.
- **b.** In the browser's local storage for this plan, moved to the
  server later. Less to build, and a draft is lost with the browser.

**Answer:** a (2026-12-11)

---

<!--docz:file-changes:start-->
## File Changes

| File | Action | Description |
| ---- | ------ | ----------- |
| `cmd/lore/` | Modify | Subcommands for the roles, migrate and config validate |
| `internal/config/` | Create | `lore.hcl` loading and validation |
| `internal/observability/` | Create | Logging, tracing, metrics, health. Copied from boop |
| `internal/platform/github/` | Create | App clients, tokens, rate limits. Copied from boop |
| `internal/temporal/` | Create | Temporal config and dial. Copied from boop |
| `internal/store/` | Create | Migrations, sqlc queries, append and apply, projections |
| `internal/ingest/` | Create | Webhook receive, verify, route |
| `internal/workflows/`, `internal/activities/` | Create | Sync, backfill, repair, installation budget |
| `internal/github/read/`, `internal/github/act/` | Create | The two client types |
| `internal/auth/`, `internal/session/` | Create | The App's user flow, token sealing and refresh, sessions |
| `internal/authorize/` | Create | `Principal`, `AllowedRepos`, the cache, the middleware |
| `internal/service/` | Create | Inbox, pull, diff, draft and review functions shared by transports |
| `internal/api/` | Create | Generated server and handlers |
| `api/openapi.yaml` | Create | The API schema |
| `test/fakegithub/` | Create | The fake GitHub, extended from boop's |
| `test/e2e/` | Create | The k3d end-to-end suite |
| `examples/lore.hcl` | Create | A complete example configuration |
| `ui/server/` | Modify | Sign-in, the session cookie, the `/api` proxy |
| `ui/web/src/api/` | Create | The generated client and the queries |
| `ui/web/src/views/`, `ui/web/src/shell/` | Modify | Inbox, review and sidebar on the API |
| `ui/web/src/mock/` | Delete | Fixtures move to `ui/web/testing/`; the in-memory store goes |
| `ui/e2e/` | Create | Playwright flows |
| `charts/lore/` | Modify | Role Deployments, the UI, `lore.hcl` as a ConfigMap, migrate hook |
| `docker-bake.hcl`, `.github/workflows/` | Modify | The UI release target, integration and end-to-end jobs |
| `justfile`, `mise.toml` | Modify | Dev stack, generate and migrate recipes, generator pins |
| `docs/adr/` | Create | The ADRs from Phase 1 |
| `docs/design/0001-…` | Modify | Amended for the decisions made here |

<!--docz:file-changes:end-->

<!--docz:testing:start-->
## Testing Plan

End-to-end tests are preferred over mocks, as in boop.

- [x] Unit tests: config validation, reason strings, scope filters, the
      refresh race, token sealing, and every parser, as table tests
- [x] Store integration tests on testcontainers Postgres: append and
      apply, idempotency, ordering, rebuild equality, role permissions
- [x] The visibility harness over every API method, failing the build for
      an uncovered method that returns thread data
- [x] Inbox parity against the fake's `review-requested` search
- [x] End to end in k3d with the fake GitHub, real Postgres and real
      Temporal: install and backfill, out-of-order and duplicate
      deliveries, an outage repaired, sign-in and refresh, revoke, review
      submit, a moved head
- [x] Token handling: no token in logs, traces or workflow history
- [x] UI unit tests with `bun test` and Testing Library, keeping the
      mockup's keyboard tests as the screens move to the API
- [ ] Playwright against the real API with a seeded store, with axe
      checks and screenshots of the review screen in light and dark
- [ ] A replayed week of deliveries at ten times speed

The last two are deferred with Phase 9: the Playwright dependency needs
approving, and there is no recorded week until the homelab has run one.
The end-to-end cases run in `test/e2e` against a Temporal dev server and
Postgres, and the chart's own in `test/k3d`.

<!--docz:testing:end-->

<!--docz:dependencies:start-->
## Dependencies

- **A GitHub App** on the `donaldgifford` account, created in Phase 1.
- **Postgres** and **Temporal**, local for development and the homelab's
  for Phase 9.
- **OpenBao** with a transit key for token encryption, in the homelab
  from Phase 5 on. Local development uses a mounted key.
- **boop's packages** to copy from: `internal/platform/github`,
  `internal/temporal`, `internal/observability`, `internal/store`'s
  append-and-apply shape, `internal/ingest`'s verify and route, and
  `test/fakegithub`. `donaldgifford/x` is not published, so these are
  copies.
- **docz-api's packages** as reference for `authorize` and `session`.
- **`@donaldgifford/design-system`** 0.6.0 and **`@pierre/diffs`** 1.7.3,
  already in `ui/`. Diff theming or annotation components that a second
  app would want belong in the design system, not here.
- **The mockup** on `feat/ui-mockup`, merged before Phase 6 starts.
- **A second GitHub account** with partial access, for Phases 5 and 9.

<!--docz:dependencies:end-->

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md)
- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [The UI mockup](../../ui/README.md)
- [boop IMPL-0005](https://github.com/donaldgifford/boop/blob/main/docs/impl/0005-event-store-api-and-management-ui.md)
  (event store, API and management UI)
- [boop IMPL-0004](https://github.com/donaldgifford/boop/blob/main/docs/impl/0004-webhook-ingest-ingest-role-repoworkflow-event-and-changed.md)
  (webhook ingest)
- GitHub:
  [Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app),
  [Refreshing user access tokens](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/refreshing-user-access-tokens)
- [Diffs, from Pierre](https://diffs.com/docs)

<!--docz:references:end-->
