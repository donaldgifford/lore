---
id: ADR-0006
title: "Webhooks as hints, with a debounced sync as the truth"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0006: Webhooks as hints, with a debounced sync as the truth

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
  - [Webhooks only](#webhooks-only)
  - [Polling only](#polling-only)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

A webhook is appended and applied when its payload is complete in itself, and otherwise only signals that a thread changed. The thread's state comes from one debounced GraphQL query per thread.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

Much of what the inbox shows is a function of several events: review decision, check rollup, mergeability, the latest review per reviewer. Webhooks arrive late, twice, out of order or not at all, and computing that state from them means re-implementing GitHub's rules.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

`ingest` verifies, deduplicates and appends every delivery, and applies it directly when the payload is the whole truth (a comment, a review, a label, a review request).

For anything else it signals a `SyncThread` workflow keyed by repository and number. The workflow waits a debounce interval (5 seconds by default) so a burst becomes one query, then reads the thread's state in one GraphQL query and applies the result, keyed by the observation, and appends nothing when the state is the one it last applied (ADR-0002).

A repair workflow redelivers failed deliveries and re-syncs threads updated since its last successful run, so a missed webhook is corrected without anyone noticing.

### Supporting Data

boop uses the same split for its repository workflow. The account's open backlog is 668 pull requests, 268 of them from Dependabot and Renovate (measured 2026-12-12), which arrive in bursts that the debounce collapses.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- GitHub computes review decision and check rollup, and lore stores the answer
- An outage heals itself
- A burst of pushes and check updates costs one query

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- State can lag the event by the debounce interval plus the query
- GraphQL cost has to be budgeted per installation

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Webhook payloads are still stored, so nothing is lost by treating them as hints

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Webhooks only

No API cost. Rejected: derived state would be lore's guess, and a missed delivery would be wrong for ever.

### Polling only

No public endpoint. Rejected: either slow or expensive across hundreds of repositories.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [boop DESIGN-0003](https://github.com/donaldgifford/boop/blob/main/docs/design/0003-webhook-ingest-github-events-to-repoworkflow-signals.md)

<!--docz:references:end-->
