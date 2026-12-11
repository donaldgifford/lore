---
id: RFC-0001
title: "lore: one review and history surface across GitHub orgs"
status: Draft
author: Donald Gifford
created: 2026-12-11
---

<!-- markdownlint-disable-file MD025 MD041 -->

# RFC-0001: lore: one review and history surface across GitHub orgs

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Problem Statement](#problem-statement)
  - [Supporting Data](#supporting-data)
- [Proposed Solution](#proposed-solution)
  - [What it is](#what-it-is)
  - [The two rules everything else follows from](#the-two-rules-everything-else-follows-from)
  - [What gets written next](#what-gets-written-next)
- [Alternatives Considered](#alternatives-considered)
  - [Run nixlore's stack against several organisations](#run-nixlores-stack-against-several-organisations)
  - [Extend boop](#extend-boop)
  - [Two applications, archive and dashboard](#two-applications-archive-and-dashboard)
  - [Sign people in with the existing OIDC provider](#sign-people-in-with-the-existing-oidc-provider)
  - [Let agents act with a person's authorisation](#let-agents-act-with-a-persons-authorisation)
  - [Use Atlassian smart commits for Jira transitions](#use-atlassian-smart-commits-for-jira-transitions)
  - [Do nothing](#do-nothing)
- [Risks and Mitigations](#risks-and-mitigations)
- [Success Criteria](#success-criteria)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

Build `lore`, a service that keeps a searchable record of every pull request
and issue across one or more GitHub organisations and puts a review workflow
on top of it: a per-person inbox, a fast diff review screen, bulk approve and
close, Jira and chat integration, and an MCP endpoint that lets agents read
the same record and act under a server-side policy. A person only ever sees
what GitHub lets them see, and everything a person does through lore is done
with their own GitHub authorisation, so GitHub records them as the actor.
The ask is agreement on that shape and on the two rules in
[Proposed Solution](#proposed-solution), so that the three design documents
this RFC spawns can be reviewed against them.
<!--docz:summary:end-->

<!--docz:problem:start-->
## Problem Statement

Pull requests and issues are the working record of an engineering
organisation, and GitHub shows that record one repository at a time.

- **There is no cross-repository view that is also a workspace.** GitHub's
  own pull request search spans repositories, but it is a list of links.
  Acting on forty Renovate pull requests means opening forty pages, and each
  approval is several clicks and page loads.
- **"What is waiting on me" has no single answer** when a person works
  across several organisations, some with every repository in scope and some
  with a handful.
- **History is hard to search by what changed.** Finding every pull request
  that touched a path, across repositories, is not something the GitHub UI
  does well. [nixlore](https://nixlore.exe.xyz/) and
  [Maintainer Mode](https://maintainermode.org/) show how useful that view
  is for a single large repository. Neither is built for several
  organisations or for private repositories with per-person access.
- **Merge and review events get piped into chat channels and become noise.**
  The people who must act are not told directly, and everyone else is told
  too much.
- **Jira state lags the code.** Where teams put a Jira key in the pull
  request title, the Atlassian GitHub integration links the two, but the
  ticket still has to be moved by hand when the pull request merges.
- **Agents have no safe way to take part.** boop already opens, assesses and
  prioritises Renovate pull requests. The step after that, an agent that
  approves the safe ones and hands the rest to a person, needs GitHub, Jira
  and Slack credentials today. Giving those to an agent is the thing the
  sandbox work is trying to avoid.

### Supporting Data

The inspiration sites show the read side is tractable at a much larger scale
than this needs: nixlore lists about 106,000 threads for one repository.

This RFC is a Draft and the local numbers have not been collected yet. They
are needed before it moves to Proposed, and each is one command:

| Question | How to measure |
| -------- | -------------- |
| Open pull requests waiting on one person | `gh search prs --review-requested=@me --state=open --json repository,number \| jq length` |
| Open pull requests per organisation | `gh search prs --owner=<org> --state=open --limit 1000 --json number \| jq length` |
| Share of those opened by bots | the same query with `--app=renovate` or `--app=boop-bot` |
| Total threads to backfill | `gh api graphql` with `search(type: ISSUE, query: "org:<org>") { issueCount }` |
| Clicks and time for one approval today | time ten approvals by hand in the GitHub UI |
| Webhook volume | the App's delivery log over a week, once the App exists |

`gh search` returns at most 1,000 results per query, so a large organisation
needs the GraphQL `issueCount` for totals. The last two rows size the
ingestion design. The first three decide how much of the value is bulk
review of bot pull requests and how much is the inbox.
<!--docz:problem:end-->

<!--docz:proposal:start-->
## Proposed Solution

### What it is

One application, `lore`, with one store and four surfaces over it:

1. **The record.** Every pull request, issue, review and comment in the
   repositories lore is scoped to, kept current from GitHub webhooks and
   searchable by text, author, label, state, repository, organisation and
   changed path. The look and the data shown follow nixlore and Maintainer
   Mode. The mailing-list machinery behind nixlore is not part of this.
2. **The inbox and the review screen.** Per person: pull requests they
   opened and what each is waiting for, pull requests waiting on their
   review, and what they recently merged or closed. From any list, a
   keyboard-driven review screen renders the diff, takes comments and moves
   to the next pull request without leaving the page. A selection of pull
   requests can be approved or closed in one sweep.
3. **Integrations.** Jira: keys found in titles are shown with their status,
   and a closing phrase in a merged pull request moves the ticket. Slack and
   Discord: the person who must act is told directly, and channels get only
   what an administrator routed to them.
4. **An MCP endpoint for agents.** The same search and read surface, plus a
   small set of write verbs that a server-side policy allows or denies. The
   agent holds a short-lived lore token and no GitHub, Jira or chat
   credential.

Scope is set in two places. The GitHub App installation decides which
organisations and repositories lore can reach at all. A lore configuration
file narrows that per organisation, for example every repository in one
organisation and three named repositories in another.

It is one application and not a "lore app" plus a "dashboard app", because
both are views of the same ingested data and splitting them would mean
ingesting GitHub twice. The line that does matter is inside it, between
reading and acting.

### The two rules everything else follows from

**Rule 1: a person sees what GitHub lets them see, and no more.** lore's own
store holds data from every scoped repository, so every read, search hit,
count and notification is filtered by the set of repositories the signed-in
person can access on GitHub. A repository outside that set does not exist as
far as that person can tell.

**Rule 2: an action carries the identity of whoever decided it.**

- A person's approval, comment or close is made with that person's own
  GitHub authorisation. GitHub shows them as the reviewer. lore's own
  credentials never approve on a person's behalf.
- An agent's action is made as a separate bot identity that is visibly a
  bot. An agent never uses a person's authorisation. When an agent thinks a
  person should approve something, it proposes and the person confirms.

Rule 2 is what makes bulk approval and agent approval defensible in an
audit: a human approval always means a human chose it, and a bot approval is
always labelled as one.

### What gets written next

This RFC records the problem and the accepted shape. The technical design is
in three documents, and the decisions they make are recorded as ADRs.

| Document | Covers |
| -------- | ------ |
| [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md) | The store, the GitHub App, ingestion, per-person access, the API, search and the UI, including review and sweeps |
| [DESIGN-0002](../design/0002-integrations-jira-transitions-and-slack-and-discord-notifications.md) | Jira keys and transitions, Slack and Discord notifications, identity mapping and routing. Builds on DESIGN-0001 |
| [DESIGN-0003](../design/0003-mcp-gateway-agent-identity-policy-and-tools.md) | The MCP endpoint, agent identity, the policy that gates agent writes and the tool list. Builds on both |

The intended order of delivery is the record and inbox, then the review
screen, then sweeps, then integrations, then the MCP endpoint. Each step is
useful without the next.
<!--docz:proposal:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Run nixlore's stack against several organisations

nixlore converts
GitHub threads to email and archives them with public-inbox, and the whole
archive can be cloned. That is its appeal for a public repository and the
reason it cannot be used here: a cloneable archive cannot hide a private
repository from one person and show it to another, and it has no place for
the inbox or for actions. The UI is the inspiration, not the storage.

### Extend boop

boop already has an event store, a pull request inventory
and a UI. Its subject is Renovate: runs, updates, findings. Putting every
human pull request, a review tool and Jira into it would bury that. lore and
boop stay separate services, share code through `donaldgifford/x`, and boop
becomes a client of lore's MCP endpoint for acting on the pull requests it
opens.

### Two applications, archive and dashboard

Rejected above: one ingestion,
one store, one access model. A split would duplicate all three.

### Sign people in with the existing OIDC provider

Map groups to organisations, as boop and repo-guardian do. That gives organisation-level
visibility, not repository-level, and it gives lore no way to act as the
person. GitHub has to be the source of both, so people authorise the lore
GitHub App directly.

### Let agents act with a person's authorisation

Simplest to build, and it
would make an agent's approval indistinguishable from a human's. Rejected by
Rule 2.

### Use Atlassian smart commits for Jira transitions

They work from commit
messages, need the committer's email to match a Jira user, and name a
transition per workflow. A closing phrase in the pull request, resolved by
lore against each project's workflow, covers squash merges and bot authors
and keeps the mapping in one place.

### Do nothing

Use GitHub search, saved filters and notifications. This is
the current state and the cost is in the Problem Statement. It also leaves
the agent credential problem untouched.
<!--docz:alternatives:end-->

<!--docz:risks:start-->
## Risks and Mitigations

| Risk | Impact | Likelihood | Mitigation |
| ---- | ------ | ---------- | ---------- |
| A private repository's data reaches someone without access, through search, counts or a notification | High | Medium | Rule 1 is enforced in one middleware and one search filter, not per handler. Every endpoint is covered by a test that asserts a second user sees nothing. Notifications check the recipient's access before sending |
| Bulk approval becomes a rubber stamp | High | Medium | A sweep shows what will be approved and pins each approval to the commit the person saw. Pull requests that changed since are skipped. Sweeps are logged per item. Policy can limit which pull requests are sweepable |
| An agent approves something it should not | High | Medium | Agents act only through policy-gated verbs as a bot identity. Policy is evaluated on facts lore fetched, never on what the agent says. Text from pull requests is treated as untrusted input. One switch turns agent writes off |
| A bot approval does not count toward required reviews, or cannot satisfy CODEOWNERS | Medium | High | Verify on a scratch repository before DESIGN-0003 is approved. Pull requests on paths that need a code owner are always handed to a person |
| GitHub rate limits stall ingestion or sweeps | Medium | Medium | Reuse the installation budget workflow from boop and repo-guardian. Sweeps are paced, durable and resumable |
| lore stores people's GitHub authorisations | High | Low | Tokens expire in hours and are refreshed. They are encrypted at rest with a key lore's database does not hold, and removed when the person revokes the App |
| lore's store becomes a second copy of private discussion and code | Medium | High | Comment text is stored because search needs it. Diffs are fetched on demand and not kept. Scope configuration decides what is ingested at all |
| The work at home does not transfer to work, where SAML SSO and an enterprise-owned App apply | Medium | Medium | Called out as open questions in DESIGN-0001. Nothing in the design assumes a personal account |
| Scope: four surfaces in one application | Medium | High | Delivery order above. Each design document stands alone, and the later two can be deferred without changing the first |
<!--docz:risks:end-->

<!--docz:criteria:start-->
## Success Criteria

- One page answers "what is waiting on me" across every scoped organisation,
  and its contents match GitHub's own `review-requested:@me` search.
- Reviewing and approving a pull request from the queue takes one keystroke
  after reading the diff, and the next pull request is on screen without a
  page load.
- Twenty Renovate pull requests can be approved in one sweep, and each shows
  in GitHub as approved by the person, at the commit they saw.
- A second account without access to a private repository cannot find any
  trace of it through the UI, the API, search or the MCP endpoint.
- Search by changed path returns matching pull requests across repositories.
- A merged pull request containing a closing phrase moves its Jira ticket
  without anyone touching Jira, or says why it could not.
- An agent run can triage a batch of Renovate pull requests end to end
  holding only a lore token, and every write it made is in the audit log
  with the policy rule that allowed it.
- A webhook outage of an hour is repaired without a manual resync.
<!--docz:criteria:end-->

<!--docz:references:start-->
## References

- [nixlore](https://nixlore.exe.xyz/) and its source,
  [fzakaria/nixlore](https://github.com/fzakaria/nixlore)
- [Maintainer Mode](https://maintainermode.org/) and its source,
  [numtide/maintainermode](https://github.com/numtide/maintainermode)
- [Diffs, from Pierre](https://diffs.com/docs) (`@pierre/diffs`)
- GitHub:
  [Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)
- [boop RFC-0001](https://github.com/donaldgifford/boop/blob/main/docs/rfc/0001-boopd-run-renovate-per-repository-on-temporal.md) and
  [boop DESIGN-0004](https://github.com/donaldgifford/boop/blob/main/docs/design/0004-boopd-api-and-management-ui-event-store-pr-inventory-and-estate.md)
  (event store, pull request inventory, UI)
- [boop ADR-0007](https://github.com/donaldgifford/boop/blob/main/docs/adr/0007-share-code-through-x-after-the-spike.md)
  (shared code through `donaldgifford/x`)
- [docz-api DESIGN-0001](https://github.com/donaldgifford/docz-api/blob/main/docs/design/0001-docz-api-cross-repo-docz-registry-and-ingestion-service.md)
  (ingestion, authorisation seam, Meilisearch)
- [repo-guardian DESIGN-0006](https://github.com/donaldgifford/repo-guardian/blob/main/docs/design/0006-hcl-policy-configuration-and-rule-engine.md)
  (HCL policy and rule engine)
<!--docz:references:end-->
