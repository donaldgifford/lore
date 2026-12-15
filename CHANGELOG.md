# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project adheres to [Semantic Versioning](https://semver.org/).
## [unreleased]

### Documentation

- *(impl)* Plan search with Meilisearch and the operability issues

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

