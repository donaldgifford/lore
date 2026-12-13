---
id: ADR-0001
title: "OpenAPI 3.1 for the lore API"
status: Accepted
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0001: OpenAPI 3.1 for the lore API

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
  - [ConnectRPC](#connectrpc)
  - [GraphQL](#graphql)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

The lore API is described by one OpenAPI 3.1 document, `api/openapi.yaml`. The Go server is generated with `oapi-codegen` and the UI's client types with `openapi-typescript`, called through `openapi-fetch`. ConnectRPC, which DESIGN-0001 leaned to, is not used.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

DESIGN-0001 named the transport as the first decision to record, before any handler exists, and leaned to ConnectRPC for one schema across Go and TypeScript and for streaming. The MVP in IMPL-0001 has no streaming method: the only one in the design is `WatchSweep`, and sweeps are outside it. boop, docz-api and repo-guardian already serve OpenAPI through a Bun and Hono BFF, with a proxy, a `check-api` drift script and test helpers that carry over unchanged.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Use OpenAPI 3.1.

- `api/openapi.yaml` is the source of truth, written by hand.
- `oapi-codegen` generates the strict server interface and types into `internal/api`.
- `openapi-typescript` generates the UI's types, used through `openapi-fetch`.
- Generated code is committed, and CI fails when it drifts from the document.
- Errors use one problem shape with a stable `code`, so the UI never matches on message text.
- The visibility harness enumerates operations from the document, so an operation cannot exist without being tested.

### Supporting Data

Decided on 2026-12-11 as the answer to IMPL-0001 open question 2 (option b). Three existing services use this stack with the same BFF.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- The BFF proxy, drift check and API test helpers are copied from boop instead of written
- Plain HTTP and JSON: `curl` and the browser's network tab are enough to debug
- One document lists every operation, which the visibility harness depends on

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- No streaming. A long-running operation has to be polled, or served by server-sent events added by hand
- Two generators and two pins to keep current, where ConnectRPC has one toolchain
- The MCP surface in DESIGN-0003 gets no transport reuse and calls the service layer directly

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Handlers stay thin over `internal/service`, so a second transport can be added later without moving logic

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### ConnectRPC

One schema, generated clients on both sides and streaming built in. Rejected for now because nothing in the MVP streams and it would mean a second BFF pattern beside the three services that share one. It comes back if sweeps need server-pushed progress that polling or server-sent events serve badly.

### GraphQL

Fits a UI that reads nested data, but every resolver would need the visibility check, and one enforced place is the point of ADR-0004.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [IMPL-0001](../impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md), open question 2
- [boop DESIGN-0006](https://github.com/donaldgifford/boop/blob/main/docs/design/0006-event-store-api-and-management-ui.md)

<!--docz:references:end-->
