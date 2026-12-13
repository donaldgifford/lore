---
id: ADR-0003
title: "Sign in by authorising the GitHub App"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0003: Sign in by authorising the GitHub App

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
  - [The existing OIDC provider](#the-existing-oidc-provider)
  - [A classic OAuth App](#a-classic-oauth-app)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

A person signs in to lore by authorising the lore GitHub App. lore keeps the resulting user access token and refresh token, encrypted, and uses them for that person's visibility and actions. There is no separate identity provider.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

RFC-0001's two rules both need a GitHub identity: lore shows a person only what GitHub would, and an action carries the actor's identity. An OIDC provider says who someone is but not what GitHub lets them see or do, and mapping one identity to the other is a table that can be wrong.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Sign-in is the GitHub App's user authorisation flow.

- The BFF runs the web flow with `state` and PKCE. The API exchanges the code.
- User tokens expire (8 hours) and are refreshed under a row lock with the refresh token (about 6 months).
- Tokens are encrypted at rest behind a `Sealer`: OpenBao transit in every deployment, a mounted key for local development.
- The browser holds a sealed session cookie and never a GitHub token.
- A revoked authorisation, a 401 on a user token or an expired refresh token deletes that person's tokens and sessions.
- An allow-list in `lore.hcl` decides who may sign in, checked before a token is stored.

### Supporting Data

Checked against the real App on 2026-12-12: the exchange returned an access token expiring in 28,800 s and a refresh token expiring in 15,724,800 s, and the token acted as the authorising user. See INV-0001.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- Identity, visibility and the right to act come from one grant that GitHub enforces
- A user token is the intersection of the App's permissions and the person's, so lore cannot exceed either
- Revoking the App on GitHub signs the person out

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- lore stores long-lived refresh tokens, which makes the token store the most sensitive thing it holds
- Sign-in depends on GitHub being reachable
- A work deployment behind SAML needs each person's authorisation to be SSO-approved

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- OpenBao is a dependency from the first deployment

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### The existing OIDC provider

One sign-in across the homelab. Rejected because it yields no GitHub token, so visibility and actions would need a second grant or a service identity, which breaks both rules.

### A classic OAuth App

Simpler tokens that do not expire. Rejected: scopes are coarse (`repo` is everything), tokens are not limited to where the App is installed, and they do not expire.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md)
- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)

<!--docz:references:end-->
