---
id: INV-0004
title: "lore as the first consumer of mcpkit: an MCP endpoint over search"
status: Concluded
author: Donald Gifford
created: 2026-12-31
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0004: lore as the first consumer of mcpkit: an MCP endpoint over search

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [The module adds cleanly (step 1)](#the-module-adds-cleanly-step-1)
  - [The generator accepts lore's contract as it is (step 2)](#the-generator-accepts-lores-contract-as-it-is-step-2)
  - [A handwritten tool can reuse the API's own types (step 3)](#a-handwritten-tool-can-reuse-the-apis-own-types-step-3)
  - [lore's own principal reaches the handler (steps 4 and 5)](#lores-own-principal-reaches-the-handler-steps-4-and-5)
  - [The credential is where mcpkit and lore do not meet yet (step 4)](#the-credential-is-where-mcpkit-and-lore-do-not-meet-yet-step-4)
  - [What Keycloak means for lore](#what-keycloak-means-for-lore)
  - [The link step](#the-link-step)
  - [ADR-0010 turns the link round](#adr-0010-turns-the-link-round)
  - [What the realm needs](#what-the-realm-needs)
  - [The realm, as built](#the-realm-as-built)
  - [A real token through mcpkit](#a-real-token-through-mcpkit)
  - [The realm, as it answers today](#the-realm-as-it-answers-today)
  - [Read from the code, not run (steps 7 and 8)](#read-from-the-code-not-run-steps-7-and-8)
  - [Not done](#not-done)
  - [What mcpkit's own review already said](#what-mcpkits-own-review-already-said)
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
| Authorisation server | The homelab's Keycloak (decided 2026-12-31); mcpkit's trial used 26.7.3 |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

Run on 2026-12-31 in a scratch worktree at `3f5e887`, and thrown away
afterwards: steps 1 to 5 of the approach, with step 5 as an in-process
test and not on the `api` role itself. Steps 7 and 8 were read from
mcpkit's code and not run. Steps 6, 9 and 10 were not done, and the
recommendation hands them to an implementation plan.

### The module adds cleanly (step 1)

`go get github.com/donaldgifford/mcpkit@v0.1.0` adds mcpkit, the MCP Go
SDK v1.9.1, `google/jsonschema-go`, `segmentio/encoding` and
`yosida95/uritemplate`. The `lore` binary grows from 58.9 MB to 61.4 MB
with the runtime, the resource protection and three generated tools
linked. lore builds, and `internal/config`'s tests pass.

`go get -tool .../cmd/mcpkit` has a side effect: the generator's
dependencies join lore's module graph, and it raised
`hashicorp/hcl/v2` from 2.24.0 to 2.26.0 and `go-cty` from 1.18.1 to
1.19.0. Those are the libraries lore reads `lore.hcl` with. Nothing
broke, but a tool should not move a host's runtime dependencies.

### The generator accepts lore's contract as it is (step 2)

A binding file selecting `search`, `getThread` and `listEntries` from
`api/openapi.yaml` passes `mcpkit validate` with no diagnostic.
`generate` writes 852 lines: a `Service` interface with three methods,
20 model types, `Register`, and a contract test that passes. `check`
reports it up to date and `golangci-lint` finds nothing in it.

Two things about what it writes:

- **The models are a second copy.** The 20 types repeat what
  oapi-codegen already writes in `internal/api/gen`. They are the same
  JSON (a `gen.SearchResult` decodes into the generated `SearchResult`
  with unknown fields disallowed), so the bridge is a re-encode or a
  field-by-field mapping.
- **The search syntax is lost.** A tool's description is the binding
  file's, one line. The contract's long description of `search`, which
  is where the query syntax is written down, is not used, and the `q`
  parameter reaches a client as "What the caller typed, at most 512
  bytes". A model would not know `repo:`, `is:` or `path:` exist unless
  the binding's description says so.

### A handwritten tool can reuse the API's own types (step 3)

`mcpkit.AddTool` with `gen.SearchResult` or `gen.Thread` as the output
type registers without error: the SDK infers the schema from the types
oapi-codegen already writes. The handler is then the HTTP handler's own
body, a call to `service.Search` and the existing conversion, with no
second set of models. For three tools this is less code than the
generated path and its mapping, and the description is written for a
model. This answers DESIGN-0003's OQ6: handwritten, over the service
layer, returning the API's types.

### lore's own principal reaches the handler (steps 4 and 5)

mcpkit's `Verifier` returns its own `identity.Principal`, a struct of
strings, and lore's handlers need an `auth.Principal` with its lazy
`AllowedRepos`. They meet through the request's context:

1. lore's middleware, outside mcpkit, resolves the bearer and puts the
   `auth.Principal` in the context;
2. lore's `Verifier` reads it from the context it is given and returns
   the mcpkit principal (issuer `lore`, subject the GitHub user id);
3. the tool handler's context still carries both.

The trial's handler read `auth.FromContext` and got the person back, so
the service layer is called exactly as the HTTP handlers call it and
the person is resolved once. The other things a client sees were as
mcpkit documents them:

| Checked | Result |
| ------- | ------ |
| No token | `401` with `WWW-Authenticate: Bearer resource_metadata="https://<host>/.well-known/oauth-protected-resource/mcp"` |
| Protocol | `2026-07-28`, with the SDK's client |
| Catalog | Three tools, each read-only, with the contract's bounds in the field descriptions |
| A handler's error | `the request could not be completed (reference …)`: the text never reaches the client |
| `limit: 500` | A tool error, `limit must be at most 50`, before the handler runs |
| Audit | One event per call, with the actor's issuer, subject and kind |

### The credential is where mcpkit and lore do not meet yet (step 4)

Two rules in `oauth/resource` decide this:

- **A verifier must advertise an authorisation server.**
  `resource.New` refuses a host `Verifier` with no
  `AuthorizationServers`, and each must be an `https` URL. A token lore
  mints for a signed-in person has no authorisation server behind it,
  so that option means advertising one that does not exist.
- **The resource URL must be `https`.** `http://localhost` is refused,
  so the k3d suite, which serves the UI at `http://localhost:13000`,
  cannot mount the endpoint without TLS in front.

That leaves two honest routes:

- **An authorisation server in the homelab** that issues access tokens
  for the `/mcp` resource and says which GitHub user each is for.
  mcpkit's built-in verification then does the work (it has a Keycloak
  profile, tried against a disposable Keycloak in its INV-0004), and an
  MCP client signs in by itself from the 401. This is DESIGN-0003's
  plan and needs a provider chosen and run.
- **A token lore issues**, given to the client as a static header,
  which Claude Code supports. No provider is needed, and a person
  manages the token on a page in lore. It needs mcpkit to accept a
  verifier with no authorisation server to advertise.

Decided on 2026-12-31: **the authorisation server, and it is the
homelab's Keycloak.**

### What Keycloak means for lore

From mcpkit's own trial against Keycloak 26.7.3 (its INV-0004) and from
reading `oauth/resource`. None of this has been run against the
homelab's Keycloak.

- **Verification is covered.** `resource.ProfileKeycloak` accepts
  Keycloak's access tokens and refuses its ID tokens. A person's token
  must come from a client that keeps the `basic` client scope, or it has
  no subject.
- **The audience comes from a scope, not from the request.** Keycloak
  ignored the `resource` parameter an MCP client sends. The realm needs
  a client scope with an audience mapper for `https://<lore>/mcp`, and
  the client an MCP client uses needs it as a default scope, or the
  token is for nobody and lore answers 401.
- **Clients are registered by an administrator.** Open registration is
  refused by default and client ID metadata documents are not
  supported, so Claude Code needs a public client made for it, with
  PKCE required. Whether Claude Code can be told a client id for a
  server is to check in step 10.
- **lore cannot read who the person is on GitHub from the token.**
  mcpkit's principal carries the issuer, the subject, the client and
  the scopes, and no other claim, so a GitHub user id that Keycloak
  adds to the token never reaches lore. The subject is Keycloak's own
  user id. Either lore keeps a link from (issuer, subject) to its
  `users` row, made once by the person from a page in lore while signed
  in (DESIGN-0003's OQ3 names this as the alternative), or mcpkit hands
  a host the verified claims. The link needs nothing from mcpkit and
  does not depend on how Keycloak is federated. **Decided: the link
  step.** The homelab's accounts are Keycloak's own, with no GitHub
  identity behind them, so there is no claim to read in any case.
  [mcpkit#9](https://github.com/donaldgifford/mcpkit/issues/9) asks
  mcpkit to document the pattern and to look at exposing claims.

### The link step

How a Keycloak account becomes a lore person:

1. Signed in to lore's UI with GitHub, as now, the person opens a page
   that offers to connect an agent.
2. lore sends the browser to Keycloak, as an ordinary OIDC sign-in with
   PKCE, and on return reads the issuer and the subject from the ID
   token.
3. lore stores (issuer, subject) against the person's `users` row. One
   subject links to one person. The person can see the link and remove
   it, and `lore admin revoke` removes it with their sessions.
4. A tool call arrives with a Keycloak access token. mcpkit verifies
   it; the handler looks the subject up and calls the service layer as
   that person, with their `AllowedRepos` and their stored GitHub
   token. No link means a tool error that says to link first: the token
   is good, so it is not a 401.

The person is resolved in the handler. With mcpkit verifying the
token, lore's middleware no longer knows the caller first, as it did in
the trial above: each handler takes mcpkit's principal from the context
and asks lore for the person it is linked to.

The link gives a Keycloak account exactly what the person has in lore
and nothing more. Removing someone from `signin` still signs them out
of everything, because the tools read the same visibility cache.

This makes lore an OIDC client of Keycloak for the link only: a
confidential client and its secret for the `api` role, beside the
public client MCP clients use.

### ADR-0010 turns the link round

[ADR-0010](../adr/0010-sign-in-to-lore-with-oidc-and-who-acts-on-github-for-people-and.md), proposed while this investigation ran, has people sign in
to lore itself with OIDC and connect GitHub as a second step. If it is
accepted, the link above is not a separate thing to build:

- lore's own account is then keyed on the issuer and the subject, which
  is exactly what mcpkit gives a tool handler. A Keycloak token at
  `/mcp` names a lore person with no extra table and no extra page.
- "Connect GitHub" is the link, made in the other direction, and it is
  the one ADR-0010 already describes. Someone who has not connected
  GitHub gets the same tool error, with that as the thing to do.
- The `lore-link` client becomes the UI's sign-in client.
- Its question 5, whether the UI and `/mcp` can share a provider and a
  subject, has its answer at home from the check below: two clients of
  one realm give the same `sub` for the same person.

It also lets a person's agent act and not only propose, which mcpkit
v0.1.0 cannot register: every effect but a read is refused. Read tools
are unaffected; the first write tool waits on mcpkit.

Until ADR-0010 is accepted, the link step as written stands, and it is
the smaller change to lore as it is today.

### What the realm needs

To be made by the realm's administrator. The names are suggestions.

| Thing | Setting | Why |
| ----- | ------- | --- |
| Client scope `lore-mcp` | An audience mapper with the custom audience `https://<lore>/mcp`, added to the access token and not the ID token | Keycloak sets the audience from a scope, and mcpkit refuses a token that is not for the resource |
| Client `lore-mcp-client` | Public (no client authentication), standard flow only, PKCE `S256` required, no service account | What an MCP client signs a person in through. A service account would make its tokens a service's |
| | Default client scopes: `basic` and `lore-mcp` | Without `basic` the token has no subject. `lore-mcp` as a default, because a client that sends only `resource` would otherwise get a token for nobody |
| | Redirect URIs: the loopback addresses the MCP client listens on | To confirm with Claude Code in step 10 |
| Client `lore-link` | Confidential, standard flow, redirect to lore's own callback, scope `openid` | lore's side of the link step. Not needed until that is built |

The scope's "Evaluate" view in the admin console shows the access token
a client would get for a user: its `aud` should name the resource, and
its `sub` should be there.

### The realm, as built

The scope and the public client were made in the homelab's realm on
2027-01-01, as code in the homelab's repository, on Keycloak 26.7.3:
the same release mcpkit's trial used. `lore-link` was not made.

Keycloak's example-token generator, for a real user through
`lore-mcp-client`, gives an access token with the realm as `iss`, the
resource as its only `aud`, a `sub`, `azp` naming the client and `typ`
`Bearer`. An authorisation request without an `S256` challenge is
refused, and so is one with a redirect that is not a loopback address.
What that shows and does not:

- **The token has the shape mcpkit's Keycloak profile accepts**, and a
  real one was then tried: see below.
- **A single audience arrives as a string, not a list.** mcpkit reads
  it through go-jose's `Audience`, which takes either, so this is not a
  problem.
- **The token says nothing about the person but `sub`.** No name, email
  or group. The link step needs nothing else; anything lore wanted to
  show about the Keycloak account would need another scope on the
  client.
- **The redirect URIs are loopback with any path**, to tighten once a
  real client has connected.

### A real token through mcpkit

On 2027-01-01 a throwaway program, kept outside this repository, signed
a person in through `lore-mcp-client` in a browser (authorisation code,
`S256`, a loopback redirect on a port chosen at run time) and gave what
came back to `resource.Protection`, configured for lore's resource with
the realm as its one issuer under `ProfileKeycloak`.

| Given to mcpkit | Answer |
| --------------- | ------ |
| The access token | Accepted: a `user` principal with the realm as issuer, the Keycloak user id as subject, client `lore-mcp-client`, scopes `openid lore-mcp` |
| The ID token from the same response | `401`, `invalid_token` |
| No token | `401` with the resource metadata URL |
| The access token with its signature altered | `401`, `invalid_token` |
| The access token at a different resource URL | `401` |

What else it showed:

- The request asked for `scope=openid` and sent `resource`, as an MCP
  client would, and did not ask for `lore-mcp`. The audience was right
  anyway, because the scope is a default of the client.
- Keycloak accepted a loopback redirect on an arbitrary port against a
  registered `http://127.0.0.1/*`.
- The access token lasts 300 seconds and comes with a refresh token, so
  an MCP client has to refresh. Whether Claude Code does is for step 10.
- `resource.Issuer` needs its `Algorithms` named (`RS256` here); there
  is no default, and the error says so.

This is mcpkit's verification against the homelab's Keycloak with a
real person's token. It is not yet lore's endpoint, and not yet a real
MCP client.

### The realm, as it answers today

The realm's public discovery documents were read on 2027-01-01, and
nothing else. It serves RFC 8414 metadata, advertises a registration
endpoint and S256, and advertises nothing about resource indicators,
which matches what mcpkit's trial found on 26.7.3. Its address, like
lore's, is a deployment's value and is not recorded in this repository.


### Read from the code, not run (steps 7 and 8)

- **Metrics and traces.** `telemetry/prom` registers on a registerer
  the host gives it, and lore's OTel setup already owns one, so the
  metrics would be on the same endpoint, named `mcpkit_*` and not
  `lore_*`. `telemetry/oteltrace` takes the host's tracer provider and
  reads no trace headers itself; the handler's context carries its span,
  so `search` and the `db` spans would sit under it. `mcpkit.Observers`
  combines the two.
- **Limits.** `PrincipalLimiter` is asked after the credential is
  verified, with the principal in the context. lore's API has no
  per-person budget to share with it today.
- **Untrusted text.** mcpkit has nothing that marks part of a result as
  untrusted. A host controls the text beside the structured content
  through `ResultTexter`, so the marking DESIGN-0003 asks for would be
  lore's own convention.
- **A host cannot write its own `Protector`.** The interface says a
  protector "must bind the verified principal to the context", and the
  package that does it is internal. `resource.Protection` with a
  `Verifier` is the only way in, which is how the two rules above
  become unavoidable.

### Not done

- **The visibility harness over the MCP path (step 6).** The trial used
  a stand-in for the service layer. Since the handler gets lore's own
  principal and calls `service.Search`, the property should carry, but
  it is not shown until `TestEveryOperationIsProbed` and
  `TestNothingLeaks` cover the tools.
- **The chart's third door (step 9)** and **a real client (step 10).**
  Both waited on the credential decision, and now need the realm set
  up.

### What mcpkit's own review already said

Its INV-0006 lists four gaps for lore: no effect but a read, a catalog
per kind and not per agent, no target in the policy request, and no
grant in the audit. None touches read tools for a person.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** Yes, with Keycloak as the authorisation server and a link
step in lore. The runtime and the generator work with lore as it is,
and mcpkit accepts a real person's token from the homelab's Keycloak
and refuses the wrong ones. What was not run is lore's own endpoint and
a real MCP client: that is building the feature, and it moves to an
implementation plan.

- **What lore has to add:** a route beside the API with mcpkit's
  protection for the realm; the link from a Keycloak subject to a
  person, which is its own page and client today and is sign-in itself
  under [ADR-0010](../adr/0010-sign-in-to-lore-with-oidc-and-who-acts-on-github-for-people-and.md); three handwritten tools
  over the service layer that return the API's existing types; and the
  chart's door for the route.
- **What mcpkit has to change first**, with Keycloak as the
  authorisation server: nothing for the endpoint itself. A local stack
  over `http` needs TLS in front until mcpkit allows `http://localhost`.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

1. **The credential is Keycloak** (decided 2026-12-31). In the realm: a
   client scope whose audience is `https://<lore>/mcp`, and a public
   client with PKCE for MCP clients that has it by default (both made
   on 2027-01-01). In lore: a
   link from a Keycloak subject to a person, made from a page in the
   UI, for which lore is a confidential OIDC client of the same realm.
2. **Write the tools by hand**, returning `internal/api/gen`'s types,
   with descriptions that carry the search syntax. Keep the generator
   for a host with no models of its own.
3. **Raise on mcpkit:**
   - the link step documented, and the verified token's other claims
     looked at
     ([mcpkit#9](https://github.com/donaldgifford/mcpkit/issues/9),
     filed);
   - a resource URL of `http://localhost`, for local stacks and tests;
   - a tool description taken from the contract's operation when the
     binding gives none, or a way to give a long one;
   - the generator's dependencies kept out of the host's module graph;
   - the `Protector` documentation, which describes something a host
     cannot do.
4. **Later, a second provider.** Keycloak is the one provider now.
   Okta is wanted eventually, and it differs in the places this
   investigation leaned on Keycloak: how a token is marked as an access
   token, where the audience comes from (a custom authorisation server
   there), and client registration. mcpkit has profiles for RFC 9068
   and for Keycloak and has tried neither against Okta. A follow-up
   investigation, once the Keycloak path is in use.
5. **Write the IMPL for DESIGN-0003's stage 1**, read tools for a
   person. What this investigation did not run becomes its tasks and
   its acceptance: the visibility harness over the tools
   (`TestEveryOperationIsProbed`, `TestNothingLeaks`), the chart's
   door, a local stack with TLS in front, and Claude Code against k3d
   and the homelab, including whether it refreshes a five-minute token.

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
