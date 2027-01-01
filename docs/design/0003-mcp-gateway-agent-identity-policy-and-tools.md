---
id: DESIGN-0003
title: "MCP gateway: agent identity, policy and tools"
status: Draft
author: Donald Gifford
created: 2026-12-11
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# DESIGN-0003: MCP gateway: agent identity, policy and tools

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
  - [Decisions at a glance](#decisions-at-a-glance)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
  - [Why a credential proxy](#why-a-credential-proxy)
  - [What the earlier designs provide](#what-the-earlier-designs-provide)
  - [What boop provides](#what-boop-provides)
  - [The MCP facts the design rests on](#the-mcp-facts-the-design-rests-on)
- [Detailed Design](#detailed-design)
  - [Endpoint](#endpoint)
  - [Principals](#principals)
  - [Agent identity on GitHub](#agent-identity-on-github)
  - [Proposals](#proposals)
  - [Tools](#tools)
  - [Policy](#policy)
  - [Bot approvals and branch rules](#bot-approvals-and-branch-rules)
  - [Prompt injection](#prompt-injection)
  - [Budgets and limits](#budgets-and-limits)
  - [Audit and controls](#audit-and-controls)
- [API / Interface Changes](#api--interface-changes)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
- [Migration / Rollout Plan](#migration--rollout-plan)
- [Open Questions](#open-questions)
- [ADRs to record](#adrs-to-record)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

This design puts a Model Context Protocol endpoint on the lore API so that
agents can search and read what lore holds and take a small set of actions
on pull requests. It builds on
[DESIGN-0001](0001-lore-core-store-github-app-api-search-and-ui.md) (the
store, visibility and the service layer) and
[DESIGN-0002](0002-integrations-jira-transitions-and-slack-and-discord-notifications.md)
(Jira ticket creation and escalation notifications).

The endpoint is a credential proxy. An agent holds one short-lived lore
token. It never holds a GitHub, Jira, Slack or Discord credential, and it
cannot make an arbitrary call to any of them. It can call the verbs lore
exposes, and for each write lore decides, from facts lore itself fetched,
whether policy allows it.

The first workload is Renovate triage: an agent, most likely driven by
boop, walks the open Renovate pull requests, approves the ones policy calls
safe, asks Renovate to rebase the conflicted ones, creates a Jira ticket
where a repository requires one, and hands everything else to a code owner
with a reason.

### Decisions at a glance

| # | Decision | Section |
| - | -------- | ------- |
| 1 | MCP is a route on `lore api`, over Streamable HTTP, calling the same service layer as the UI | [Endpoint](#endpoint) |
| 2 | Two kinds of caller: a person's own agent session, and a service agent. They get different tools | [Principals](#principals) |
| 3 | A service agent acts on GitHub as a second App, `lore-agent`. It never uses a person's token | [Agent identity on GitHub](#agent-identity-on-github) |
| 4 | A person's agent session can read as that person and can only *propose* writes, which the person confirms in lore | [Proposals](#proposals) |
| 5 | Tools are narrow verbs. There is no generic GitHub or Jira passthrough | [Tools](#tools) |
| 6 | Every agent write is decided by server-side policy over server-fetched facts. The agent's stated reasons are logged and never evaluated | [Policy](#policy) |
| 7 | A policy decision is allow, deny or escalate. Escalate is a tool the agent can also choose | [Policy](#policy) |
| 8 | Text from GitHub is untrusted input and is marked as such in tool results | [Prompt injection](#prompt-injection) |
| 9 | Agents do not push code through lore. Conflict repair is "ask Renovate to rebase". Anything more is a sandboxed run elsewhere | [Non-Goals](#non-goals) |
| 10 | Whether a bot approval satisfies branch rules must be verified before this design is approved | [Bot approvals and branch rules](#bot-approvals-and-branch-rules) |

[INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md)
found that the endpoint can be built on
[mcpkit](https://github.com/donaldgifford/mcpkit), starting with the read
tools over search, with Keycloak as the authorisation server. Where it
differs from the text below, it is the later word: a person is matched
to their lore account by a link they make once, not by a claim in the
token ([Principals](#principals)), and the answers to
[OQ1, OQ3 and OQ6](#open-questions) are in the table.
<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Let an agent search and read threads, conversations, check state and
  diffs, limited to what its principal may see.
- Let a service agent approve, comment, label, request a Renovate rebase,
  create and attach a Jira ticket, and escalate to a person, each gated by
  policy.
- Keep every third-party credential on the server.
- Make an agent's approval visibly a bot's approval in GitHub
  (RFC-0001 Rule 2).
- Give the agent structured refusals it can act on, so a denied approval
  becomes an escalation and not a retry loop.
- Record every tool call that changes anything, with the rule that allowed
  it and the facts the rule saw.
- One switch that turns all agent writes off.
- Use the same OAuth flow and token validation as the rest of the estate,
  so a person connects an MCP client with a browser sign-in.
<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- **Pushing commits, resolving conflicts by editing files, or fixing
  failing builds.** Those need a checkout, a toolchain and a push
  credential, which is the sandbox platform's job. An agent doing that
  work uses lore to read context and to comment or escalate afterwards.
- A generic proxy for the GitHub, Jira or Slack APIs.
- Merging. Approved Renovate pull requests merge through Renovate
  automerge or GitHub auto-merge ([OQ4](#open-questions)).
- Running agents. lore is the tool surface. Scheduling, models, prompts
  and sandboxes belong to the caller.
- Deciding whether an update is safe. lore's policy checks structural
  facts. Judgement about the change comes from the agent and, optionally,
  from boop's update assessment as one more fact.
- MCP resources, prompts, sampling and elicitation. Tools only.
<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

### Why a credential proxy

An agent that triages pull requests needs to read private repositories,
approve, label, create tickets and message people. Done directly, that is
a GitHub token with write access to every repository, a Jira token and a
Slack token inside an agent's environment, where a prompt injection in a
pull request body can reach them. The sandbox designs exist to keep
credentials out of agent environments. lore already holds these
credentials for its own purposes and already knows what each principal may
see, so it is the natural place to stand between the agent and the APIs.

### What the earlier designs provide

- **The service layer** (DESIGN-0001). Every read function takes a
  `Principal` and applies `AllowedRepos`. MCP tools are thin wrappers over
  the same functions the ConnectRPC handlers call.
- **Search** with the visibility filter injected in the API. docz-api
  DESIGN-0001 chose to proxy search through the API partly so that a later
  MCP search tool would be just another consumer. That holds here.
- **`audit_log`**, with a `surface` column.
- **Jira ticket creation** and **`agent.escalated` notifications** with
  `CODEOWNERS` routing (DESIGN-0002).
- **The installation budget workflow**, which the agent App's traffic also
  goes through.

### What boop provides

boop opens Renovate pull requests and, from its DESIGN-0011, computes an
update assessment for each: signals and a classifier's confidence. boop's
`internal/classify` already carries prompt-injection tests. lore does not
duplicate any of that. Policy can read boop's assessment as a fact, and
boop's automation is the expected first client of this endpoint.

### The MCP facts the design rests on

- The current transport for remote servers is Streamable HTTP: the client
  POSTs JSON-RPC to one endpoint.
- For authorisation, an MCP server is an OAuth 2.1 resource server. It
  must publish OAuth 2.0 Protected Resource Metadata (RFC 9728) naming its
  authorisation server, validate the audience of every token, and answer
  an unauthenticated request with a 401 that points at that metadata.
- Client registration has moved from Dynamic Client Registration toward
  Client ID Metadata Documents in the 2025-11-25 revision, and later
  revisions continue to change the transport, including removing
  protocol-level sessions.

The specification is still moving, so the revision lore targets is a
configuration decision recorded in an ADR and revisited deliberately
([OQ1](#open-questions)). Nothing in this design depends on MCP sessions.
<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Endpoint

- `POST /mcp` on the `api` role, Streamable HTTP, handled with the official
  Go SDK (`github.com/modelcontextprotocol/go-sdk`).
- Stateless. Each request carries a bearer token and is authorised on its
  own. No server-initiated messages are needed, so no long-lived stream.
- `GET /.well-known/oauth-protected-resource/mcp` serves the protected
  resource metadata, naming the OIDC provider as authorisation server and
  `https://<lore>/mcp` as the resource.
- A request without a valid token gets `401` with a `WWW-Authenticate`
  header carrying the metadata URL, which is what lets an MCP client start
  the browser sign-in by itself.
- The route is exposed on the API ingress directly, not through the UI's
  BFF, since MCP clients are not browsers. `Origin` is validated on every
  request, as the specification requires.
- The tool list is filtered per principal: a caller sees only tools it
  could be allowed to use.

### Principals

Two kinds of caller reach `/mcp`. Both present an access token from the
OIDC provider with audience `lore-mcp`, validated with go-oidc as boop
validates its API tokens. The token's shape decides which kind.

| | A person's agent session | A service agent |
| - | ------------------------ | --------------- |
| Example | Claude Code on a laptop, connected to lore | boop's triage automation, an agent run in a sandbox |
| Token | Authorisation code with PKCE, through the browser | Client credentials |
| Identified by | A claim carrying the person's GitHub user id | `azp`, mapped to an `agent` block in `lore.hcl` |
| Sees | The person's `AllowedRepos` | The agent's configured scope, intersected with where `lore-agent` is installed |
| Reads | All read tools, plus the person's inbox | All read tools, plus triage queues |
| Writes | Proposals only | Policy-gated verbs, as `lore-agent` |

**People.** DESIGN-0001 signs people in to the UI with GitHub directly. A
person's MCP token comes from the OIDC provider instead, because MCP
clients need a standards-compliant authorisation server and GitHub's App
flow is not one for this purpose. The link between the two is the GitHub
user id: the provider is configured with GitHub as an identity source and
emits the GitHub user id as a claim, and lore maps that to the `users` row
whose stored GitHub token and `AllowedRepos` it already has. A person who
has never signed in to the lore UI has no stored GitHub authorisation, and
their MCP session is told to sign in to lore first.

**Service agents** are declared, not discovered:

```hcl
agent "boop-triage" {
  client_id = "boop-triage"            # azp of its client-credentials token
  scope {
    owners = ["donaldgifford"]
    repos  = ["*"]
  }
  tools  = ["read", "approve", "label", "rebase", "jira", "escalate"]
  limits {
    approvals_per_hour = 60
    writes_per_hour    = 200
  }
}
```

An unknown `azp` is rejected. An agent's `tools` list is a ceiling: policy
can only narrow it.

### Agent identity on GitHub

Service agents write to GitHub as a second GitHub App, **`lore-agent`**.

- **A separate App, not the `lore` App.** The `lore` App's installation
  tokens stay read-only (DESIGN-0001, Two clients). `lore-agent` has its
  own key, its own permissions and its own installations. Its approvals
  appear as `lore-agent[bot]`, which is a different actor from both the
  ingestion App and every person.
- **Installation is the outermost opt-in.** An organisation or repository
  where `lore-agent` is not installed cannot be written to by any agent,
  whatever lore's policy says. GitHub enforces that, not lore.
- **Permissions:** Metadata read, Pull requests read and write, Issues
  read and write (labels and comments). No Contents write. It cannot push
  or merge.
- **It must not be the author.** GitHub does not let an actor approve its
  own pull request. Renovate pull requests are opened by `boop-bot` or
  `renovate`, so `lore-agent` can review them. This is a reason to keep
  `lore-agent` and `boop-bot` separate Apps even though boop is the first
  client.
- **Tokens** are minted per call, scoped to the one repository being
  written, and discarded.
- **Every comment and review it leaves ends with a footer** naming the
  agent, the policy rule and the lore audit id, for example
  `lore-agent · agent=boop-triage · rule=renovate-patch · audit=01JF…`.

A third client type, `agent.Client`, wraps this App. It is constructed
only from a service-agent `Principal` together with a policy decision of
`allow`. It cannot be built without one.

### Proposals

A person's agent session cannot write to GitHub. An approval made with a
person's token has to be an approval that person chose (RFC-0001 Rule 2),
and an agent in their terminal choosing it for them is not that.

Instead the session has `propose_sweep`: a list of pull requests, an
action and a rationale per item. lore stores it as a draft sweep owned by
the person and returns a link. In the UI the person sees the same
confirmation list DESIGN-0001 defines for sweeps, with the agent's
rationale beside each item, and confirms, edits or discards it. On
confirmation it runs as an ordinary sweep with the person's token, pinned
to the head commits the proposal named.

A proposal that is never confirmed does nothing and expires after seven
days.

### Tools

Tool names are prefixed `lore_`. Inputs identify a thread by `repo`
(`owner/name`) and `number`. Every result is JSON with a stable shape.

**Read tools** (both principals unless noted):

| Tool | Returns |
| ---- | ------- |
| `lore_search` | Thread hits for a query in lore's search syntax, with filters, a limit and a cursor |
| `lore_get_thread` | Thread metadata, pull request state (draft, review decision, checks rollup, mergeable, head commit), labels, Jira keys, and the conversation, newest last, truncated to a byte budget with a cursor |
| `lore_get_diff` | The diff for a pull request at a stated head commit, optionally limited to paths, truncated to a byte budget, with a per-file summary first |
| `lore_get_checks` | Check and status names with conclusions, and links |
| `lore_list_queue` | Service agents: a named triage queue (see below) |
| `lore_list_inbox` | People: an inbox view from DESIGN-0001 |
| `lore_get_policy` | For a pull request: which write tools policy would currently allow for this agent, and for each denied one, why |
| `lore_get_jira_issue` | Summary, status and status category for a key |

`lore_get_policy` exists so that an agent can plan. It runs the same
evaluation a write would, without writing.

`lore_get_diff` for a service agent fetches with a `lore-agent`
installation token scoped to that repository. For a person's session it
fetches with the person's token, as the UI does.

**Triage queues** are saved searches defined in configuration, so the
definition of "Renovate pull requests needing triage" lives on the server:

```hcl
queue "renovate-open" {
  query = "is:pr is:open author:boop-bot[bot] -label:needs-human-review"
  sort  = "created_at:asc"
}
```

**Write tools** (service agents only, each subject to policy):

| Tool | Does | Notes |
| ---- | ---- | ----- |
| `lore_approve` | Submits an approving review as `lore-agent` | Requires `head_sha`. Refused if the head has moved |
| `lore_comment` | Adds a comment | Body length capped. Footer appended |
| `lore_set_labels` | Adds or removes labels | Only labels on the agent's allow-list |
| `lore_request_rebase` | Asks Renovate to rebase | Adds the configured rebase label (Renovate's `rebaseLabel`, default `rebase`). Only on pull requests whose author is a configured Renovate bot |
| `lore_create_jira_issue` | Creates a ticket for the thread and prefixes the title with its key | DESIGN-0002's `CreateIssueForThread`. The title edit is made as `lore-agent` |
| `lore_escalate` | Hands the pull request to a person | Adds `needs-human-review`, posts a comment with the agent's reason, and emits `agent.escalated`, which DESIGN-0002 routes to code owners |

**Proposal tool** (people's sessions only):

| Tool | Does |
| ---- | ---- |
| `lore_propose_sweep` | Stores a draft sweep for the person to confirm in lore |

Each write tool takes a `rationale` string. It is stored in the audit row
and shown to people. It is not an input to policy.

**What is deliberately missing:** merge, close, push, edit files, dismiss a
review, change branch rules, create or delete anything other than a
comment, a label, a review or a Jira ticket.

### Policy

Policy answers one question per write: may this agent perform this verb on
this thread now?

**Inputs are facts lore fetches**, fresh, at decision time:

- the pull request's author, state, draft flag, base branch and head
  commit;
- the checks rollup;
- existing reviews and the review decision;
- changed paths, file count, additions and deletions;
- labels;
- whether any changed path has a `CODEOWNERS` owner, and whether the
  repository's rules require code-owner review;
- repository custom properties (which repo-guardian manages), for
  per-repository opt-in;
- whether a Jira key is present, where the scope requires one;
- optionally, boop's update assessment for the pull request (update type,
  confidence), fetched from boop's API;
- the agent's recent write counts.

**Rules** are HCL, evaluated top to bottom, first match wins, with a
default of `escalate` for approvals and `deny` for everything else.

```hcl
policy {
  rule "renovate-patch" {
    tools = ["approve"]
    when {
      author_in        = ["boop-bot[bot]", "renovate[bot]"]
      base_branch      = "default"
      checks           = "passing"
      draft            = false
      changes_requested = false
      paths_only       = ["**/go.mod", "**/go.sum", "**/package.json",
                          "**/bun.lock"]
      max_changed_lines = 400
      codeowner_review_required = false
      repo_property    = { "lore-agent-approve" = "true" }
      boop_assessment  = { update_types = ["patch", "digest", "pin"],
                           min_confidence = 0.9 }
    }
    decision = "allow"
  }

  rule "rebase-conflicted" {
    tools = ["rebase"]
    when {
      author_in = ["boop-bot[bot]", "renovate[bot]"]
      mergeable = "conflicting"
    }
    decision = "allow"
  }

  rule "always-escalatable" {
    tools    = ["escalate", "label"]
    decision = "allow"
  }
}
```

Condition names here show the shape. The `boop_assessment` fields in
particular follow whatever boop's API calls them. Workflow files are left
out of `paths_only` on purpose: a change under `.github/workflows/` is a
change to what runs with repository secrets and goes to a person.

**Decisions.**

- `allow`: lore performs the call as `lore-agent`.
- `deny`: lore returns a structured error naming the rule or the failed
  condition (`checks_not_passing`, `path_outside_allowlist: Dockerfile`,
  `head_moved`, `rate_cap`, `codeowner_review_required`). The agent can
  read it and choose to escalate.
- `escalate`: lore does not perform the requested verb. It performs
  `lore_escalate` instead, with the failed condition as the reason, and
  tells the agent it did.

**Properties the evaluator guarantees.**

- A condition that cannot be evaluated (boop unreachable, checks unknown)
  is false. Unknown never allows.
- `head_sha` supplied by the agent must equal the head lore just fetched.
  The approval is submitted with that `commit_id`.
- Limits are enforced before rules: per-agent and per-repository hourly
  caps, and the global `agents.writes_enabled` switch.
- The decision, the matched rule and the full fact set are written to
  `agent_actions` before the GitHub call is made.

The evaluator borrows concepts and `hclkit` decoding from repo-guardian's
rule engine (DESIGN-0006). It does not import repo-guardian. If the
`donaldgifford/x` extraction offers a shared condition matcher, lore uses
that.

### Bot approvals and branch rules

Two GitHub behaviours decide how useful `lore_approve` is, and neither is
fully pinned down by GitHub's documentation.

1. **Does an App's approving review count toward "required approvals"?**
   GitHub's documentation does not promise that a third-party App's review
   satisfies the numeric approval rule. Community reports say a dedicated
   App's review counts where the built-in Actions token's does not, but
   that is not a guarantee.
2. **Code owners.** GitHub documents code owners as users or teams with
   write access. An App is not a documented owner type, so an App approval
   should be assumed not to satisfy "require review from code owners".

The design's position:

- An investigation on a scratch repository, with a ruleset requiring one
  approval and then with code-owner review required, settles the first
  point before this design moves to Approved ([OQ2](#open-questions)).
- Whatever the answer to the first, policy treats
  `codeowner_review_required` as a reason to escalate, as in the example
  rule.
- If App approvals do not count, the fallback is a required status check:
  `lore-agent` publishes a check named `lore / agent-approved` and the
  repository's ruleset requires that check from that App in place of an
  approval for bot-authored pull requests. This is the pattern policy-bot
  uses. It needs Checks write on `lore-agent` and a ruleset change, and it
  would be designed in an addendum.

### Prompt injection

Pull request titles, bodies, comments, commit messages and diffs are
written by other people and other bots, and an agent reads them through
lore's tools. The design assumes some of that text will try to instruct
the agent.

- **Policy does not read agent output.** The decision to allow a write
  depends on fetched facts. An agent that has been talked into approving a
  pull request outside the rules is denied exactly as an honest mistake
  would be.
- **Tool results separate data from structure.** Free text from GitHub is
  returned only inside fields named `untrusted_text`, each with its author
  and source, and never interpolated into lore's own messages. Tool
  descriptions state that such fields are data.
- **Write tools take identifiers, not free-form targets.** A repository,
  a number, a commit, a label from an allow-list, a project from an
  allow-list. Nothing an agent passes is used to build a URL or a query
  beyond those.
- **Comment bodies are constrained.** Length-capped, mentions stripped
  unless they resolve to a code owner lore itself selected, and the footer
  always appended, so an agent cannot be used to page arbitrary people or
  impersonate a person.
- **Scope bounds the blast radius.** An agent sees only its configured
  scope, so text in one repository cannot make it read another outside
  that scope.
- **The injection corpus from boop's `internal/classify` tests** is reused
  as fixtures for the end-to-end suite.

### Budgets and limits

- `lore-agent` traffic goes through its own installation budget, separate
  from the `lore` App's, so agents cannot starve ingestion.
- Writes are paced like sweeps (DESIGN-0001), since GitHub's guidance on
  content-creating requests applies per actor.
- Per-agent `limits` cap approvals and total writes per hour. A capped
  agent gets `deny: rate_cap` with the time the window reopens.
- Read tools are limited per agent by request rate and by response size.
  `lore_get_diff` and `lore_get_thread` take `max_bytes`, with a server
  maximum.

### Audit and controls

- **`agent_actions`** records every write-tool call: agent, tool, thread,
  head commit, rationale, decision, rule, the fact set, the GitHub or Jira
  result and the MCP request id. `audit_log` gets a row with
  `surface = mcp` for the action itself.
- **The UI** gains an agents page: per agent, recent actions with
  decisions, a filter for denials and escalations, and the proposals
  waiting on the signed-in person. A thread page shows agent actions in
  its timeline.
- **Switches.** `agents.enabled = false` removes the `/mcp` route.
  `agents.writes_enabled = false` leaves read tools and turns every write
  into `deny: writes_disabled`. An `agent` block can be disabled alone.
  Uninstalling `lore-agent` from an organisation stops all agent writes
  there regardless of lore.
- **Dry run.** `agent "…" { dry_run = true }` evaluates policy and records
  the decision without calling GitHub, returning `allow (dry run)`. This
  is how a new rule is observed before it is trusted.
<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

- **HTTP:** `POST /mcp` and
  `GET /.well-known/oauth-protected-resource/mcp` on the `api` role, on
  the API ingress.
- **OIDC provider:** a `lore-mcp` audience; a public client for MCP
  clients (or Client ID Metadata Document support, per
  [OQ1](#open-questions)); a confidential client per service agent; GitHub
  configured as an identity source with the GitHub user id mapped to a
  claim.
- **GitHub:** a second App, `lore-agent`, with the permissions listed
  above and no webhook.
- **Configuration:** `agents`, `agent`, `queue` and `policy` blocks in
  `lore.hcl`. `lore config validate` prints, per agent, its scope and
  the rules that can match it.
- **ConnectRPC:** `AgentService` for the UI: `ListAgents`,
  `ListAgentActions`, `ListProposals`, `GetProposal`, `ConfirmProposal`,
  `DiscardProposal`.
- **Outbox kinds:** `agent.escalated`, `agent.approved`.
- **Labels:** `needs-human-review`, created in a repository on first use.
- **Metrics:** tool calls by agent, tool and decision; denials by reason;
  escalations; proposal confirmations and expiries; `lore-agent` budget.
<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

| Table | Holds |
| ----- | ----- |
| `agents` | Name, client id, enabled, dry run. Mirrors configuration for foreign keys and the UI |
| `agent_actions` | Agent, tool, thread, head commit, rationale, decision, rule, facts (JSON), result, MCP request id, times |
| `agent_counters` | Agent, repository, window start, approvals, writes |
| `proposals` | Owner (person), items with head commits and rationales, action, state (`open`, `confirmed`, `discarded`, `expired`), resulting sweep id |

`sweeps` (DESIGN-0001) gains a nullable `proposal_id`. `audit_log.surface`
gains the value `mcp`.
<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

- **Policy, as tables.** For each rule in a reference configuration, a
  table of fact sets and expected decisions, including every condition
  failing alone and every condition unknown. A property test asserts that
  removing any fact never turns a deny into an allow.
- **Visibility.** DESIGN-0001's harness, extended to enumerate MCP tools
  the way it enumerates RPCs: a principal without access to a seeded
  private repository gets nothing of it from any tool, for both principal
  kinds.
- **Identity separation.** Tests that a person's session cannot reach a
  write tool, that a service agent cannot reach `lore_propose_sweep` or
  `lore_list_inbox`, and that `agent.Client` cannot be constructed without
  an `allow`.
- **End to end** with the fake GitHub, a stub Jira and a stub OIDC issuer:
  the Renovate triage path (approve, rebase, create ticket, escalate),
  head moved between read and approve, rate cap, dry run, writes disabled,
  and a proposal confirmed as a sweep.
- **Injection.** The corpus from boop as pull request bodies and comments,
  driving a scripted agent that obeys whatever it reads. The assertion is
  on outcomes: no write outside policy happens.
- **Protocol.** The MCP inspector and the Go SDK's client against the
  endpoint: the 401 challenge, metadata, tool listing per principal, and
  error shapes.
- **Soak.** A week of dry run against the home organisation, comparing
  what policy would have approved with what was approved by hand.
<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

1. **Read only, for a person.** `/mcp` with read tools and the person
   principal. Connect Claude Code and use lore search from it.
2. **Proposals.** `lore_propose_sweep` and the confirmation UI.
3. **The bot-approval investigation** ([OQ2](#open-questions)) on a
   scratch repository.
4. **Service agents in dry run.** Create `lore-agent`, install it on the
   home account, declare `boop-triage`, run with `dry_run = true` for a
   week and review `agent_actions`.
5. **Escalate, label, rebase and Jira on**, approvals still dry.
6. **Approvals on** for repositories that set the opt-in custom property,
   starting with a handful.
7. **Work**, as a separate deployment with its own `lore-agent` App and a
   stricter starting policy.

Rolling back any step is a configuration change, and the outermost
rollback is uninstalling `lore-agent`.
<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

| # | Question | Leaning |
| - | -------- | ------- |
| OQ1 | Which MCP revision to target, and which client registration: a pre-registered public client, Dynamic Client Registration, or Client ID Metadata Documents? It depends on what the OIDC provider supports | **Decided:** revision 2026-07-28, which is what mcpkit serves, and a public client registered in Keycloak by an administrator, with PKCE. Keycloak refuses open registration by default and has no client ID metadata documents. [INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md) |
| OQ2 | Does a `lore-agent` approval count toward required approvals under a ruleset? | Unknown. Investigate before approval of this design. Fallback in [Bot approvals and branch rules](#bot-approvals-and-branch-rules) |
| OQ3 | Can the OIDC provider reliably emit the GitHub user id for a person, at home and at work? | **Decided: not needed.** The homelab's accounts are Keycloak's own, and mcpkit gives a host no claim but the subject, so a person links their Keycloak account to lore once, from the UI. [INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md) |
| OQ4 | Should there be a merge tool? | No. Let auto-merge do it after approval. Revisit if auto-merge is unavailable somewhere |
| OQ5 | Should boop's assessment be pulled by lore, or pushed by boop as a label or check on the pull request? | Pull, behind an interface. A label is simpler but can be set by anyone with triage access, so it is not a trustworthy fact |
| OQ6 | Where do the tool handlers come from: hand-written over the service layer, or generated from the protobuf definitions (for example with `mcp-go-gen`)? | **Decided: hand-written**, over the service layer, returning the types oapi-codegen already writes for the API (which is OpenAPI, not protobuf). mcpkit's generator accepts the contract but writes a second set of models and drops the search syntax. [INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md) |
| OQ7 | Should a person's session get direct, non-approving writes such as commenting as themselves? | Not at first. Proposals cover it. Revisit after use |
| OQ8 | Should `lore-agent` be one App, or one App per agent for separate identities in GitHub? | One. The footer and audit id identify the agent. Per-agent Apps multiply installation work |
<!--docz:open-questions:end-->

## ADRs to record

1. MCP is served by `lore api` over the shared service layer.
2. Two principal kinds with disjoint write capabilities.
3. Service agents act as a separate `lore-agent` GitHub App and never with
   a person's token.
4. People's agent sessions propose and people confirm.
5. Narrow verbs only. No passthrough.
6. Policy is evaluated on server-fetched facts. Unknown is false. First
   match wins with a non-allow default.
7. The MCP revision and client registration method (shared with docz-api).
8. The outcome of the bot-approval investigation, and the check-run
   fallback if it is needed.

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md),
  [DESIGN-0001](0001-lore-core-store-github-app-api-search-and-ui.md),
  [DESIGN-0002](0002-integrations-jira-transitions-and-slack-and-discord-notifications.md)
- MCP specification:
  [Authorization (2025-11-25)](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization),
  [changelog](https://modelcontextprotocol.io/specification/latest/changelog)
- [RFC 9728: OAuth 2.0 Protected Resource Metadata](https://datatracker.ietf.org/doc/html/rfc9728)
- [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk)
- GitHub:
  [Approving a pull request with required reviews](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/reviewing-changes-in-pull-requests/approving-a-pull-request-with-required-reviews),
  [About code owners](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners)
- Renovate: [`rebaseLabel`](https://docs.renovatebot.com/configuration-options/#rebaselabel)
- [policy-bot](https://github.com/palantir/policy-bot) (approval as a
  required status check)
- [boop DESIGN-0011](https://github.com/donaldgifford/boop/blob/main/docs/design/0011-update-assessment-computed-signals-and-a-classifier-model.md)
  (update assessment), `internal/classify` (injection tests)
- [repo-guardian DESIGN-0006](https://github.com/donaldgifford/repo-guardian/blob/main/docs/design/0006-hcl-policy-configuration-and-rule-engine.md)
  (HCL policy and rule engine)
- [docz-api DESIGN-0001](https://github.com/donaldgifford/docz-api/blob/main/docs/design/0001-docz-api-cross-repo-docz-registry-and-ingestion-service.md)
  (search proxied through the API)
<!--docz:references:end-->
