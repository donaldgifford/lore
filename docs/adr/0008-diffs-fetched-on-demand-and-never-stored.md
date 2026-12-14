---
id: ADR-0008
title: "Diffs fetched on demand and never stored"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0008: Diffs fetched on demand and never stored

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
  - [Store diffs in Postgres](#store-diffs-in-postgres)
  - [Store diffs in object storage](#store-diffs-in-object-storage)
  - [Fetch with the installation token](#fetch-with-the-installation-token)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

lore does not store diff text. A diff is fetched from GitHub when a person opens a pull request, with that person's own token, and cached in memory for a few minutes.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

Diffs are the largest and most sensitive part of a pull request and change with every push. Storing them would multiply the size of the store and put source code at rest in lore's database. The review screen needs them fast, for one pull request at a time.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

`GetDiff` checks `AllowedRepos`, then requests the pull request with the diff media type using the person's token.

- The result is cached in memory in `api`, keyed by `(repo_id, base_sha, head_sha)`, for a few minutes. Nothing is written to Postgres or disk.
- The access check runs on every request, before the cache is consulted.
- When GitHub refuses the diff for size, lore falls back to the pull request files endpoint and marks the result partial.
- The store keeps only file paths and line counts (`pull_files`).
- The UI prefetches the next item in a review queue.

### Supporting Data

The mockup renders real patches from six public pull requests with `@pierre/diffs`, from one unified patch per pull request.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- No source code at rest in lore
- The store stays small
- GitHub enforces access to the code itself, on every fetch

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- The review screen depends on GitHub being reachable and on the person's rate limit
- Search cannot cover diff content, only changed paths
- A cold open costs a round trip to GitHub

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Review comments and their diff hunks are stored, since they arrive in webhook payloads

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Store diffs in Postgres

Fast and searchable. Rejected for size and for holding source at rest.

### Store diffs in object storage

Keeps Postgres small. Rejected: still source at rest, with a second access model to get right.

### Fetch with the installation token

One shared cache entry and no user rate limit. Rejected: the access decision would be lore's and not GitHub's.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [Diffs, from Pierre](https://diffs.com/docs)

<!--docz:references:end-->
