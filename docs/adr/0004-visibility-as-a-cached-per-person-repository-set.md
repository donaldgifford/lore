---
id: ADR-0004
title: "Visibility as a cached per-person repository set"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0004: Visibility as a cached per-person repository set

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
  - [Check GitHub on every request](#check-github-on-every-request)
  - [Derive access from stored teams and collaborators](#derive-access-from-stored-teams-and-collaborators)
  - [Postgres row-level security](#postgres-row-level-security)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

What a person may see is the set of repositories GitHub lists for their own token, intersected with the repositories in scope. lore caches that set per person and applies it as one required filter on every read.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

RFC-0001 Rule 1: a person sees in lore only what GitHub would show them. lore's store holds every in-scope repository, so each read must be narrowed to the reader. Asking GitHub per request is too slow, and re-implementing GitHub's permission model from teams and collaborators would be wrong in ways that leak.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

`AllowedRepos(person)` is computed from `GET /user/installations` and `GET /user/installations/{id}/repositories` with the person's token, keeping each repository's `permissions`.

- The result is cached in `user_repo_access` for `visibility.max_age` (10 minutes by default), refreshed in the background past half of that.
- `member`, `membership`, `team`, `team_add`, `repository` and `installation_repositories` events mark affected entries stale.
- Any signed-in person also sees in-scope public repositories. Private ones need to be in their set.
- One middleware resolves a `Principal`. Every store query that returns thread data takes the allowed set as a required argument, and there is no variant without it.
- Something outside the set answers not found, identical to something that does not exist.
- A harness calls every API operation as a person without access to a seeded private repository and fails the build on any trace of it.

### Supporting Data

Measured on 2026-12-12 for an account with 216 repositories (128 public, 88 private): 4 requests and about 3 seconds for a full refresh, with every repository's `permissions` returned. See INV-0001.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- GitHub decides who sees what, and lore only caches the answer
- One filter, in one place, tested as a property over the whole API
- A refresh costs a handful of requests against the person's own rate limit, not the installation's

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Access removed on GitHub can remain visible in lore for up to the cache age if the invalidating event is missed
- A person's first request after sign-in waits on the refresh
- Very large accounts page through thousands of repositories per refresh

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- The public-repository rule is lore's, not the endpoint's, and is the one place lore widens what the endpoint returns

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Check GitHub on every request

Always current. Rejected: an inbox across hundreds of repositories would cost hundreds of calls per page.

### Derive access from stored teams and collaborators

No calls at read time. Rejected: it re-implements GitHub's permission model, including outside collaborators, base permissions and SAML, and each gap is a leak.

### Postgres row-level security

Enforcement in the database. Kept as a later hardening step. It still needs the same set, so it does not replace this decision.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md), Rule 1
- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [INV-0001](../investigation/0001-github-behaviours-lore-rests-on-and-the-size-of-the-backlog.md)

<!--docz:references:end-->
