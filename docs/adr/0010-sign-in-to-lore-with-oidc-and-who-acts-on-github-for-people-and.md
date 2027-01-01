---
id: ADR-0010
title: "Sign in to lore with OIDC, and who acts on GitHub for people and agents"
status: Proposed
author: Donald Gifford
created: 2026-12-31
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0010: Sign in to lore with OIDC, and who acts on GitHub for people and agents

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Context](#context)
  - [What is decided today](#what-is-decided-today)
  - [What has changed](#what-has-changed)
  - [Two separate questions](#two-separate-questions)
  - [GitHub facts every option rests on](#github-facts-every-option-rests-on)
- [Decision](#decision)
  - [Option A: OIDC sign-in, GitHub linked per person, agents as an App](#option-a-oidc-sign-in-github-linked-per-person-agents-as-an-app)
  - [Option B: OIDC only, and the App does everything](#option-b-oidc-only-and-the-app-does-everything)
  - [Option C: OIDC sign-in, GitHub linked for identity only](#option-c-oidc-sign-in-github-linked-for-identity-only)
  - [Supporting Data](#supporting-data)
- [Consequences](#consequences)
  - [Positive](#positive)
  - [Negative](#negative)
  - [Neutral](#neutral)
- [Alternatives Considered](#alternatives-considered)
  - [Why not option B](#why-not-option-b)
  - [Why not option C](#why-not-option-c)
  - [Keep ADR-0003 and add agents beside it](#keep-adr-0003-and-add-agents-beside-it)
  - [An OAuth App for agents](#an-oauth-app-for-agents)
  - [One GitHub App per agent](#one-github-app-per-agent)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

lore is to become the place people and agents review, approve and merge pull requests, with its own merge queue. That needs two answers lore does not have today: how a person or an agent proves who they are to lore, and which GitHub identity an approval or a merge is made with. This ADR sets out three options. Option A was chosen on 2027-01-01. The status stays Proposed until the GitHub behaviours it rests on have been checked.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

### What is decided today

- [ADR-0003](0003-sign-in-by-authorising-the-github-app.md): a person signs in to lore by authorising the `lore` GitHub App. There is no other identity provider. It was chosen because an OIDC identity "says who someone is but not what GitHub lets them see or do, and mapping one identity to the other is a table that can be wrong".
- [ADR-0004](0004-visibility-as-a-cached-per-person-repository-set.md): what a person may see is what GitHub lists for their own token.
- [ADR-0005](0005-writes-to-github-only-with-the-acting-persons-token.md): lore writes to GitHub only as a signed-in person, with that person's token. It names the cost: "there is no background automation that writes". It rejected "act as the App, recording who asked".
- [DESIGN-0003](../design/0003-mcp-gateway-agent-identity-policy-and-tools.md), still a Draft, already brings an OIDC provider in for MCP. A service agent presents a client-credentials token and writes as a second App, `lore-agent`. A person's agent session may only propose. It gives `lore-agent` no Contents write and says "let auto-merge do it".

### What has changed

Stated on 2026-12-31:

1. People **and agents** approve and merge through lore. The MCP interface is being built for the agents now.
2. GitHub's auto-merge is not wanted. lore will have its own merge queue that knows how the work is organised in docz documents: an IMPL with one pull request per phase is accepted, and its pull requests merge in order.
3. The queue should be able to repair a conflict that comes up while it runs.

Three things in the decisions above do not survive that:

- A queue that merges nine pull requests after someone accepts an IMPL is background automation that writes.
- An agent that merges needs an identity with Contents write, which no App of lore's has ([INV-0003](../investigation/0003-an-approval-that-does-not-show-on-return-and-merging-from-lore.md), [#28](https://github.com/donaldgifford/lore/issues/28)).
- An agent cannot sign in the way ADR-0003 says anyone signs in.

### Two separate questions

The options differ on each of these, and they are easier to weigh apart.

1. **Who are you to lore?** How a person or an agent authenticates to the API, the UI and `/mcp`.
2. **Who are you on GitHub?** Which credential an approval, a merge or a push is made with, and so whose name GitHub shows and whose permissions it enforces.

### GitHub facts every option rests on

Stated from GitHub's documentation and from what lore already does. The ones marked *unverified* are in [Supporting Data](#supporting-data).

- **An OAuth App cannot act as itself.** It only ever holds tokens of users who authorised it. There is no client-credentials grant that makes an OAuth App an actor. An agent that is not a person therefore needs a **GitHub App**, which has an installation token and appears as `name[bot]`.
- **A GitHub App can act two ways**: as itself with an installation token, and as a person with a user access token. lore already does both with the `lore` App (read as the installation, write as the person).
- **A user access token is the intersection** of the App's permissions and the person's. GitHub enforces the person's access on every call.
- **Nobody approves their own pull request.** GitHub refuses it for a person and for an App alike.
- **Whether an App's approval counts** toward a required approval or a code-owner review is not settled (DESIGN-0003 OQ2). *Unverified.*

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

**Option A**, chosen on 2027-01-01, with one rule for who acts when the work is not done at once.

### Option A: OIDC sign-in, GitHub linked per person, agents as an App

*Who are you to lore?* Everyone authenticates with the OIDC provider.

- A person signs in to lore with OIDC (authorisation code with PKCE). The session is lore's, keyed on issuer and subject.
- Once signed in, the person **connects GitHub**: the same App user-authorisation flow lore runs today, now a second step instead of the sign-in. lore stores the link from the OIDC subject to the GitHub user and keeps the sealed token as now.
- A service agent authenticates with client credentials, and later with a workload identity, and maps to an `agent` block in `lore.hcl` as DESIGN-0003 has it.

*Who are you on GitHub?*

- A person acting in the UI acts as themselves, with their own token. ADR-0004 and ADR-0005 hold unchanged for people.
- A person's own agent session is that person. Claude Code on their machine, connected to `/mcp` with their OIDC token, is told by them to approve or merge, and lore does it with their linked GitHub token. The audit row names the person and the surface `mcp`. This withdraws DESIGN-0003's rule that such a session may only propose.
- A service agent, which has no person behind it, acts as the `lore-agent` App. Its approvals and merges appear as `lore-agent[bot]`, with a footer naming the agent and the audit id.
- **The rule for everything else: a person's decision is carried out as that person, and a change lore makes by itself is made as `lore-agent`.** The history of a repository should show who actually approved and who actually wrote each commit.

Applied to the merge queue:

- A queue a person starts, in the UI or through their agent session, merges each pull request with that person's token when its turn comes. GitHub shows them as the one who merged, and enforces their permissions at that moment.
- A conflict repair is a commit lore wrote. It is pushed as `lore-agent`, and is never made in a person's name.
- A repair moves the head, and a person's approval and their instruction to merge were for the head they saw (ADR-0005). The queue stops at a repaired pull request until the person has looked at it.
- If the person's token is revoked or expires part way through, the queue stops and says so. It does not fall back to another identity.
- A queue a service agent starts is `lore-agent`'s throughout.

This is the shape Backstage uses: sign-in is one provider, and GitHub is a separate per-person authorisation used for what is done in that person's name.

### Option B: OIDC only, and the App does everything

*Who are you to lore?* As option A, without the GitHub link. No person's GitHub token is stored.

*Who are you on GitHub?* Always an App. A person or an agent asks lore for an approval or a merge. lore records "agent-1234 asked to merge owner/repo#123" and the App performs it.

This is the alternative ADR-0005 rejected, and the reasons it gave still apply. See [Alternatives Considered](#why-not-option-b).

### Option C: OIDC sign-in, GitHub linked for identity only

A middle path. A person links their GitHub account once so lore knows which GitHub user they are, and lore keeps **no token** afterwards. Every write is made by the App, as in option B. What the person may see is answered by asking GitHub, as the App, what that user's permission on each repository is.

### Supporting Data

Already observed:

- The App's user token acts as the authorising person, expires in 8 hours and refreshes for about 6 months ([INV-0001](../investigation/0001-github-behaviours-lore-rests-on-and-the-size-of-the-backlog.md)).
- An approval sent through lore with a person's token is that person's approval on GitHub, in daily use since 2026-12-15.

To verify before this ADR is accepted, on a scratch repository:

1. Does a `lore-agent` approval satisfy a ruleset's required approval? Does it satisfy a code-owner requirement? (DESIGN-0003 OQ2.)
2. Can `lore-agent` merge on a protected branch, and what does a ruleset need to allow it?
3. If `lore-agent` pushes a conflict fix to a branch, can it still approve that pull request under "require approval of the most recent push"?
4. Does raising the `lore` App to Contents write require each person to authorise again?
5. Can the OIDC provider be the same one, with the same subject, for the UI and for `/mcp`, at home and at work?

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

Of option A, as proposed.

<!--docz:positive:start-->
### Positive

- A person's approval stays a person's approval. Branch protection, required reviews and CODEOWNERS keep meaning what they mean on GitHub, and lore still decides no one's permissions
- People and agents authenticate to lore the same way, so the UI, the API and `/mcp` share one identity. DESIGN-0003's need for the provider to emit a GitHub user id as a claim (its OQ3) goes away: the link is stored by lore
- Someone can use lore before connecting GitHub, or without it, for whatever needs no GitHub identity
- A repository's history shows the person who approved and merged, and shows `lore-agent` only for commits lore wrote
- A queue a person starts needs no App with write access to merge: their own token does it
- Signing in no longer depends on GitHub being up

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- It is the most to build: an OIDC flow in the BFF, a table linking subjects to GitHub users, a connect and disconnect step, and a migration for the people signed in today
- The link is the table ADR-0003 warned about. It is made safe by never being typed in: it is written only when the person completes GitHub's own authorisation while signed in
- Two identities per person means two things to revoke. Disabling someone at the provider must also stop lore using their stored GitHub token
- `lore-agent` needs Contents write to repair conflicts, and to merge for service agents, which DESIGN-0003 withheld on purpose. An App that can push is a larger thing to guard than one that can only review
- A queue depends on its owner's token for as long as it runs. A revoked or expired token stops it, and someone has to take it over
- A repaired pull request waits for a person, so a queue with conflicts does not finish unattended
- A person's agent session reads text from pull requests, which anyone can write, and can now act with that person's full GitHub access. DESIGN-0003 kept such sessions to proposals for this reason. What replaces that protection has to be designed: at the least, every action pinned to a head commit and marked in the audit log as made through `mcp`
- If an App's approval does not count toward required reviews, agents can merge only what needs no approval or what a person approved

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- ADR-0003 is superseded. ADR-0005 is amended: it holds for people, including for what they queue, and gains `lore-agent` for service agents and for commits lore writes
- DESIGN-0003 changes in four places: a person's agent session acts as the person instead of proposing, `lore-agent` gets Contents write, there is a merge tool, and "let auto-merge do it" is withdrawn
- A pull request opened under a person's own account, by them or by an agent using their git credentials, cannot be approved by that person. For those, the approval has to be `lore-agent`'s or not required at all. This is true of every option
- The allow-list in `lore.hcl` that decides who may sign in becomes the provider's job
- The merge queue itself, and how it orders pull requests from docz documents, is a design of its own. This ADR only settles who it acts as, and that it stops where a person has to look

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

### Why not option B

The least to build on the identity side: no GitHub link, no per-person tokens, and no refresh handling. One actor for people, agents and the queue.

What it costs:

- **lore becomes the authority on who may see and do what.** Today GitHub answers both through the person's token. Without it lore needs its own model of which repositories each person may read and act on, from provider groups or a table. ADR-0004 rejected deriving access as "wrong in ways that leak". At home, with one person who can see everything, this costs nothing. At work it is an access-control system to build and keep right.
- **A person's approval is not theirs on GitHub.** Every review is `lore[bot]`'s. It does not satisfy a code-owner requirement, and whether it counts toward required approvals at all is unverified. A rule such as "two people must approve" cannot be met through lore.
- **One App can approve anything it did not author**, on anyone's say-so inside lore. A bug or a compromised session in lore approves and merges as an identity with write access everywhere it is installed.
- **GitHub's own record names a bot.** Who asked is only in lore's audit log.

It is the right fallback if the link step in option A proves unworkable with the work identity provider. It is also what option A already does for service agents and for the commits lore writes, so choosing A does not close it off.

### Why not option C

It keeps what is wrong with option B on GitHub's side (every approval is a bot's) while still needing the link step that is option A's main cost. Its one gain is that lore holds no long-lived person tokens. Visibility by asking GitHub for each person's permission on each repository is a request per person per repository, where ADR-0004 needs a handful per person.

Worth choosing only if storing people's refresh tokens becomes unacceptable.

### Keep ADR-0003 and add agents beside it

People keep signing in with GitHub, and agents get the OIDC provider and `lore-agent`, as DESIGN-0003 describes today. Nothing changes for people and there is no migration.

It leaves two unrelated sign-in systems, keeps DESIGN-0003's awkward requirement that the provider emit a GitHub user id for a person's MCP session, and still needs the rule above for the merge queue. It is option A without the part that makes people and agents the same kind of caller. It is a reasonable first stage of A, not a different end.

### An OAuth App for agents

Not possible: an OAuth App has no identity of its own to act with. It could only act as some person, which is the thing an agent must not do.

### One GitHub App per agent

Each agent would show under its own name on GitHub. It multiplies installation and key handling by the number of agents. DESIGN-0003 OQ8 leans against it, and the footer and audit id already name the agent.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [ADR-0003](0003-sign-in-by-authorising-the-github-app.md): sign-in by authorising the GitHub App, which this would supersede
- [ADR-0004](0004-visibility-as-a-cached-per-person-repository-set.md): visibility from the person's own token
- [ADR-0005](0005-writes-to-github-only-with-the-acting-persons-token.md): writes only with the acting person's token, which this would amend
- [DESIGN-0003](../design/0003-mcp-gateway-agent-identity-policy-and-tools.md): principals, `lore-agent`, and bot approvals
- [INV-0003](../investigation/0003-an-approval-that-does-not-show-on-return-and-merging-from-lore.md): what a merge from lore takes
- [INV-0004](../investigation/0004-lore-as-the-first-consumer-of-mcpkit-an-mcp-endpoint-over-search.md): the MCP endpoint
- [#28](https://github.com/donaldgifford/lore/issues/28): merge a pull request from the review screen
- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md): Rule 1 and Rule 2
- GitHub: [Differences between GitHub Apps and OAuth apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/differences-between-github-apps-and-oauth-apps)
- Backstage: [GitHub authentication provider](https://backstage.io/docs/auth/github/provider)

<!--docz:references:end-->
