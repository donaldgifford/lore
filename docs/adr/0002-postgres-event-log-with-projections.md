---
id: ADR-0002
title: "Postgres event log with projections"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0002: Postgres event log with projections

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
  - [Projections only](#projections-only)
  - [A separate event store or queue](#a-separate-event-store-or-queue)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

Everything lore learns is appended to an `events` table in Postgres, and the tables the API reads are projections of it, updated in the same transaction. A projection can be rebuilt by replaying the log.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

lore keeps a record that has to survive schema changes, late and duplicate webhook deliveries, and features added after the data arrived (issues, search, sweeps). It also has to answer inbox queries in well under a second, which a raw log cannot.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

One Postgres database holds an append-only `events` table and projection tables.

- `AppendAndApply` inserts the event, updates the projections it affects and writes `outbox` rows in one transaction.
- Webhook events are keyed by delivery id and sync results by the observation that produced them, so a replay is a no-op. A sync that reads the state the last one read is recognised by a digest and appends nothing. (The first draft keyed sync results by `(node_id, updated_at)`. A check run changes a pull request without moving `updated_at`, so that key would have dropped real changes.)
- A projection row is replaced only by an observation that is not older: a later `updated_at`, or the same one observed later.
- `ingest` and `worker` write. The `api` database role reads projections and writes only the access, draft and audit tables.
- Migrations are goose, queries are sqlc.

### Supporting Data

boop runs the same shape (event store plus projections, goose, sqlc, pgx) in production in the homelab. The account to backfill holds about 3,900 threads (3,552 pull requests and 348 issues, measured 2026-12-12), far below where Postgres needs help.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- A new projection, such as issues, is built by replay with no re-fetch from GitHub
- Duplicate and out-of-order deliveries are handled in one place
- One system to back up and restore

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Every event is stored twice in effect, once raw and once projected
- Projection code has to stay replayable, which rules out reading the clock or the network while applying

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Payload retention is configurable, so the log's size is a setting

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Projections only

Smaller, and the tables are what the API reads anyway. Rejected because a mistake in a projection could then only be fixed by re-fetching from GitHub under the rate limit.

### A separate event store or queue

Kafka or NATS for the log with Postgres for reads. Rejected: a second system to run for a volume one Postgres table holds easily, and it loses the single transaction.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [boop DESIGN-0006](https://github.com/donaldgifford/boop/blob/main/docs/design/0006-event-store-api-and-management-ui.md)

<!--docz:references:end-->
