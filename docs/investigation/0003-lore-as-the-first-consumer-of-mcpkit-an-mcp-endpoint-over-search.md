---
id: INV-0003
title: "lore as the first consumer of mcpkit: an MCP endpoint over search"
status: Open
author: Donald Gifford
created: 2026-12-31
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0003: lore as the first consumer of mcpkit: an MCP endpoint over search

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [What mcpkit already says about lore](#what-mcpkit-already-says-about-lore)
  - [What does not line up yet](#what-does-not-line-up-yet)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Can lore's `api` role serve a read-only MCP endpoint built on
[`donaldgifford/mcpkit`](https://github.com/donaldgifford/mcpkit) v0.1.0,
with search as its first tool, so that a person's agent finds exactly
what that person finds on the search page, and nothing else?

lore would be mcpkit's first consumer outside its own examples, so the
question has two halves, and each wants a concrete answer:

1. **What does lore have to add?** The route, the credential check, the
   mapping from a verified caller to a lore person, the chart's door for
   a client that is not the UI.
2. **What does mcpkit have to change first?** Anything lore needs for
   stage 1 of DESIGN-0003's rollout ("read only, for a person") that
   v0.1.0 cannot do, as an issue on mcpkit and not as a workaround here.

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Yes for search and the other reads, with no change to mcpkit, and with
one decision in lore that is not mcpkit's to make.

- The tools fit. mcpkit registers typed read tools over a host's own
  functions, and lore's search is already one function that takes the
  person and applies their visibility itself (`service.Search`). mcpkit's
  authorizer is not told which repository a call is about, and for lore
  that is no gap: the service layer never trusted its caller to filter.
- The generator probably fits too. lore's contract is OpenAPI 3.1 and
  `search`, `getThread` and `listEntries` are GET operations with query
  parameters and a JSON answer, which is the shape `mcpkit generate`
  accepts. Whether the generated `Service` interface is worth its
  mapping to the types oapi-codegen already writes is what the trial
  decides.
- The credential is the open part. mcpkit verifies an OAuth access token
  issued for the resource. lore signs people in with GitHub and its API
  takes a session id from the BFF: there is no authorisation server an
  MCP client can use. Either the homelab gets one that can say which
  GitHub user a token is for (DESIGN-0003's plan), or lore gives
  mcpkit its own `Verifier` over a token lore issues. This investigation
  should end with one of those chosen.
- Writes, proposals and service agents are out. mcpkit v0.1.0 accepts no
  effect but a read, which is also all that stage 1 asks for.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

**Triggered by:** [DESIGN-0003](../design/0003-mcp-gateway-agent-identity-policy-and-tools.md) and mcpkit's first release, v0.1.0, on 2026-12-31.

DESIGN-0003 puts an MCP endpoint on the `api` role and was written
before there was anything to build it with. Two things have changed:

- **Search exists.** IMPL-0002 built it: the `search` operation, the
  thread page's `getThread` and `listEntries`, and a visibility harness
  that holds all three to what the caller may see, in hits, totals and
  facets. DESIGN-0003's first rollout stage is "connect Claude Code and
  use lore search from it".
- **mcpkit exists.** It is the runtime DESIGN-0003 would otherwise have
  written by hand over the official Go SDK: the protected route, the
  resource metadata, the Bearer challenge, a catalog per kind of caller,
  an audit event per call, and limits. It already carries a fixture
  shaped like lore (`examples/lore`), built from DESIGN-0003, and its
  own INV-0006 lists what lore needs that it lacks.

mcpkit says of itself that nothing has been verified against a
production identity provider, a real MCP client or a cluster. lore in
the homelab would be the first of all three, which is the other reason
to do this as an investigation before a plan.

What DESIGN-0003 says that is now out of date, and that this
investigation should correct when it concludes: the binary is `lore`,
not `lored`; the API is OpenAPI, not protobuf (its OQ6 on generating
handlers asks about the wrong generator); and "handled with the official
Go SDK" becomes "with mcpkit, which is built on it".

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

Each step is a throwaway branch or a scratch directory. Nothing is
merged from this investigation but this document.

1. **Add the module.** `go get github.com/donaldgifford/mcpkit@v0.1.0`
   and `go get -tool .../cmd/mcpkit` in a scratch branch. Record what it
   adds to `go.mod` and to the `lore` binary's size, and that
   `just lint` and `govulncheck` stay clean.
2. **Run the generator on lore's contract.** A binding file naming
   `api/openapi.yaml` and selecting `search`, `getThread` and
   `listEntries`; `mcpkit validate`, then `generate`. Record every
   diagnostic. Compare the generated `Service` interface with
   `internal/api/gen`: how many lines of mapping, and whether the tool
   inputs it derives (the search syntax lives in one long description)
   read well to a model.
3. **Write `lore_search` by hand as well**, over `service.Search`, as
   `examples/lore` does. Decide between 2 and 3 for the first tools, and
   answer DESIGN-0003's OQ6 with the reason.
4. **The credential.** Try both, against the fake and with mcpkit's
   `mcptest` issuer:
   - the built-in `resource.Protection` with an issuer that emits the
     GitHub user id as a claim, mapped to the `users` row;
   - a host `Verifier` over a token lore issues itself to a signed-in
     person (a page in the UI that mints one, stored hashed, revocable
     with the session).
   Record what each needs in the homelab, what an MCP client has to be
   told, and what happens for someone who has never signed in to lore.
5. **Mount it on the `api` role** beside the API: `/mcp` and
   `/.well-known/oauth-protected-resource/mcp`. Map mcpkit's principal
   to lore's `auth.Person`, so the handlers call the service layer as
   the HTTP handlers do. Check `Origin` handling, the 401 challenge, and
   that the route answers nothing while `search` is not configured.
6. **Hold it to the visibility harness.** Extend `test/e2e` so the MCP
   path is probed like every API operation: `TestEveryOperationIsProbed`
   fails for an unprobed tool, and `TestNothingLeaks` finds no private
   name in a tool result, a count, an error or an audit event.
7. **Observability and audit.** mcpkit's `telemetry/prom` and
   `telemetry/oteltrace` observers against lore's OTel-to-Prometheus
   setup: do the metrics land on the same endpoint with lore's naming,
   and does a tool call join the trace of the search it runs? Decide
   whether mcpkit's audit event goes to `audit_log` or to the log.
8. **Limits and results.** The `PrincipalLimiter` against the budget the
   API already spends per person. Result size: a page of hits with
   bodies, and whether a tool can mark text from GitHub as untrusted
   (DESIGN-0003, "Prompt injection") or whether that needs something
   from mcpkit.
9. **The chart.** Today only the UI's pods may reach `api`, and only the
   UI and `/webhooks/github` have an Ingress or HTTPRoute. Work out the
   values for a third door: `/mcp` and its metadata path on the API,
   off by default, and the NetworkPolicy that goes with it.
10. **A real client.** In k3d and then the homelab: connect Claude Code,
    sign in, and search. Record the protocol revision negotiated and
    anything a real client does that `mcptest` does not.
11. **Write up.** File what mcpkit has to change as issues there, link
    them here, correct DESIGN-0003, and say whether an IMPL follows.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| lore | `main` at `5e16cab` (v0.5.1 plus the IMPL-0001 close-out) |
| mcpkit | v0.1.0, read at commit `0d21868` |
| MCP Go SDK | `github.com/modelcontextprotocol/go-sdk` v1.9.1, as mcpkit pins it |
| MCP revision | 2026-07-28, mcpkit's review baseline; to confirm in step 10 |
| Go | lore `go 1.26.12`; mcpkit needs 1.26.0 or later |
| lore's contract | `api/openapi.yaml`, OpenAPI 3.1; `search`, `getThread`, `listEntries` |
| Authorisation server | None yet. Step 4 decides |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

Not started. What is known from reading both repositories, before any
of the approach is run:

### What mcpkit already says about lore

mcpkit's INV-0006 built `examples/lore` from DESIGN-0003 and lists four
things lore needs that the runtime lacks. Only the last two touch stage
1, and neither blocks it:

- **An effect other than a read.** No write tools and no
  `lore_propose_sweep`. Stage 2 and later.
- **A catalog per agent.** A catalog is per kind of caller, so a service
  agent whose ceiling leaves out a tool is still shown it. Service
  agents are stage 4.
- **The target of a call in the policy request.** The authorizer decides
  per tool and each handler applies the repository scope, "which means a
  host can forget to". lore's service layer applies visibility itself;
  step 6 is the proof.
- **The grant in the audit.** The audit names the actor and the policy
  revision. Enough for a person's own agent.

### What does not line up yet

- lore has no authorisation server and no token an MCP client can get.
  This is the largest unknown, and it is lore's, not mcpkit's.
- The chart has no way to reach `api` from outside the UI.
- mcpkit's API is `v0` and provisional: the first consumer should expect
  to move with it, and to pin the generator to the same version as the
  library.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** Inconclusive. The investigation has not been run yet.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

None yet. The expected outcome is an IMPL for DESIGN-0003's stage 1
(read tools for a person, search first), a short list of issues on
mcpkit, and a corrected DESIGN-0003.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0003](../design/0003-mcp-gateway-agent-identity-policy-and-tools.md):
  the MCP gateway this would begin
- [IMPL-0002](../impl/0002-search-with-meilisearch-and-operability.md)
  and
  [ADR-0009](../adr/0009-meilisearch-as-a-derived-index-of-threads-and-entries.md):
  search as built
- [ADR-0004](../adr/0004-visibility-as-a-cached-per-person-repository-set.md):
  the visibility every tool has to keep
- [mcpkit](https://github.com/donaldgifford/mcpkit): its README, and
  [`examples/lore`](https://github.com/donaldgifford/mcpkit/tree/v0.1.0/examples/lore)
- [mcpkit INV-0006](https://github.com/donaldgifford/mcpkit/blob/v0.1.0/docs/investigation/0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md):
  consumer compatibility, with lore's gaps
- [mcpkit DESIGN-0003](https://github.com/donaldgifford/mcpkit/blob/v0.1.0/docs/design/0003-policy-and-workloads.md):
  policy and workloads, with lore as its example
- [MCP authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)

<!--docz:references:end-->
