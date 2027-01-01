# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project adheres to [Semantic Versioning](https://semver.org/).
## [unreleased]

### Documentation

- *(impl)* Close IMPL-0002 with the rollout's results
- *(inv)* Ask whether lore can serve MCP search on mcpkit
- *(inv)* Conclude INV-0004, lore's MCP endpoint on mcpkit
- *(adr)* Propose ADR-0010 on OIDC sign-in and the actor on GitHub

### Miscellaneous Tasks

- *(claude)* Ignore .mcp.json and copy it into new worktrees

## [0.5.2] - 2026-12-31

### Bug Fixes

- *(review)* Show the reader's own review after approving

### Documentation

- *(impl)* Close IMPL-0001 with what is dropped and deferred
- *(inv)* Add INV-0003 on the lost approval and merging from lore

## [0.5.1] - 2026-12-20

### Bug Fixes

- *(metrics)* Keep the outbox depth and index rebuild gauges reporting

## [0.5.0] - 2026-12-20

### Features

- *(actions)* Let the review footer link to the pull request in lore

### Documentation

- *(adr)* Accept ADR-0009

## [0.4.0] - 2026-12-16

### Features

- *(ingest)* Log one line for every delivery
- *(worker)* Log the delivery a sync answers
- *(api)* Log response size and the signed-in user's id
- *(observability)* Export traces over OTLP when configured
- *(observability)* Log the first failed trace export and count them
- *(observability)* Write trace and span ids on log lines
- *(observability)* Trace the servers, Postgres, GitHub, OpenBao and Temporal
- *(store)* Carry a delivery's trace through the outbox to the sync
- *(ui)* Trace the BFF and hand the API its span
- *(chart)* Tracing values for the roles and the UI
- *(visibility)* Count lookups and refreshes, and time the refresh
- *(service)* Count actions by outcome, and secondary rate limit pauses
- *(tokens)* Count refreshes by result, the loser of a race included
- *(chart)* A People row on the dashboard
- *(chart)* Alert on failing token and visibility refreshes
- *(chart)* Ship the dashboard to grafana-operator
- *(seal)* Log in to OpenBao with the pod's ServiceAccount token
- *(seal)* Renew the OpenBao token and retry once after a 403
- *(config)* Log in to OpenBao through a kubernetes block in transit
- *(observability)* Count OpenBao logins by outcome
- *(chart)* Give the api role its own ServiceAccount
- *(chart)* Project a ServiceAccount token for OpenBao into api
- *(chart)* A list of peers for each way into the release
- *(store)* A thread carries its kind, and an issue has no pull row
- *(read)* Read an issue with one GraphQL query
- *(sync)* Read an issue or a pull request by the thread's kind
- *(ingest)* Apply issues events and comments on issues
- *(ingest)* A deleted or transferred issue leaves the store
- *(backfill)* An issue pass with a cursor of its own
- *(repair)* Find issues as well as pull requests
- *(api)* GetThread and listEntries, the thread page's reads
- *(ui)* The thread page, at /t/:owner/:repo/:number
- *(config)* An optional search block
- *(search)* The Meilisearch client, from docz
- *(search)* The threads document
- *(search)* The entries document
- *(search)* A digest on every document
- *(search)* Dirs, the directories above each changed file
- *(search)* The settings of the threads and entries indexes
- *(search)* One version for the settings and the documents
- *(chart)* Search.mode, and a bundled Meilisearch
- *(chart)* Size the bundled Meilisearch by its pod
- *(chart)* The bundled Meilisearch's policy and scrape
- *(worker)* Create the search indexes at start
- *(store)* Index outbox rows, written with the events that cause them
- *(index)* A thread is the unit of index work
- *(store)* Search_index, the pair searches answer from
- *(observability)* Lore_outbox_depth by kind, and the index metrics
- *(index)* IndexBatch, the one writer of the search index
- *(index)* ReindexAll, and the replaced pair deleted an hour on
- *(worker)* Rebuild the search index by itself when it needs one
- *(admin)* Lore admin reindex and verify-index, and the nightly check
- *(chart)* A search index row on the dashboard, and its alerts
- *(service)* Read a search query: prefixes, phrases and refs
- *(search)* GET /search, inside the person's repositories
- *(ui)* The search page
- *(status)* GetStatus and getSyncStatus
- *(ui)* The status page

### Bug Fixes

- *(api)* Keep the route pattern on the request line
- *(ui)* Keep a search's query out of the BFF's error log
- *(ingest)* Strip line breaks from every client value in delivery logs
- *(ingest)* Strip line breaks from errors in delivery logs

### Refactor

- *(observability)* One set of log and span field names
- *(status)* Keep Temporal's status out of dispatch

### Documentation

- *(impl)* Plan search with Meilisearch and the operability issues
- *(adr)* Record Meilisearch as a derived index of threads and entries
- *(design)* Amend DESIGN-0001 search to match ADR-0009
- *(investigation)* Record the search index spikes
- *(impl)* Note ADR-0009 acceptance is left to a person
- *(runbook)* Follow one delivery or one request through logs and traces
- *(impl)* Record how Phase 2's criteria were met
- Phase 3's metrics in DESIGN-0001, the package doc and IMPL-0002
- *(runbook)* Log in to OpenBao as the api role
- Issues as built, and the Phase 4 and 5 criteria
- The thread page as built, and the Phase 6 criteria
- Search as built, and the Phase 7 criteria
- Phase 8, the index kept in step with the store
- Phase 9, search inside the person's repositories
- Phase 10, the search page
- Phase 11, the status page
- Phase 12, what a rollout needs

### Testing

- *(e2e)* Hold spans to the secret check, and both to no private name
- *(e2e)* One webhook delivery is one trace
- *(observability)* Hold every lore series to an allowlist of labels
- *(seal)* One fake OpenBao for login and transit together
- *(k3d)* Seal with a real OpenBao the api role logs in to
- *(store)* No issue reaches the inbox, the listing or the review screen
- *(fakegithub)* Issues events and comments on issues as GitHub sends them
- *(e2e)* An issue's life from opened to deleted, and a rebuild
- *(search)* The client against a real Meilisearch
- *(index)* The index the changes build equals one built from empty
- *(index)* The index follows the store, against Meilisearch
- *(e2e)* Search follows GitHub, and a rebuild at INV-0001's scale

### Miscellaneous Tasks

- *(dev)* Meilisearch in the local stack, at the tests' pin

## [0.3.0] - 2026-12-15

### Features

- *(inbox)* Filter by people or bots, and by repository

### Testing

- *(api)* Wrap a long line
- *(api)* Wrap a long condition

## [0.2.0] - 2026-12-15

### Features

- *(ui)* Render descriptions and review comments as sanitised markdown

## [0.1.1] - 2026-12-15

### Bug Fixes

- *(chart)* Default image tags to the appVersion without its leading v
- *(worker)* Take the build id from the version stamped into the binary
- *(activities)* Heartbeat in the background while redelivering

### Refactor

- *(activities)* Name the keep-alive's stop function

## [0.1.0] - 2026-12-14

### Features

- *(ui)* Scaffold the Bun BFF and React SPA on the design system
- *(ui)* Add the inbox and review mockup over fixture data
- *(config)* Load and validate lore.hcl
- *(observability)* Structured logs, metrics and health
- *(github)* App and token clients with rate limits and error classes
- *(temporal)* Client config, dial and worker options
- *(api)* OpenAPI contract, generated server and problem details
- *(store)* Event log, projections, outbox and sync state in Postgres
- *(github)* Read-only installation client and payload shapes
- *(ingest)* Verify, translate and record webhook deliveries
- *(workflows)* Rate budget, SyncThread, scope, backfill and repair
- *(activities)* Sync, reconcile, backfill, repair and maintenance
- *(dispatch)* Hand outbox work to Temporal
- *(worker)* Register workflows and keep the schedules
- *(cmd)* Api, ingest, worker, migrate and config validate roles
- *(seal)* Seal tokens with OpenBao transit or a local key
- *(github)* User authorisation flow and user-token client
- *(store)* Accounts, sessions and what a delivery does to access
- *(tokens)* Sealed user tokens, refreshed under a row lock
- *(visibility)* The cached set of repositories a person may see
- *(auth)* Principal, sign-in gate and sessions
- *(api)* Session operations, GetMe and the session middleware
- *(ingest)* Revoke and mark access stale from webhooks
- *(worker)* Delete expired sessions in maintenance
- *(ui)* BFF sign-in, sealed session cookie and the /api proxy
- *(ui)* Session gate, account menu, sign out and the signed-out page
- *(store)* One query per inbox view, restricted to the visible set
- *(auth)* A principal says which GitHub user it is, if any
- *(service)* The inbox, with a reason for every row
- *(api)* GetInbox and listView
- *(ui)* The inbox and the sidebar counts from the API
- *(github)* Read a pull request's diff and files as the person
- *(store)* The pull header, review comments, drafts and viewed files
- *(service)* The review screen's reads, with diffs cached in memory
- *(api)* GetPull, getDiff, listReviewComments, getDraft, saveDraft, setViewed
- *(ui)* The review screen over the API
- *(github)* Act.Client, the only way to write as a person
- *(store)* The audit log, written before an action and completed after
- *(config)* The actions block, with the switch and the review footer
- *(worker)* A hint that a person acted is read at once, as an action event
- *(service)* Send a review or a comment as the person, audited
- *(api)* SubmitReview and comment
- *(ui)* Send the review from the review screen
- *(chart)* One Deployment per role, the UI, lore.hcl and the migrate hook
- *(chart)* An Ingress or route for the UI and the webhook path only
- *(chart)* Alerts and a Grafana dashboard for lore's own metrics
- *(cmd)* Lore admin rebuild, resync and revoke

### Bug Fixes

- *(config)* Keep path segments out of transit key names

### Refactor

- *(seal)* Satisfy lint in seal, github/user and the fake

### Documentation

- Add RFC-0001 and the three design documents
- Add IMPL-0001 for the lore core MVP
- *(adr)* Record OpenAPI 3.1 for the lore API (ADR-0001)
- *(adr)* Record the decisions DESIGN-0001 rests on (ADR-0002 to ADR-0008)
- *(inv)* Record the GitHub behaviours lore rests on (INV-0001)
- Amend DESIGN-0001 and check off IMPL-0001 phases 2 to 4
- *(test)* Describe the test tree
- Sign-in, sessions and visibility as built (IMPL-0001 phase 5)
- The inbox as built (IMPL-0001 phase 6)
- The review screen as built (IMPL-0001 phase 7)
- Review actions as built (IMPL-0001 phase 8)
- *(runbook)* Operate lore: rotate keys, resync, rebuild, revoke
- *(design)* DESIGN-0001 as built, and IMPL-0001 in progress
- Handoff notes for finishing IMPL-0001 in the homelab

### Testing

- *(fakegithub)* An in-process GitHub for end-to-end tests
- *(e2e)* Install, duplicates, bursts and outage repair against the fake
- *(e2e)* Sign-in, refresh, revocation and the visibility harness
- *(e2e)* Needs-review parity with GitHub and the inbox through the leak harness
- *(e2e)* The review operations, and their probes in the leak harness
- *(fakegithub)* Take a person's review and comment
- *(e2e)* Review actions against the fake GitHub
- *(k3d)* The chart end to end in a cluster, with the fake GitHub as a pod

### Miscellaneous Tasks

- Scaffold the lore service, chart and release train
- Pin the toolchain and add the generate, lint and dev recipes
- *(dev)* Run the BFF against the local API with just dev-ui
- *(ui)* Keep the diff library out of the entry script
- *(release)* Publish lore-ui beside the service image
- *(deps)* Go 1.26.12 and golang.org/x/net 0.64.0
- *(license)* Ignore nexus-proto-annotations, which ships no LICENSE file
- *(changelog)* Install only git-cliff in the changelog jobs

