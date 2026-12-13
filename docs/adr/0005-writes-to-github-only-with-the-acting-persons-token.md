---
id: ADR-0005
title: "Writes to GitHub only with the acting person's token"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0005: Writes to GitHub only with the acting person's token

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
  - [Act as the App, recording who asked](#act-as-the-app-recording-who-asked)
  - [One client with a mode flag](#one-client-with-a-mode-flag)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

lore writes to GitHub only on behalf of a signed-in person, with that person's own token. The App's installation token is used for reading and is requested with read-only permissions. The two are separate Go types that cannot be converted.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

RFC-0001 Rule 2: an action carries the actor's identity. An approval made through lore has to count as that person's approval on GitHub and be refused when GitHub would refuse them. The App holds write permission only because a user token is the intersection of the App's permissions and the person's.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Two clients.

- `read.Client` is built from an installation token requested with `permissions` narrowed to read levels. It has no write methods.
- `act.Client` is built only from a `Principal` that came through sign-in. It holds the write methods and cannot be constructed from an installation token.
- Every action is written to `audit_log` before the call and completed after it.
- A review is submitted with `commit_id` set to the head the person was shown. If the head has moved, an approval is refused.
- GitHub is the authority on permission. A 403 is shown as GitHub's answer.
- `actions.enabled = false` in `lore.hcl` makes the whole service read only.

### Supporting Data

None yet beyond GitHub's documented behaviour. The Phase 1 spike that submits a review with a user token and checks its attribution is recorded in INV-0001.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- Branch protection, CODEOWNERS and required reviews keep meaning what they mean on GitHub
- A bug in lore cannot approve as a bot, because no code path has a token that could
- The audit log names a person for every write

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Nothing can be done for someone who is not signed in, so there is no background automation that writes
- Bulk actions spend the acting person's rate limit and meet secondary limits

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Agents in DESIGN-0003 get their own App and identity and never borrow a person's

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Act as the App, recording who asked

One token and no refresh handling. Rejected: reviews would be attributed to a bot, would not satisfy required reviews, and lore would become the place permissions are decided.

### One client with a mode flag

Less code. Rejected: a wrong flag is a runtime mistake, and two types make it a compile error.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md), Rule 2
- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md), Two clients

<!--docz:references:end-->
