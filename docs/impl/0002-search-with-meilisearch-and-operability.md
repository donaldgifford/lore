---
id: IMPL-0002
title: "Search with Meilisearch, and operability"
status: Completed
author: Donald Gifford
created: 2026-12-15
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# IMPL-0002: Search with Meilisearch, and operability

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Objective](#objective)
- [Scope](#scope)
  - [In Scope](#in-scope)
  - [Out of Scope](#out-of-scope)
- [What the reference projects offer](#what-the-reference-projects-offer)
- [Decisions this plan rests on](#decisions-this-plan-rests-on)
- [Implementation Phases](#implementation-phases)
  - [Phase 1: Decisions and spikes](#phase-1-decisions-and-spikes)
    - [Tasks](#tasks)
    - [Success Criteria](#success-criteria)
  - [Phase 2: Logs and traces (#12, #10)](#phase-2-logs-and-traces-12-10)
    - [Tasks](#tasks-1)
    - [Success Criteria](#success-criteria-1)
  - [Phase 3: Metrics and dashboards (#11)](#phase-3-metrics-and-dashboards-11)
    - [Tasks](#tasks-2)
    - [Success Criteria](#success-criteria-2)
  - [Phase 4: OpenBao login and the chart's doors (#13)](#phase-4-openbao-login-and-the-charts-doors-13)
    - [Tasks](#tasks-3)
    - [Success Criteria](#success-criteria-3)
  - [Phase 5: Issues (question 3)](#phase-5-issues-question-3)
    - [Tasks](#tasks-4)
    - [Success Criteria](#success-criteria-4)
  - [Phase 6: The thread page (question 4)](#phase-6-the-thread-page-question-4)
    - [Tasks](#tasks-5)
    - [Success Criteria](#success-criteria-5)
  - [Phase 7: Meilisearch, the client and the index settings](#phase-7-meilisearch-the-client-and-the-index-settings)
    - [Tasks](#tasks-6)
    - [Success Criteria](#success-criteria-6)
  - [Phase 8: Keeping the index current](#phase-8-keeping-the-index-current)
    - [Tasks](#tasks-7)
    - [Success Criteria](#success-criteria-7)
  - [Phase 9: The search API](#phase-9-the-search-api)
    - [Tasks](#tasks-8)
    - [Success Criteria](#success-criteria-8)
  - [Phase 10: The search page](#phase-10-the-search-page)
    - [Tasks](#tasks-9)
    - [Success Criteria](#success-criteria-9)
  - [Phase 11: Status (#9)](#phase-11-status-9)
    - [Tasks](#tasks-10)
    - [Success Criteria](#success-criteria-10)
  - [Phase 12: Roll out and use it](#phase-12-roll-out-and-use-it)
    - [Tasks](#tasks-11)
    - [Success Criteria](#success-criteria-11)
- [Open Questions](#open-questions)
  - [1. How is this released?](#1-how-is-this-released)
  - [2. One index or two?](#2-one-index-or-two)
  - [3. Are issues searched?](#3-are-issues-searched)
  - [4. Where does a search result open?](#4-where-does-a-search-result-open)
  - [5. What writes to the index?](#5-what-writes-to-the-index)
  - [6. How does a rebuilt index go live?](#6-how-does-a-rebuilt-index-go-live)
  - [7. How is Meilisearch deployed?](#7-how-is-meilisearch-deployed)
  - [8. What happens to the index on upgrade or loss?](#8-what-happens-to-the-index-on-upgrade-or-loss)
  - [9. Which keys do the roles hold?](#9-which-keys-do-the-roles-hold)
  - [10. How does path: match?](#10-how-does-path-match)
  - [11. How is search opened?](#11-how-is-search-opened)
  - [12. Who may read the status?](#12-who-may-read-the-status)
  - [13. How far does tracing reach?](#13-how-far-does-tracing-reach)
  - [14. What identifies a person in the logs?](#14-what-identifies-a-person-in-the-logs)
  - [15. Do bots show in results by default?](#15-do-bots-show-in-results-by-default)
- [File Changes](#file-changes)
- [Testing Plan](#testing-plan)
- [Dependencies](#dependencies)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:objective:start-->
## Objective

Add search to lore: one box that finds any pull request or issue a person
may see by its title, body, comments, labels or changed files, across every
organisation, in Meilisearch. To get there lore also takes in issues, and
gets a page that shows a whole conversation. Alongside it, close the
operability issues filed after the first deployment (#9 to #13), because
search adds a service that can be slow, stale or down, and today nothing but
Grafana would say so.

**Implements:** rollout stage 3 of
[DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md#threads-and-search),
and these issues:

| Issue | What | Phase |
| ----- | ---- | ----- |
| [#12](https://github.com/donaldgifford/lore/issues/12) | Logs that follow one request or one delivery | 2 |
| [#10](https://github.com/donaldgifford/lore/issues/10) | OTLP tracing, with trace ids in the logs | 2 |
| [#11](https://github.com/donaldgifford/lore/issues/11) | The missing metrics, and a `GrafanaDashboard` option | 3 |
| [#13](https://github.com/donaldgifford/lore/issues/13) | OpenBao Kubernetes auth, and per-door network policy | 4 |
| [#9](https://github.com/donaldgifford/lore/issues/9) | A status endpoint and page | 11 |

Logs, traces and metrics come first so that the rest is built with them.
Issues and the thread page come before the index, so that it is built once
over everything, and every result has somewhere to open. Status comes after
search so that it can report on the index.

<!--docz:objective:end-->

<!--docz:scope:start-->
## Scope

<!--docz:in-scope:start-->
### In Scope

- Issues as threads: synced, backfilled and repaired like pull requests.
- A thread page with the conversation of an issue or a pull request.
- Meilisearch indexes of threads and of everything people wrote on them,
  derived from Postgres, kept current from the outbox, and rebuildable
  at any time without stopping search.
- A `search` operation with query prefixes, facets and sorting, limited
  to the person's repositories.
- A search page, reachable from every screen, whose results open on the
  thread page and can be walked as a review queue.
- Meilisearch in the chart, the local stack, the integration suite and
  the k3d suite.
- Everything in issues #9, #10, #11, #12 and #13.

<!--docz:in-scope:end-->

<!--docz:out-of-scope:start-->
### Out of Scope

- The thread list. A search with only filters (`is:open is:issue
  org:acme`) gives the same list.
- Replying, closing or labelling from the thread page.
- Issues in the inbox. The "Assigned and mentioned" view that IMPL-0001
  put off until issues exist becomes possible, and is a plan of its own.
- Sweeps, including acting on a selection of search results.
- Several Apps per scope
  ([#8](https://github.com/donaldgifford/lore/issues/8)).
- Semantic or vector search, and searching diffs or code. The diff is
  never stored
  ([ADR-0008](../adr/0008-diffs-fetched-on-demand-and-never-stored.md)).
- The MCP tools of DESIGN-0003. They will call the same service function.
  [INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md)
  asks whether mcpkit can serve them.

<!--docz:out-of-scope:end-->
<!--docz:scope:end-->

## What the reference projects offer

Checked on 2026-12-15 against each repository's `main`. Only docz uses
Meilisearch. boop and repo-guardian have no full-text search: boop has a
command palette over page names and exact identifiers, and repo-guardian
has filter chips held in the URL. They are the reference for the other
half of this plan.

| From | Take | Change |
| ---- | ---- | ------ |
| docz `internal/search` | The client package: settings applied on start, waiting on the write task, the injected `repo_id IN [...]` filter with "no repositories" matching nothing, filter escaping, sort tokens with `sort` as the first ranking rule | Snippets come back as marked segments, not `<em>` tags inside raw text, because lore's bodies are other people's markdown |
| docz chart, `search-meili*.yaml` | The bundled and external modes, and a separate ServiceMonitor that sends the key | A Deployment, because a StatefulSet cannot change its volume claim for an upgrade. Add a memory cap, a security context, a NetworkPolicy and plain logs. docz has none of these |
| docz `internal/telemetry`, `internal/queue` | OTLP over HTTP, off with no endpoint. The trace context travels in the queued job | Span attributes: docz records `url.path`, which in lore would carry repository names |
| docz `ui/server/tracing.ts` | The BFF's spans and the `traceparent` it forwards | None |
| boop `internal/api/status.go`, `views/status.tsx` | A status computed every 30 seconds into a cache, closed lists of components and states, and a test that no name leaks | No fleet totals, see below |
| repo-guardian `internal/monitoring/emit` | The shape of the `GrafanaDashboard` resource | A chart template, not a generator |

Three things in docz that this plan deliberately does not repeat:

- `docz-api` exits when Meilisearch is unreachable at start. In lore,
  search is an extra: the inbox and reviews must not notice it is down.
- There is no reindex. A settings change or a lost volume needs every
  repository ingested again.
- It is pinned to Meilisearch v1.12, and the current release is v1.60.1.
  [Question 8](#8-what-happens-to-the-index-on-upgrade-or-loss) is about
  not getting stuck the same way.

## Decisions this plan rests on

These follow from what is already built or decided, and were not open
questions.

| Decision | Why |
| -------- | --- |
| Search is optional. With no `search` block in `lore.hcl` there is no search box, and no role needs Meilisearch | Existing deployments upgrade without a new dependency |
| Meilisearch being down costs search and nothing else. It is not part of any role's `/readyz` | The inbox and reviews do not use it |
| A hit is only a pointer. The API re-reads every hit from Postgres with the person's `RepoSet` before answering | A second check behind the search filter ([ADR-0004](../adr/0004-visibility-as-a-cached-per-person-repository-set.md)), and a row never shows a stale title or state |
| `repo:` and `org:` become repository ids before the query is sent. Names are not in the index | Renaming or transferring a repository needs no reindex, and a hidden repository answers exactly as one that does not exist |
| The index is written from Postgres, never from a webhook payload | DESIGN-0001, and it makes a replay harmless |
| Query text is never logged, traced or used as a metric label | It can quote private text |
| Review comment diff hunks are not indexed | They are source code |
| `sync.comment_bodies = false` leaves titles, labels and paths searchable, and no bodies or comments | There are none in the store to index |
| There is no `parseQuery` operation. `search` returns how it read the query | One call fewer than DESIGN-0001 lists, and the two cannot disagree |
| The status page shows no totals across repositories | DESIGN-0001 allows no global counters |

## Implementation Phases

Each phase builds on the previous one. A phase is complete when all its tasks
are checked off and its success criteria are met.

They follow the answers to the [open questions](#open-questions). Each
phase from 2 on is one pull request and one minor release ([question
1](#1-how-is-this-released)). Phases 3 and 4 depend on nothing in this plan
and can move.

---

<!--docz:phase:start-->
### Phase 1: Decisions and spikes

Settle the questions and measure the things the index design rests on,
against real Meilisearch. Spikes are throwaway; their results are in
[INV-0002](../investigation/0002-search-index-spikes-filter-size-tokens-copying-and-trace-context.md).

<!--docz:tasks:start-->
#### Tasks

- [x] Answer the [Open Questions](#open-questions), record each answer
      beside its question, and correct the phases below to match
- [x] Write the ADR for search ([ADR-0009](../adr/0009-meilisearch-as-a-derived-index-of-threads-and-entries.md)): Meilisearch as a derived index, what the two
      documents are, how it is kept current and how a rebuilt index goes
      live (questions [2](#2-one-index-or-two),
      [5](#5-what-writes-to-the-index) and
      [6](#6-how-does-a-rebuilt-index-go-live))
- [x] Amend DESIGN-0001 § Threads and search (the fields an entry copies from
      its thread, and the two result lists), the `search` row of the
      operation table, and the statement that Meilisearch is always external
- [x] Spike: filter size (DESIGN-0001 OQ4). Time a search with `repo_id IN
      [...]` of 200, 1,000, 5,000 and 20,000 ids, and record the size at
      which the fallback by owner would be needed
- [x] Spike: tokens. Search real titles and paths for `go-jose/v4`,
      `v1.2.3`, `charts/lore/values.yaml`, `OIDC` and `internal/store`, and
      choose the separator, dictionary and typo settings from what is found
- [x] Spike: the cost of copying. Every change to a thread rewrites all its
      entries with its list of paths. Take the pull requests with the most
      comments and the most files in the store, and measure the size and
      time of indexing one. Set a limit on copied paths if it is needed,
      and record what it leaves out
- [x] Spike: confirm that a trace context survives an outbox row,
      `SignalWithStart` and a debounced `SyncThread` with
      `go.temporal.io/sdk/contrib/opentelemetry`, and that workflow replay
      stays deterministic

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Every open question has a recorded answer
- The search ADR is Accepted, and DESIGN-0001 no longer contradicts it
  (met: ADR-0009 accepted after the PR merged)
- The INV document has a number for each spike, and any result that
  contradicts this plan has changed it

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 2: Logs and traces (#12, #10)

Make one request and one delivery followable from end to end. Logs and
traces share field names, so they land together.

<!--docz:tasks:start-->
#### Tasks

- [x] Logs: write one `info` line for every delivery `ingest` answers, with
      delivery id, event, action, installation id, repository id, outcome
      and duration. Today a delivery that worked leaves no line
- [x] Logs: carry the delivery id through the outbox payload and the
      `SyncThread` hint into the worker's log lines. A sync that answers
      several hints logs the first id and how many there were
- [x] Logs: add the response size and the signed-in user's GitHub id to the
      API's request line ([question
      14](#14-what-identifies-a-person-in-the-logs)). Keep logging the route
      pattern and not the path
- [x] Write the log and span field names down once, in
      `internal/observability/doc.go`, and use the constants in every role
      and in the BFF
- [x] Traces: add a tracer provider to `internal/observability`, exporting
      OTLP over HTTP and configured only by the standard `OTEL_*` variables.
      With no endpoint set nothing is exported. The W3C propagator is always
      installed
- [x] Traces: log the first failed export, and count failures, so a wrong
      endpoint does not look like success
- [x] Add a log handler that writes `trace_id` and `span_id` on every line
      logged inside a span
- [x] Instrument the API and `ingest` servers, Postgres, the GitHub clients,
      OpenBao and the Temporal client and worker
- [x] Add a nullable `traceparent` column to `outbox` so a trace spans
      `ingest` and `worker`, and carry it in `workflows.Hint`: the
      Temporal interceptor carries only the first hint's trace (INV-0002).
      A sync that answers several hints links to the others' traces
- [x] BFF: continue an incoming `traceparent` or start one, and forward it
      to the API ([question 13](#13-how-far-does-tracing-reach))
- [x] Keep names out of spans: route templates instead of URLs on both the
      server and the GitHub client, SQL without arguments, and no query
      strings or bodies. The stock HTTP instrumentation records full URLs,
      which for GitHub contain the repository
- [x] Extend the end-to-end secret check (`TestNoSecretInLogs`) to exported
      spans, and add a check that the seeded private repository's name is in
      neither logs nor spans
- [x] Chart: `tracing.endpoint`, `tracing.sampler` and `tracing.samplerArg`
      values that set the `OTEL_*` variables on the three roles and the UI,
      with helm-unittest cases

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- With a collector in the integration suite, one webhook delivery produces
  one trace from `ingest` through the outbox and Temporal to the projection
  write (met: `TestDeliveryIsOneTrace`, with an in-process recorder)
- One review submitted through the UI's BFF produces one trace covering the
  BFF, the API, Postgres, OpenBao and GitHub (each hop is tested on its
  own; deferred - human required: read one whole trace back from the
  homelab's backend, Phase 12)
- Given a delivery id, searching the logs finds both the `ingest` line and
  the sync it caused, with the same trace id (met: both lines carry
  `delivery_id`, and `trace_id` from the shared trace)
- No token and no private repository name appears in any log line or span at
  debug level (met: `TestNoSecretInLogs`)
- With no endpoint configured, the roles start, behave and log as before
  (met: a no-op provider, and the chart renders as before)
- Issues #10 and #12 can be closed (deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 3: Metrics and dashboards (#11)

Export the three groups DESIGN-0001 lists and lore does not have yet, and
let the chart ship its dashboard to grafana-operator.

<!--docz:tasks:start-->
#### Tasks

- [x] Visibility cache: count hits, background refreshes, blocking refreshes
      and failures, and time the refresh
- [x] Actions: count by action and outcome, using the outcomes `audit_log`
      already records, and count secondary rate limit pauses
- [x] Token refreshes: count by result, including the loser of a refresh
      race
- [x] Keep repository, account and login out of every label, and hold it
      with a test over the registry
- [x] Dashboard: add a row for people (visibility, actions, tokens) to
      `charts/lore/dashboards/lore.json`
- [x] Alerts: token refresh failures, and visibility refresh failures, each
      with a runbook entry in RUNBOOK-0001
- [x] Chart: add `dashboards.grafanaOperator` (`enabled`,
      `instanceSelector`, `folder`, `allowCrossNamespaceImport`), off by
      default. It renders a `GrafanaDashboard` that points at the existing
      ConfigMap, so there is one copy of the JSON
- [x] Fail the render when the option is on with no instance selector, and
      when `dashboards.enabled` is off
- [x] helm-unittest cases, `values.schema.json` and the regenerated chart
      README

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Every metric named in DESIGN-0001 § Observability is exported, or the
  design says why it is not (met: index lag waits for Phase 8, sweep items
  for sweeps)
- Each new panel and alert uses a metric that a test shows is exported
  (met: `TestNoLabelNamesAPersonOrRepository` reads the dashboard and the
  PrometheusRule)
- `helm template` with the option on renders a `GrafanaDashboard` that needs
  no hand-written resource beside it (met: it reads the ConfigMap by
  `configMapRef`)
- Issue #11 can be closed (deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 4: OpenBao login and the chart's doors (#13)

Let the `api` role log in to OpenBao as itself, and give each way into the
release its own list of callers. The second half is independent and can
ship on its own.

<!--docz:tasks:start-->
#### Tasks

- [x] `internal/seal`: log in at `auth/<mount>/login` with a ServiceAccount
      token read from a file, cache the OpenBao token, and log in again when
      two thirds of its life has passed. One login at a time
- [x] On a 403, get the token again (log in, or re-read the file) and retry
      once. A second 403 is reported as it is now
- [x] `lore.hcl`: a `kubernetes` block inside `tokens.transit` with `mount`,
      `role` and `jwt_file`, as an alternative to `token_file`. Naming both
      is a validation error
- [x] Count logins and their failures beside the token metrics of Phase 3
- [x] Chart: a separate ServiceAccount for `api`. The other roles keep the
      shared one
- [x] Chart: a projected token volume with an audience and an expiry, on the
      `api` pods only, and values for the mount, role and audience
- [x] Chart: `networkPolicy.ui.ingressFrom` and
      `networkPolicy.ingest.ingressFrom`, each defaulting to the shared
      `networkPolicy.ingressFrom`
- [x] Tests: a fake OpenBao covering login, renewal, an expired token, a 403
      followed by success, and two 403s; helm-unittest for the volume, the
      ServiceAccounts and both lists
- [x] Runbook: the OpenBao policy and role the login needs, and how to move
      from a mounted token without signing anyone out

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The k3d suite passes with `api` logging in through Kubernetes auth to a
  real OpenBao and no token Secret in the cluster (deferred - human
  required: the suite and its OpenBao are written, but k3s cannot start on
  the development host, whose rootless Docker has no cpuset cgroup
  delegated: "failed to find cpuset cgroup (v2)")
- A token revoked in OpenBao between two requests costs no failed request
  (met in `TestTransitWithKubernetesLogin`, against a fake OpenBao; the
  k3d subtest that revokes in a real one waits with the item above)
- No pod but `api` has the projected token (asserted in helm-unittest)
  (met: `openbao_login_test.yaml`)
- A values file that worked with the previous chart renders the same
  policies and the same token mount (met: rendered against the chart
  before this phase; only the `api` ServiceAccount is new)
- Issue #13 can be closed (deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 5: Issues (question 3)

Make issues first-class threads in the store: synced, backfilled and
repaired as pull requests are. `ingest` already receives issue events and
only notes them, the App already has the permission, and `threads` already
has a `kind`. INV-0001 counted 348 issues, beside 3,552 pull requests.

<!--docz:tasks:start-->
#### Tasks

- [x] Let `ThreadSynced` carry a thread's kind. Recorded events without one
      are pull requests, so the log replays as before
- [x] A GraphQL issue query in `internal/github/read`: title, body, state
      and the reason it was closed, author, labels, assignees and timestamps
- [x] `SyncThread` reads the issue or the pull request by the thread's kind.
      The two share one numbering, so the workflow id does not change
- [x] `ingest`: apply `issues` events and comments on issues, instead of
      noting them, and ask for a sync where the payload is not enough
- [x] A deleted issue leaves the store. A transferred one leaves its old
      repository, and arrives in the new one if that is in scope
- [x] Backfill: an issue pass with a cursor of its own, so that repositories
      already backfilled get their issues without reading their pull
      requests again
- [x] Repair: find issues as well as pull requests updated since the last
      run, inside the same windows and the same rate budget
- [x] Store: check every query that assumes a pull request. The inbox, the
      review operations and the review queue must never show an issue
- [x] `test/fakegithub`: issues in GraphQL, search, webhooks and comments
- [x] Tests: install and backfill, open, edit, comment, close, reopen,
      delete and transfer, an outage repaired, and a rebuild that gives the
      same rows

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- After the deployment upgrades, every in-scope repository's issue count
  matches `gh search issues` with no manual step (deferred - human
  required: the homelab deployment; the issue pass starts on its own for
  every repository, `TestInstallAndBackfill`)
- An issue opened, commented on and closed on GitHub has the right state in
  the store within the debounce interval plus a few seconds (met against
  the fake: `TestIssueLifecycle` applies each webhook with no read of
  GitHub; on real GitHub, deferred - human required)
- The inbox's rows and counts are identical before and after the issues
  arrive (met: every inbox query joins `pulls`; `TestNoIssueInPullViews`)
- The issue backfill leaves the budget live sync needs, and
  `lore_sync_lag_seconds` does not rise during it (met by construction: it
  runs as `ClassBackfill` under the same lease as the pull request pass;
  the lag in the homelab is deferred - human required)
- `lore admin rebuild` gives the same projections for a log recorded before
  this phase (met: an event without a kind replays as a pull request,
  `TestIssueIsAThreadWithoutAPull`; `TestIssueLifecycle` rebuilds and
  compares)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 6: The thread page (question 4)

One page for any thread, at `/t/:owner/:repo/:number`: the conversation in
order, for an issue or a pull request. Search results open here. It is
read only, and replying stays on GitHub.

<!--docz:tasks:start-->
#### Tasks

- [x] `getThread` in `api/openapi.yaml`: the header of an issue or a pull
      request, with state, author, labels, assignees and the body
- [x] `listEntries`: comments, reviews and review comments with state
      changes between them, oldest first and paged. Review comments are
      grouped under their review, with the diff hunk they were made on
- [x] A page can start at a given entry, so that a link to one comment in a
      long thread opens there
- [x] State changes before lore was installed are not in the store, because
      they come from webhooks. Show opened, closed and merged from the
      thread itself, and the rest only where it is known
- [x] A thread outside the person's repositories answers exactly as one that
      does not exist. Add both operations to the visibility harness
- [x] UI: the page, with bodies through the existing markdown component,
      `#comment-…` links, a link to GitHub, and "Review" on an open pull
      request
- [x] The review screen links to the conversation, and an entry on a line
      links back to that line
- [x] With `sync.comment_bodies = false`, say that bodies are not stored and
      link to GitHub
- [x] Tests: the order of mixed entries, paging from the middle, a deleted
      comment, an issue, and the page's states

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Any thread in the store opens with every comment and review GitHub shows,
  in the same order (met against the store and the fake:
  `TestConversationOrder`, `TestThreadPageReads`; against a real thread in
  the homelab, deferred - human required)
- A link to a comment opens with that comment in view, also in a thread of
  more than 100 entries (met: `TestConversationPaging`, and the UI test of
  a 150-entry thread opened at its 120th)
- The visibility harness passes with both operations (met:
  `TestNothingLeaks` probes `GetThread` and `ListEntries`)
- `just ui-check` passes (met), and the page was looked at in a browser in
  light and dark (deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 7: Meilisearch, the client and the index settings

Give Meilisearch somewhere to run in every environment, and lore a client
for it. Nothing is indexed yet.

<!--docz:tasks:start-->
#### Tasks

- [x] Local stack: Meilisearch in `dev/compose.yaml` at a pinned version
      with a Renovate annotation, and the same pin used by the tests and the
      chart
- [x] Config: an optional `search` block in `lore.hcl` with `url`,
      `search_key_file` and `index_key_file`. `api` reads the first key and
      `worker` the second ([question 9](#9-which-keys-do-the-roles-hold))
- [x] `internal/search`: the client, copied from docz `internal/search` with
      the source named in the package doc, over `meilisearch-go`
- [x] The `threads` document, one per pull request or issue: `repo_id`,
      `number`, title, body, paths, labels, kind, state, draft, author and
      whether it is a bot, assignees, review decision, checks, and created,
      updated and closed times. Its id is `<repo_id>-<number>`
- [x] The `entries` document, one per comment, review or review comment that
      has a body: its own kind, author, body and time, and **a copy of its
      thread's** title, kind, state, labels, author, assignees, paths,
      review decision and checks. The copy is what lets `is:open label:bug
      timeout` find a comment ([question 2](#2-one-index-or-two)). Its id is
      `<kind>-<id>`, and the entry's GitHub id is unique within its kind.
      The copy holds the first 300 paths and all their directories
      (INV-0002)
- [x] Every document carries a digest of its own content, for the check in
      Phase 8
- [x] In both indexes, the directories above each changed file as a
      filterable list, so that `path:` is an exact filter ([question
      10](#10-how-does-path-match))
- [x] The settings for both: `threads` searches title, labels, paths and
      body in that order, and `entries` searches the body. Both have `sort`
      as the first ranking rule, the default tokenizer with typos off on
      `paths` and `dirs` (INV-0002),
      and `maxValuesPerFacet` above the number of repositories a person can
      see (the default of 100 is less than the homelab has)
- [x] Give the settings and the two documents one version number in the
      code, for Phase 8
- [x] Chart: `search.mode` of `disabled` (the default), `bundled` or
      `external` ([question 7](#7-how-is-meilisearch-deployed)). Bundled is
      one Deployment that is recreated and not rolled, a Service, and a
      volume claim named after Meilisearch's minor version ([question
      8](#8-what-happens-to-the-index-on-upgrade-or-loss)), keyed from an
      existing Secret
- [x] Chart, bundled: set `MEILI_MAX_INDEXING_MEMORY` and
      `MEILI_MAX_INDEXING_THREADS` from values, because Meilisearch
      otherwise sizes itself by the node and not by its limit. Analytics
      off, colours off, and the same security context as lore's pods
- [x] Chart, bundled: a NetworkPolicy that admits `api`, `worker` and
      `metricsFrom` only, and a ServiceMonitor of its own that sends the key
- [x] Tests: filter building and escaping, settings and document building as
      table tests; the client against a real Meilisearch in the integration
      suite

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- `just dev-up` starts Meilisearch, and `lore worker` creates both indexes
  with their settings. A second start changes nothing (met: `just dev-up`
  brings it up healthy; `TestEnsureIsIdempotent` shows both indexes made
  and a second start changing neither settings nor documents. Since Phase
  8 the worker makes them through a rebuild: `worker.WatchIndex` starts
  one when there is no live pair)
- `lore config validate` accepts a file with no `search` block and names
  every problem in a broken one (met: `TestParseSearch`,
  `TestParseReportsEveryProblem`)
- The k3d suite runs with the bundled mode on (`test/k3d/values.yaml`
  turns it on; running the suite is deferred - human required, as in
  Phase 4: this host's rootless Docker has no cpuset cgroup for k3s)
- With `search.mode=disabled` the chart renders exactly what it rendered
  before (met: byte-identical renders of `minimal.yaml` and
  `ci-values.yaml` against the commit before the chart change)
- Killing Meilisearch leaves every role ready and the inbox answering
  (met by construction: no role has a readiness check on Meilisearch, and
  the worker's `WatchIndex` only logs while Meilisearch is unreachable,
  `TestRebuildReason`)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 8: Keeping the index current

Index every change through Temporal, rebuild both indexes without stopping
search, and prove that what is indexed is what is stored. The last part is
the point of this phase: a search index that is quietly wrong is worse
than none.

<!--docz:tasks:start-->
#### Tasks

- [x] Outbox: a new kind `index`, keyed by thread. The store writes it in
      the event's transaction whenever an applied event changes what a
      document is built from, in one place and not at each caller
- [x] Write no `index` rows while there is no `search` block, because nothing
      would ever take them. Turning search on starts with a full build, so
      nothing is missed
- [x] Cover what changes many threads at once: a label renamed or deleted,
      and a repository purged, which deletes its documents by `repo_id`
- [x] The unit of work is a thread. Indexing one reads the thread and all
      its entries in one database snapshot and writes the thread's document
      and every entry's, so that closing a pull request also updates the
      copies on its comments. Deleted entries leave a row behind in the
      store, and their documents are deleted from it
- [x] `ingest`'s dispatcher does not hand `index` rows over one by one.
      While any are waiting it starts the `IndexBatch` workflow, under one
      fixed workflow id, doing nothing if it is already running
- [x] `IndexBatch` ([question 5](#5-what-writes-to-the-index)): an activity
      claims a batch of rows, writes both indexes, waits for both of
      Meilisearch's tasks and only then completes the rows. The workflow
      repeats it until none are waiting, and then ends. Batches are limited
      by size in bytes as well as by count
- [x] One workflow id means one writer, so an older document cannot
      overwrite a newer one. An activity stops its requests before its
      timeout, so that a retry never overlaps it
- [x] Make `lore_outbox_depth` a gauge per kind, and keep
      `LoreOutboxBacklog` on the kinds that only need handing over.
      Otherwise a backfill would raise an alert that blames Temporal
- [x] A `search_index` table naming the live pair of indexes, their version
      and when they were built. `api` may read it and `worker` may write it
      ([question 6](#6-how-does-a-rebuilt-index-go-live))
- [x] A `ReindexAll` workflow: build a new pair from Postgres in pages,
      resumable, then in one Postgres transaction make the pair live and
      queue every thread and repository with an event recorded since the
      build began
- [x] Delete the replaced pair an hour later, from the maintenance workflow
- [x] Start a rebuild by itself when there is no live pair, when the live
      one has an older version than the code, or when Meilisearch no longer
      has it (an empty volume). The old pair keeps answering meanwhile
- [x] `lore admin reindex`, and have `lore admin rebuild` start one when it
      finishes
- [x] `lore admin verify-index`, also run nightly: compare the id and digest
      of every document with Postgres, report what is missing, extra or
      different, and queue those threads. Anything found that was not
      already waiting is a bug, so it is counted and has an alert
- [x] Metrics: index lag from event to searchable, documents written,
      failures, the last rebuild and what the last check found. Add a
      dashboard row, and alerts for lag and for a failing `IndexBatch`
- [x] Equality test: apply a generated sequence of events, with duplicates
      and out of order, and hold the index to one built from empty. This is
      the store's rebuild test, one layer further
- [x] Integration tests: a title edit, a new, an edited and a deleted
      comment, a close and a label change reaching every entry's copy, a
      label rename, a purge, writes during a rebuild, and a rebuild
      interrupted halfway

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- After the fake's backfill, `threads` holds one document for each pull
  request and issue, `entries` holds one for each comment and review with a
  body, and `verify-index` finds no difference (met:
  `TestSearchFollowsGitHub` in `test/e2e`)
- The equality test passes over at least 1,000 generated sequences (met:
  `TestIndexMatchesARebuild`, 1,000 sequences)
- Closing a pull request moves its comments from `is:open` to `is:closed`
  results (met at the index: `TestSearchFollowsGitHub` closes a pull
  request and every entry's copy moves from `state = open` to `state =
  closed`; the `is:` syntax is Phase 9's)
- A comment made on GitHub is searchable within the debounce interval plus
  five seconds (met: `TestSearchFollowsGitHub`)
- Changes made while a rebuild runs are in the new pair, and searches answer
  throughout (met: `TestIndexFollowsTheStore`, "writes during a rebuild";
  the old pair stays live until `GoLive`'s one transaction)
- Stopping Meilisearch, and then Temporal, for ten minutes during a burst of
  deliveries loses nothing: `verify-index` finds no difference soon after
  each returns (deferred - human required: an outage drill on a
  deployment. By construction nothing is lost: index rows are completed
  only after Meilisearch finishes, `IndexBatch` retries without limit,
  and outbox rows outlive Temporal being away)
- Emptying Meilisearch's volume repairs itself with no manual step (met by
  construction: `worker.WatchIndex` starts a rebuild when the live pair is
  missing from Meilisearch, `TestRebuildReason`)
- A rebuild of 4,000 generated threads with 20 entries each, at least the
  backlog measured in INV-0001, finishes in under five minutes (met:
  `TestRebuildAtScale` with `LORE_INDEX_SCALE` set, 6.9s locally)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 9: The search API

One operation that turns what a person types into hits they may see.

<!--docz:tasks:start-->
#### Tasks

- [x] The query parser in `internal/service`: quoted phrases, `-` to negate,
      and the prefixes `org:`, `repo:`, `author:`, `commenter:`,
      `assignee:`, `label:`, `path:`, `is:` (`pr`, `issue`, `open`,
      `closed`, `merged`, `draft`, `bot`), `review:`, `checks:`, `before:`
      and `after:`, with `@me` for a login
- [x] Repeated `org:`, `repo:` and `author:` widen a search, and repeated
      `label:` and `path:` narrow it. `author:` is the thread's author and
      `commenter:` the entry's, so `commenter:` gives results only under
      Comments. Document this in the API and on the page
- [x] An unknown prefix is text, so that a pasted error message still
      searches. A known prefix with a bad value is a 400 that says what was
      expected
- [x] `acme/api#418`, `#418` and a GitHub URL of an issue or a pull request
      are looked up in Postgres and come first
- [x] `search` in `api/openapi.yaml`: `q`, `in` (`threads` or `comments`),
      `sort` (relevance, updated or created) and `page_token`. It returns
      the hits of one kind, facet counts, how the query was read, and the
      totals of both kinds, from one multi-search request
- [x] A thread hit carries the fields of an inbox row, so that one component
      draws both. A comment hit carries its thread's title, number and
      state, and its own author, time and id. Snippets are segments that are
      marked or not
- [x] Every call takes the person's `RepoSet`. No repositories means no
      results without asking Meilisearch
- [x] Re-read the hits from Postgres with the `RepoSet`, and drop the ones
      that are not there
- [x] Facets: issue or pull request, state, people or bots, author, label
      and repository. Repository ids become names only for repositories in
      the `RepoSet`
- [x] Return `search_unavailable` (503) when Meilisearch does not answer in
      two seconds, and `search_disabled` when there is no `search` block.
      `getMeta` says whether search is on
- [x] Cap the query at 512 bytes, and limit each person to a few searches at
      a time
- [x] Add `search` to the visibility harness against real Meilisearch, for
      both kinds: text that exists only in the private repository's threads
      and comments, its name in `repo:`, its labels and paths, both totals
      and every facet
- [x] Metrics and spans for search: duration, outcome and Meilisearch's own
      time, without the query text
- [x] Tests: the parser as a table test with a fuzz target, and paging,
      sorting and facets in the integration suite

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The visibility harness passes, and fails when the search filter is
  removed. A separate test feeds the service a hit from a hidden repository
  and shows that the Postgres check drops it (met: `TestNothingLeaks`
  searches both kinds for the canary's text, labels, paths, `repo:` and
  number, and fails with the filter taken out; `TestSearchMatchesSQL`,
  "the Postgres check drops a hit", and `TestSearchDropsWhatTheStoreDoesNotShow`)
- `path:charts/lore is:merged -is:bot` returns exactly the pull requests,
  and under Comments exactly the comments, that the same question returns in
  SQL on the fixture data (met: `TestSearchMatchesSQL`, both kinds, on
  90 generated threads)
- `repo:` with a hidden repository and with one that does not exist give
  byte-identical answers (met: `TestNothingLeaks`; the answer echoes the
  name asked for in `query`, and past that the bytes are the same)
- A requested sort is a total order across pages, with no hit repeated or
  missing (met: `TestSearchMatchesSQL`, both kinds by updated and created,
  pages of 7 and of 11 in the same order)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 10: The search page

Search from anywhere, narrow with a click, and read or review what was
found.

<!--docz:tasks:start-->
#### Tasks

- [x] The design system's `SearchTrigger` in the top bar, opened by `⌘K`,
      `Ctrl+K` or `/`, hidden when search is off ([question
      11](#11-how-is-search-opened))
- [x] `/search?q=…&in=…&sort=…`: the query box, two tabs, "Issues and pull
      requests" and "Comments", each with its total, hits with their
      snippets, and the facets beside them. The URL is the only state
- [x] Choosing a facet edits the query text, so the box always says what is
      being searched and a link reproduces it
- [x] The People / Bots control from the inbox, writing `is:bot` or
      `-is:bot` ([question 15](#15-do-bots-show-in-results-by-default))
- [x] Move the inbox's row into a component that both pages use, and give it
      an issue's form
- [x] Draw snippets from segments as text. Nothing from a hit is ever
      rendered as HTML
- [x] A thread opens its thread page, and a comment opens the thread page at
      that comment ([question 4](#4-where-does-a-search-result-open))
- [x] `j`, `k`, `Enter` and `x` work as in the inbox. "Review these" walks
      the selected open pull requests as a review queue, up to the queue's
      limit of 300, and going back returns to the search
- [x] States: before typing (the prefixes, with examples), no results, a
      query the API refused with its reason, search unavailable, and more
      than 1,000 results
- [x] Keep the previous results on screen while the next load, and cancel
      requests that were overtaken
- [x] Keep the query out of the BFF's logs and spans
- [x] Tests: the keyboard, the tabs and their totals, facets editing the
      query, the queue from a selection, each state, and a snippet that
      contains markup

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- From any page, finding a thread by a word in one of its comments and
  opening it at that comment takes no mouse (met: "from the inbox to a
  comment, with no mouse" in `ui/web/src/views/search.test.tsx`: Ctrl+K,
  the word, Enter, `]`, Enter)
- Every search can be shared as a link that gives the same query, tab and
  order (met: "the link is the search")
- A comment containing `<img onerror>` shows as that text (met: "a snippet
  holding markup shows it as text")
- `just ui-check` passes, and the page was looked at in a browser in light
  and dark (`just ui-check` passes; the look in a browser, light and dark,
  is deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 11: Status (#9)

A page that answers "is lore healthy and caught up?" without Grafana.

<!--docz:tasks:start-->
#### Tasks

- [x] `getStatus` in `api/openapi.yaml`, answered without a session as
      `getMeta` is ([question 12](#12-who-may-read-the-status)): an overall
      state, and components from a closed list with `operational`,
      `degraded`, `down` or `unknown`
- [x] Components: API, Postgres, Temporal, workers, webhooks (time since the
      last delivery), sync (the oldest waiting work), repair (time and
      result of the last run), backfill, GitHub budget, OpenBao and search
      (index lag, last rebuild, and whether the last nightly check was
      clean)
- [x] Compute it every 30 seconds into memory, as boop does. The handler
      never queries
- [x] A migration that lets `api` read what it needs: times and states of
      `deliveries` and `outbox` by column, never their payloads
- [x] Read the GitHub budget from each installation's workflow with the
      query it already answers
- [x] `getSyncStatus` for admins: each installation and repository with its
      backfill, last repair and remaining budget
- [x] UI: `/status` from the design system's status parts, outside the
      sign-in gate and linked from the account menu and the signed-out page,
      with the admin detail below it for admins
- [x] A test like boop's that the status holds no repository, account or
      installation name, and no total. Add both operations to the visibility
      harness
- [x] Tests: each component going down on its own, and everything unknown
      before the first refresh

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Stopping each dependency in turn in the local stack changes exactly its
  component within a minute (deferred - human required: a drill on the
  local stack. `TestEachComponentOnItsOwn` breaks each dependency alone in
  the service and only its components change; the report refreshes every
  30 seconds)
- The page answers while Postgres is down (met by construction: the
  handler reads only the last report, and the UI's `/status` is outside the
  sign-in gate; `TestEachComponentOnItsOwn`, "postgres")
- Someone who is not an admin gets 403 from `getSyncStatus`, and `getStatus`
  does not say how many repositories lore holds (met:
  `TestStatusNamesNothing` in `test/e2e`, which finds no name and no number
  in it, and `TestGetSyncStatusIsForAdmins`)
- Issue #9 can be closed (deferred - human required: closing the issue)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 12: Roll out and use it

Turn it on for real, and prove the parts that only real data shows.

<!--docz:tasks:start-->
#### Tasks

- [x] Write down the values and secrets this plan adds, as an issue for the
      homelab: the Meilisearch key, the search mode, the tracing endpoint,
      the OpenBao role and the dashboard option (the list is
      RUNBOOK-0001's Procedure 8, and the homelab has search on)
- [x] Deploy with search off first and let the issue backfill finish, then
      turn search on and watch the first rebuild (search is on in the
      homelab, confirmed by Donald on 2026-12-31)
- [x] Remove the deployment's workarounds that #11 and #13 replace: the
      minted token, the hand-written dashboard resource and the extra
      network policy (checked in the homelab on 2026-12-31: the `api`
      role logs in to OpenBao as its own ServiceAccount and nothing mints
      a token, and the one dashboard and all five network policies are
      the chart's)
- [x] Read one delivery's trace back from the tracing backend. A lack of
      errors is not proof that spans arrive (read back from Tempo in the
      homelab on 2026-12-31: `lore-ingest`, the worker's `sync` and the
      api role's `search`)
- [x] Measure the numbers the criteria name: index lag, rebuild time and
      search time (read from the homelab's Prometheus on 2026-12-31, over
      14 days; the figures are under the criteria below. A rebuild's
      duration is not exported, only when it last happened, so the 6.9s
      for INV-0001's backlog locally is still the only rebuild time)
- [x] Runbook: rebuild and verify the index, upgrade Meilisearch, rotate its
      key, and what to do when it runs out of memory
- [ ] Sign in as a second GitHub account with partial access and search for
      text in a repository it cannot see (deferred on 2026-12-31 to the
      stage that adds a second person, as in IMPL-0001, and not holding
      this plan open:
      [#20](https://github.com/donaldgifford/lore/issues/20))
- [x] Use it for a week, and write down the searches that failed (in use
      since 2026-12-16; asked on 2026-12-31, Donald recalls no search
      that should have found something and did not;
      [#21](https://github.com/donaldgifford/lore/issues/21))
- [x] Update DESIGN-0001's "as built" section, the README, CLAUDE.md and
      this document's status (Completed on 2026-12-31, with the second
      account of #20 carried forward)

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Search is on in the homelab with no workaround left from issues #9 to #13
  (met, checked on 2026-12-31)
- The nightly check finds no difference on seven nights in a row (met:
  `VerifyIndex` completed on eight consecutive days, 2026-12-21 to
  2026-12-28, on one worker pod, and three more since, with
  `lore_index_verify_differences` at 0 throughout;
  [#22](https://github.com/donaldgifford/lore/issues/22))
- Search answers in under 200 ms at the 95th percentile on the homelab's
  data (met, narrowly and on little data: 0.19 s over the 51 searches of
  14 days, of which 45 took under 100 ms and none over 250 ms.
  Meilisearch's own 95th percentile is 0.10 s, and index lag's is 1.8 s
  over about 5,500 updates. Two things the figure leaves out or adds:
  the first search after the `api` role restarts is not counted, and
  that is the slow one, at 1.6 s and 2.3 s on 2026-12-31; and searches
  the browser had already abandoned are counted,
  [#26](https://github.com/donaldgifford/lore/issues/26). Six of the 51
  were refused as bad requests, which is worth a look with #26: a
  filter half typed is one)
- A week of use has no search that should have found something and did not,
  or each one has an issue (met: none recalled in two weeks of use)
- The second account finds no trace of a repository it cannot see, in hits,
  totals or facets (in the harness, met: `TestNothingLeaks`; on GitHub,
  deferred with [#20](https://github.com/donaldgifford/lore/issues/20)
  and not holding this plan open)
- RFC-0001's criterion is met: searching by changed path returns matching
  pull requests across repositories (met against the fixture:
  `TestSearchMatchesSQL`, `path:charts/lore` across acme/api and acme/web;
  on the homelab, deferred - human required)

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

## Open Questions

All answered on 2026-12-15, and the phases above follow the answers. In
each question **a** was the recommendation.

### 1. How is this released?

Every merge to `main` with a version label is a release.

- **a.** One pull request and one minor release per phase, from Phase 2
  on. Search stays off until it is configured, so half of it can ship
  safely, and the operability phases are useful straight away.
- **b.** One pull request for everything, as IMPL-0001 was. There is one
  release to deploy, but a very large review and nothing usable until
  the end.
- **c.** Two: Phases 2 to 4, then the rest.

**Answer:** a (2026-12-15)

### 2. One index or two?

DESIGN-0001 has an index of threads and an index of entries (comments and
reviews), with comment hits grouped under their thread. Working it
through showed a gap: an entry has no state, label or path, so
`is:open label:bug timeout` could not find a comment. Totals and pages
also have no clear meaning across two lists. Changes Phases 7 to 10.

- **a.** One index, one document per pull request, with its comments
  inside it. Every filter applies to comment matches too, and totals,
  facets and pages are simple. Each new comment rewrites that pull
  request's document, and words past position 65,535 of one thread's
  comments are not searchable.
- **b.** Two indexes as designed, with each entry also carrying its
  thread's state, labels and author. Comments rank individually, but
  closing a pull request rewrites all its entries, and grouping happens
  in lore.
- **c.** Two indexes shown as two tabs, "Pull requests" and "Comments",
  each with its own filters and total.

**Answer:** "b or c, we want all it searchable but need to make sure this
indexes correctly for that" (2026-12-15). Settled as **c**, with the copied
fields of **b**:

- Both options index every comment as its own document, so nothing is cut
  off and comments rank on their own. Copying the thread's fields onto each
  comment is what makes filters work on comments, so **c** needs it too.
- They differ only in what the page shows. One mixed list has no true total
  and no stable pages, because its two halves come from two indexes. Two
  tabs have both.
- "Indexes correctly" is Phase 8: a thread and its comments are always
  indexed together, a generated-events test holds the index to one built
  from empty, and a nightly check compares every document with Postgres.

### 3. Are issues searched?

Issue events are in the event log, but lore syncs, backfills and projects
pull requests only. Adds Phase 5.

- **a.** Pull requests only. The document has a `kind`, so issues can be
  added later without changing the API.
- **b.** Issues too, with their sync, backfill and repair added before
  the index. This is the largest single addition possible to this plan, and
  it spends more of the GitHub rate budget.

**Answer:** b (2026-12-15)

### 4. Where does a search result open?

The review screen works for any pull request, open or merged. It shows
comments on lines but not the conversation. Adds Phase 6.

- **a.** The review screen. A matching conversation comment links to
  itself on GitHub. The thread page stays a later plan.
- **b.** Build DESIGN-0001's thread page (`/t/:owner/:repo/:number`) here,
  as a phase before the search page, and open results there.
- **c.** Straight to GitHub.

**Answer:** b (2026-12-15)

### 5. What writes to the index?

DESIGN-0001 has an `IndexBatch` Temporal workflow drain the outbox.
Changes Phase 8.

- **a.** A loop in `worker` that claims `index` rows directly. The outbox
  already gives batching, retries with backoff and collapsing of repeats,
  and indexing carries on when Temporal is down. Temporal runs only the
  full rebuild, which is long and needs to resume.
- **b.** The workflow as designed. Everything the worker does is then
  visible in Temporal, at the price of an extra hop and workflow history
  for each batch.

**Answer:** b (2026-12-15)

### 6. How does a rebuilt index go live?

Changes Phase 8.

- **a.** Postgres names the live index. Going live and queueing the
  changes made during the build is one transaction, it can be retried
  safely, and going back is a one-row change.
- **b.** Meilisearch's `swap-indexes`, as designed. It is atomic, but
  repeating the request swaps back, and Meilisearch's documentation warns
  against blind retries. Temporal retries activities, so this needs a
  guard, and changes made during the build need separate handling.

**Answer:** a (2026-12-15)

### 7. How is Meilisearch deployed?

DESIGN-0001 says it is external, like Postgres, Temporal and OpenBao.
docz's chart bundles one. Changes Phase 7.

- **a.** Both, as docz does: `bundled` or `external`, and `disabled` by
  default. Unlike Postgres, the index holds nothing that cannot be
  rebuilt, so the chart can own it.
- **b.** External only, as designed. The chart stays smaller, and every
  deployment has to bring and secure its own.
- **c.** Bundled only.

**Answer:** a (2026-12-15)

### 8. What happens to the index on upgrade or loss?

A newer Meilisearch does not simply open an older database. It has an
`--upgrade-db` flag, which its documentation says can fail and is not
atomic. Meilisearch releases about weekly. Changes Phases 7, 8 and 12.

- **a.** Keep the index on a volume named after Meilisearch's minor
  version. An upgrade starts on an empty volume, and lore rebuilds the
  index by itself. There is no upgrade step to fail. Search is empty for
  the few minutes a rebuild takes, and says so.
- **b.** One volume and `--upgrade-db`, with a rebuild as the fallback.
  Search usually stays up, and a failed upgrade needs a person.
- **c.** No volume at all: every restart rebuilds. The simplest, and
  every node drain costs a few minutes of search.

**Answer:** a (2026-12-15)

### 9. Which keys do the roles hold?

Meilisearch's master key can do everything, including managing keys.
Scoped keys limit actions and indexes. Changes Phase 7.

- **a.** `api` and `worker` read separate keys from separate settings. In
  bundled mode both default to the master key, as in docz, and the
  runbook shows how to create a search-only key for `api`. The simple
  case stays simple, and the strict one needs no code.
- **b.** Always scoped: a hook Job with the master key creates both keys
  and writes them to a Secret. Better separation from the start, but the
  chart then needs permission to write Secrets.
- **c.** The master key everywhere.

**Answer:** a (2026-12-15)

### 10. How does `path:` match?

Changes Phases 7 and 9.

- **a.** By directory or whole file: `path:charts/lore` finds everything
  below it and `path:go.mod` finds that file in any directory. Exact and
  fast, from a list built at indexing time. Words from paths are also
  found by plain text search.
- **b.** Full globs (`path:**/*_test.go`), resolved in Postgres before the
  search. More powerful, and a broad pattern can match thousands of pull
  requests, which all have to be passed to Meilisearch as a filter.
- **c.** Text only, with no exact path filter.

**Answer:** a (2026-12-15)

### 11. How is search opened?

boop has a command palette on `⌘K` that jumps to pages. Changes Phase 10.

- **a.** `⌘K` or `/` goes to the search page with the box focused. There
  is one place for results, facets and links, and lore has too few pages
  for a palette to help.
- **b.** A palette showing the first few hits as you type, with "see all"
  leading to the page. Quicker for a known pull request, and a second
  results view to build and test.

**Answer:** a (2026-12-15)

### 12. Who may read the status?

boop's status page is public. Changes Phase 11.

- **a.** Anyone who can reach the UI sees component states and ages, as in
  boop. Admins also see each installation and repository once signed in.
  Sign-in needs Postgres and OpenBao, so this is the only choice that
  still answers when one of them is what broke. Nothing public names or
  counts a repository.
- **b.** Anyone signed in sees the states, and admins the detail. Nothing
  is public, and the page is gone when sign-in is.
- **c.** Admins only.

**Answer:** a (2026-12-15)

### 13. How far does tracing reach?

Changes Phase 2.

- **a.** The three Go roles and the BFF, sampling everything unless told
  otherwise. lore's traffic is small, and a whole trace is what explains
  a slow page.
- **b.** The Go roles only. No new dependencies in the UI image, and a
  trace starts at the API.
- **c.** As **a**, sampling 10% by default.

**Answer:** a (2026-12-15)

### 14. What identifies a person in the logs?

Issue #12 suggests logging who made a request. Changes Phase 2.

- **a.** Their numeric GitHub id. Enough to follow one person's problem,
  and it is not a name at a glance.
- **b.** Nothing. The request id and trace id are enough, and
  `audit_log` already has who did what.
- **c.** Their login, which is the easiest to read and puts names in the
  log store.

**Answer:** a (2026-12-15)

### 15. Do bots show in results by default?

INV-0001 found that bots opened 40 per cent of the open pull requests.
Changes Phase 10.

- **a.** Yes, with the same All / People / Bots control as the inbox. A
  search that quietly hides matches is hard to trust.
- **b.** No: searches start on People, and the page says how many bot
  results are hidden.

**Answer:** a (2026-12-15)

<!--docz:file-changes:start-->
## File Changes

| File | Action | Description |
| ---- | ------ | ----------- |
| `internal/search/` | Create | Meilisearch client, settings, documents, filters |
| `internal/github/read/`, `internal/github/wire/` | Modify | The issue query and payloads |
| `internal/service/search.go`, `query.go`, `thread.go` | Create | Search, the query parser, and the thread page for a principal |
| `internal/service/status.go` | Create | The status, computed on a timer |
| `internal/store/migrations/` | Create | `outbox.traceparent`, `search_index`, the issue backfill cursor, grants for `api` |
| `internal/store/` | Modify | Issues as threads, index rows on apply, claiming by kind, thread, document and hit queries |
| `internal/workflows/`, `internal/activities/` | Modify | Issue sync, backfill and repair, `IndexBatch`, `ReindexAll`, the nightly check, trace context in hints |
| `internal/observability/` | Modify | Tracer provider, trace ids in logs, new metrics |
| `internal/ingest/`, `internal/dispatch/`, `internal/api/` | Modify | Issue events, delivery and request lines, spans, thread, search and status handlers |
| `internal/seal/` | Modify | Kubernetes login, one retry on a 403 |
| `internal/config/`, `examples/lore.hcl` | Modify | `search` block, `kubernetes` block |
| `cmd/lore/` | Modify | `admin reindex`, `admin verify-index`, wiring |
| `api/openapi.yaml` | Modify | `getThread`, `listEntries`, `search`, `getStatus`, `getSyncStatus`, `getMeta` |
| `ui/server/` | Modify | Tracing |
| `ui/web/src/views/thread.tsx`, `search.tsx`, `status.tsx` | Create | The three pages |
| `ui/web/src/components/`, `shell/`, `review/` | Modify | The shared row, the search trigger, a queue from results |
| `charts/lore/` | Modify | Meilisearch, tracing, `GrafanaDashboard`, the `api` ServiceAccount, per-door lists |
| `dev/`, `test/fakegithub/`, `test/e2e/`, `test/k3d/` | Modify | Issues, Meilisearch, OpenBao and a trace collector |
| `docs/adr/`, `docs/investigation/` | Create | The search ADR and the spike results |
| `docs/design/0001-…`, `docs/runbook/0001-…` | Modify | Amended as built |

<!--docz:file-changes:end-->

<!--docz:testing:start-->
## Testing Plan

End-to-end tests are preferred over mocks, as in IMPL-0001.

- [x] Table tests: the query parser (with a fuzz target), filter escaping,
      document building, settings
- [ ] Integration tests on real Postgres and Meilisearch: each kind of
      change reaching the index, a rebuild with writes during it, an
      outage, an emptied volume (all but the outage, which is Phase 8's
      drill: deferred - human required)
- [x] Issues through every path a pull request takes: webhook, sync,
      backfill, repair and rebuild
- [x] The index held to one built from empty, over generated events
- [x] The visibility harness over `getThread`, `listEntries`, `search`,
      `getStatus` and `getSyncStatus`, including totals and facets
- [x] Search results held to the same question asked in SQL
- [x] Traces: one delivery and one review, each as one trace, and no
      token or private name in any span or log line (in process; spans
      were read back from Tempo in the homelab on 2026-12-31)
- [ ] OpenBao login and the 403 retry against a fake, and against a real
      OpenBao in k3d (the fake; k3d is deferred - human required)
- [x] Chart: helm-unittest for every new value, with the defaults
      rendering what they rendered before
- [x] UI tests with Testing Library for the thread, search and status pages
- [ ] By hand: the three pages in a browser, light and dark. Playwright was
      dropped for now when IMPL-0001 was closed (deferred - human required)

<!--docz:testing:end-->

<!--docz:dependencies:start-->
## Dependencies

- **Meilisearch** 1.60 or later, Community Edition (MIT), and
  `github.com/meilisearch/meilisearch-go`.
- **OpenTelemetry**: the OTLP trace exporter and the HTTP and Postgres
  instrumentation for Go, and the trace SDK for the BFF. The Temporal
  instrumentation is already a dependency.
- **An OTLP endpoint** and, for the dashboard option, **grafana-operator**
  in the cluster. Both are optional.
- **OpenBao** with a Kubernetes auth role for the `api` ServiceAccount.
- **`@donaldgifford/design-system`** 0.6.0, which already has the search
  trigger and the status parts.
- **The GitHub App** as it is: it already reads issues and receives their
  events.
- **A second GitHub account** for Phase 12. IMPL-0001 deferred its own
  use of one to the stage that adds a second person or organisation.

<!--docz:dependencies:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md),
  [IMPL-0001](0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md),
  [INV-0001](../investigation/0001-github-behaviours-lore-rests-on-and-the-size-of-the-backlog.md),
  [RUNBOOK-0001](../runbook/0001-operate-lore.md)
- docz:
  [`internal/search`](https://github.com/donaldgifford/docz/tree/main/internal/search),
  [`internal/telemetry`](https://github.com/donaldgifford/docz/tree/main/internal/telemetry),
  [`charts/docz`](https://github.com/donaldgifford/docz/tree/main/charts/docz)
- boop:
  [`internal/api/status.go`](https://github.com/donaldgifford/boop/blob/main/internal/api/status.go)
- repo-guardian:
  [`internal/monitoring/emit`](https://github.com/donaldgifford/repo-guardian/tree/main/internal/monitoring/emit)
- Meilisearch:
  [known limitations](https://www.meilisearch.com/docs/resources/help/known_limitations),
  [updating](https://www.meilisearch.com/docs/resources/migration/updating),
  [swapping indexes](https://www.meilisearch.com/docs/reference/api/indexes/swap-indexes),
  [keys](https://www.meilisearch.com/docs/resources/self_hosting/security/master_api_keys)

<!--docz:references:end-->
