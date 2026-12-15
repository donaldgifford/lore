---
id: INV-0002
title: "Search index spikes: filter size, tokens, copying and trace context"
status: Concluded
author: Donald Gifford
created: 2026-12-15
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0002: Search index spikes: filter size, tokens, copying and trace context

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [1. Filter size](#1-filter-size)
  - [2. Tokens](#2-tokens)
  - [3. The cost of copying](#3-the-cost-of-copying)
  - [4. Trace context through Temporal](#4-trace-context-through-temporal)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Do the four things the search index design rests on hold against real
Meilisearch and Temporal: a `repo_id IN [...]` filter as large as a
person's repository set, Meilisearch's tokenizer on titles and paths, the
cost of copying a thread's fields onto every entry, and a trace context
carried from a webhook to a debounced `SyncThread`?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

The filter stays fast to a few thousand ids, the default tokenizer needs
tuning for module paths and versions, copying is cheap except for pull
requests with thousands of files, and the Temporal OpenTelemetry
interceptor carries the first hint's trace but not later ones.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

**Triggered by:** [IMPL-0002](../impl/0002-search-with-meilisearch-and-operability.md)
Phase 1, DESIGN-0001 OQ4, and
[ADR-0009](../adr/0009-meilisearch-as-a-derived-index-of-threads-and-entries.md).

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

Throwaway scripts, not kept, against a local Meilisearch and a Temporal
dev server.

1. Filter: 200,000 thread documents across 25,000 repository ids. Search
   two words with `repo_id IN [...]` of 200, 1,000, 5,000 and 20,000
   random ids, `AND state = open`, with facets on `repo_id` and `state`.
   Median of seven runs.
2. Tokens: the titles of the last 1,000 pull requests of the
   `donaldgifford` account and the 413 paths of this repository, plus
   three planted titles. Search each probe with the default settings and
   with `/` as a separator, `.` and `-` as non-separators and typos off on
   paths.
3. Copying: entries carrying a copy of a thread with 346 (the largest pull
   request in lore), 1,000 and 3,000 changed paths and their directories,
   for 10, 100 and 500 entries of 150 words. Time adding the batch and
   waiting for the task, best of three.
4. Trace: a delivery span per hint, three hints into one workflow by
   `SignalWithStartWorkflow` with the `contrib/opentelemetry` interceptor
   on client and worker, a two-second debounce, then one activity. Replay
   the recorded history with the interceptor installed.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| Meilisearch | v1.60.1, Docker, default settings otherwise |
| Temporal | CLI dev server (`temporal server start-dev`) |
| Go SDK | `go.temporal.io/sdk` v1.49.0, `contrib/opentelemetry` v0.8.1 |
| Machine | The developer laptop, nothing else running |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### 1. Filter size

| Ids in the filter | Filter bytes | Wall time (median) | Meilisearch's own time |
| ----------------- | ------------ | ------------------ | ---------------------- |
| 200 | 1,136 | 4.1 ms | 2 ms |
| 1,000 | 5,582 | 7.6 ms | 5 ms |
| 5,000 | 27,793 | 16.6 ms | 10 ms |
| 20,000 | 111,119 | 52.7 ms | 33 ms |

Time grows linearly with the filter and stays well inside the 200 ms
target of Phase 12 at 20,000 ids. The fallback by owner is not needed
below 20,000.

### 2. Tokens

| Probe | Default: hits, first hit | Tuned: hits, first hit |
| ----- | ------------------------ | ---------------------- |
| `go-jose/v4` | 282, the go-jose bump | 7, the go-jose bump |
| `v1.2.3` | 34, `Release v1.2.3` | 1, `Release v1.2.3` |
| `charts/lore/values.yaml` | 71, that file | 71, that file, then `.helmignore` |
| `OIDC`, `oidc` | 8, includes `temporal-oidc` | 7, loses `temporal-oidc` |
| `internal/store` | 164, files under it | 164, files under it |
| `values.yaml` | 6, includes `ci-values.yaml` | 2, loses `ci-values.yaml` |

The default tokenizer puts the right document first for every probe. The
tuned one is more precise for versions and module paths, but loses words
inside hyphenated names and ranks paths worse. Case does not matter.
`path:` is an exact filter (question 10), so precision on paths comes
from the filter, not the tokenizer.

### 3. The cost of copying

| Paths | Entries | Payload | Per entry | Indexed in |
| ----- | ------- | ------- | --------- | ---------- |
| 346 | 10 | 0.14 MB | 14 KB | 0.06 s |
| 1,000 | 100 | 3.5 MB | 35 KB | 0.45 s |
| 3,000 | 500 | 45 MB | 90 KB | 1.9 s |

Real threads are at the small end: in lore the largest pull request has
346 files and the busiest has 9 entries. A pull request with GitHub's
maximum of 3,000 files and 500 comments is 45 MB per change, which would
dominate a batch.

### 4. Trace context through Temporal

- Three deliveries with three traces hinted one workflow. The activity
  ran in the trace of the first, the one that started the workflow,
  through the interceptor's workflow header.
- The later hints' traces reach the workflow only as signal headers and
  do not reach the activity. They are lost unless the hint carries them.
- Replaying the history with the interceptor installed succeeded: the
  interceptor does not make the workflow nondeterministic.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** Yes, with three changes to the plan.

- The `repo_id IN [...]` filter is enough up to at least 20,000 ids.
- The default tokenizer is kept, with typos off on paths.
- Entries copy at most 300 paths. The thread's own document keeps all of
  them.
- The interceptor carries one trace. The others need the hint to carry
  its `traceparent`, as Phase 2 already plans.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- DESIGN-0001 OQ4: answered. Use the filter alone, and revisit only for a
  person with more than 20,000 repositories.
- Phase 7 settings: default separators and dictionary,
  `typoTolerance.disableOnAttributes` of `paths` and `dirs`, and the
  default minimum word sizes for typos.
- Phase 7 documents: an entry's copy holds the first 300 of its thread's
  paths in path order, and all of its directories. Left out: on the
  Comments tab, `path:` naming a file, not a directory, beyond the first
  300 of a pull request with more than 300 files. Text search on those
  paths still finds the thread.
- Phase 2: put `Traceparent` in `workflows.Hint`. The activity continues
  the first hint's trace, and links the others. The dispatcher starts its
  span from the `outbox.traceparent` it claims.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [IMPL-0002](../impl/0002-search-with-meilisearch-and-operability.md)
- [ADR-0009](../adr/0009-meilisearch-as-a-derived-index-of-threads-and-entries.md)
- [DESIGN-0001 open questions](../design/0001-lore-core-store-github-app-api-search-and-ui.md#open-questions)
- [Meilisearch known limitations](https://www.meilisearch.com/docs/resources/help/known_limitations)

<!--docz:references:end-->
