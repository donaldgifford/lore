---
id: ADR-0007
title: "Temporal for sync, backfill and repair"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0007: Temporal for sync, backfill and repair

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Context](#context)
- [Decision](#decision)
  - [Supporting Data](#supporting-data)
- [Consequences](#consequences)
  - [Positive](#positive)
  - [Negative](#negative)
  - [Neutral](#neutral)
- [Alternatives Considered](#alternatives-considered)
  - [A Postgres job queue](#a-postgres-job-queue)
  - [In-process goroutines with a ticker](#in-process-goroutines-with-a-ticker)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

Per-thread sync, repository backfill, the repair loop and the per-installation rate budget run as Temporal workflows on the homelab's existing Temporal.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

These jobs are long, resumable and rate limited: a backfill pages through thousands of threads and has to survive a restart, sync has to debounce per thread, and all of them share one installation's rate limit with an order of priority.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Use Temporal, with the shapes boop already has.

- `SyncThread`, keyed `thread/<repo id>/<number>`, started with SignalWithStart, debouncing in the workflow.
- `BackfillRepo`, checkpointing its cursor so a restart resumes.
- `RepairWorkflow` per installation on a schedule.
- `InstallationWorkflow` holding the rate budget, serving live sync ahead of repair and repair ahead of backfill.
- Tokens never enter workflow history. Activities fetch them.

### Supporting Data

boop runs these patterns on the same Temporal. A Temporal dev server is one container in the local stack.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- Debounce, retries, checkpoints and schedules are the platform's, not hand-written
- Workflow history shows why a thread is stale
- The budget workflow is copied from boop

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Temporal is a hard dependency of `ingest` and `worker`
- Workflow code has determinism rules that ordinary Go does not

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- The `api` role does not depend on Temporal for reads

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### A Postgres job queue

One fewer system. Rejected: debounce per key, resumable cursors and a shared prioritised budget would all be written by hand.

### In-process goroutines with a ticker

Simplest. Rejected: a restart loses a backfill's place, and two replicas need a lock.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [boop](https://github.com/donaldgifford/boop)

<!--docz:references:end-->
