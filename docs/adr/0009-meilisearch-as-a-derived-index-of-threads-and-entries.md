---
id: ADR-0009
title: "Meilisearch as a derived index of threads and entries"
status: Proposed
author: Donald Gifford
created: 2026-12-15
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0009: Meilisearch as a derived index of threads and entries

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Context](#context)
- [Decision](#decision)
  - [Two documents](#two-documents)
  - [Keeping it current](#keeping-it-current)
  - [Going live](#going-live)
  - [Visibility](#visibility)
- [Consequences](#consequences)
  - [Positive](#positive)
  - [Negative](#negative)
  - [Neutral](#neutral)
- [Alternatives Considered](#alternatives-considered)
  - [One index, a document per thread](#one-index-a-document-per-thread)
  - [A loop in the worker instead of a workflow](#a-loop-in-the-worker-instead-of-a-workflow)
  - [Meilisearch's swap-indexes](#meilisearchs-swap-indexes)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

Search runs on Meilisearch, as an index derived from Postgres and never
written from a webhook. There are two indexes, `threads` and `entries`, and
each entry carries a copy of its thread's filterable fields. An `IndexBatch`
Temporal workflow keeps them current from the outbox, and a rebuilt pair
goes live by a one-row change in Postgres.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

lore needs one box that finds a pull request or an issue by its title,
body, labels, changed files or any comment on it, across every
organisation, limited to what the person may see (ADR-0004). Postgres is
the record (ADR-0002). DESIGN-0001 planned two indexes, but an entry there
had no state, label or path, so `is:open label:bug timeout` could not find
a comment, and one mixed list of thread and comment hits has no true total
and no stable pages. Meilisearch also does not open a database written by
an older minor version without an upgrade step that can fail, so the index
must be cheap to throw away. IMPL-0002 questions 2, 5 and 6 settled the
choices below.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

### Two documents

- `threads`: one document per pull request or issue, id
  `<repo_id>-<number>`, searchable in the order title, labels, paths,
  body.
- `entries`: one document per comment, review or review comment that has
  a body, id `<kind>-<id>`, searchable on the body. Each carries a copy of
  its thread's title, kind, state, labels, author, assignees, paths,
  review decision and checks, so every filter applies to comments too.
- Both carry `repo_id` and never a repository or owner name, the
  directories above each changed path as an exact filter, and a digest of
  their own content. The settings and both document shapes share one
  version number in the code.
- The page shows the two as two tabs, each with its own total, facets and
  pages, from one multi-search request.

### Keeping it current

- The store writes an `index` outbox row, keyed by thread, in the same
  transaction as any applied event that changes what a document is built
  from. Documents are always built from Postgres.
- The unit of work is a thread: indexing one reads it and all its entries
  in one snapshot and writes every document, so closing a pull request
  updates the copy on each of its comments.
- `ingest`'s dispatcher starts `IndexBatch` under one fixed workflow id
  while rows wait. An activity claims a batch, writes both indexes, waits
  for Meilisearch's tasks and only then completes the rows. One workflow
  id means one writer.
- A nightly `verify-index` compares every document's id and digest with
  Postgres, and queues what differs.

### Going live

- A `search_index` table in Postgres names the live pair and its version.
- `ReindexAll` builds a new pair from Postgres in resumable pages, then in
  one transaction makes it live and queues every thread with an event
  recorded since the build began. The old pair answers meanwhile, and is
  deleted an hour later.
- A rebuild starts by itself when there is no live pair, the live pair has
  an older version than the code, or Meilisearch no longer has it.

### Visibility

- `repo:` and `org:` become repository ids before the query is sent, and
  every search carries the person's `RepoSet` as a `repo_id IN [...]`
  filter. An empty set returns nothing without asking Meilisearch.
- Every hit is read again from Postgres with the `RepoSet`, and dropped if
  it is not there. A hit is only a pointer.
- Only the API holds a search key. Browsers and agents never reach
  Meilisearch.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!--docz:positive:start-->
### Positive

- Filters work on comments, and each tab has a true total and stable pages
- Losing or upgrading Meilisearch costs a rebuild, never data
- Renaming or transferring a repository needs no reindex
- A replayed or duplicated event writes the same documents
- Two checks stand between a hidden repository and a result

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Any change to a thread rewrites all its entries
- Search is empty, and says so, while the first build of a new pair runs
- Every batch adds workflow history in Temporal

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- With no `search` block, no `index` rows are written and no role needs
  Meilisearch
- Meilisearch being down costs search and nothing else

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### One index, a document per thread

Comments inside the thread's document make filters and totals simple.
Rejected: each comment rewrites the whole thread, words past position
65,535 of a thread are not searchable, and comments cannot rank on their
own.

### A loop in the worker instead of a workflow

The outbox already batches, retries and collapses. Rejected: everything
else the worker does is visible in Temporal, and indexing should be too.

### Meilisearch's swap-indexes

Atomic, but repeating the request swaps back, and Temporal retries
activities. Rejected for a Postgres row, which a retry cannot undo and
which queues the changes made during the build in the same transaction.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001 § Threads and search](../design/0001-lore-core-store-github-app-api-search-and-ui.md#threads-and-search)
- [IMPL-0002](../impl/0002-search-with-meilisearch-and-operability.md),
  questions 2, 5, 6, 7 and 8
- [ADR-0002](0002-postgres-event-log-with-projections.md),
  [ADR-0004](0004-visibility-as-a-cached-per-person-repository-set.md),
  [ADR-0007](0007-temporal-for-sync-backfill-and-repair.md)
- [docz `internal/search`](https://github.com/donaldgifford/docz/tree/main/internal/search)

<!--docz:references:end-->
