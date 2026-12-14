---
id: INV-0001
title: "GitHub behaviours lore rests on and the size of the backlog"
status: In Progress
author: Donald Gifford
created: 2026-12-12
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0001: GitHub behaviours lore rests on and the size of the backlog

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Observation 1: the listing covers public and private repositories the person owns](#observation-1-the-listing-covers-public-and-private-repositories-the-person-owns)
  - [Observation 2: a full refresh is 4 requests and about 3 seconds](#observation-2-a-full-refresh-is-4-requests-and-about-3-seconds)
  - [Observation 3: user tokens expire as the design assumes](#observation-3-user-tokens-expire-as-the-design-assumes)
  - [Observation 4: an organisation permission does not appear on a personal installation](#observation-4-an-organisation-permission-does-not-appear-on-a-personal-installation)
  - [Observation 5: the backlog](#observation-5-the-backlog)
  - [Not yet observed](#not-yet-observed)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Five questions from Phase 1 of IMPL-0001, each of which DESIGN-0001
assumes an answer to:

1. With a user access token, what do `GET /user/installations` and
   `GET /user/installations/{id}/repositories` list for a private
   repository, a public repository the person owns, and a public
   repository they have no role on?
2. How many requests and how long does that listing take?
3. How does GitHub attribute a review submitted with a user access token,
   and does it count toward a required approval?
4. Can a GitHub user who should not have access authorise the App while
   it is private to the owning account?
5. How big is the backlog: open pull requests waiting on one person, the
   share opened by bots, and the number of threads to backfill?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

1. The endpoint lists repositories the person has an explicit role on,
   public or private, and not public repositories they can merely read.
2. A handful of requests, at 100 repositories per page.
3. The review is attributed to the person, shown as made through the App,
   and counts as theirs.
4. Anyone can authorise a private App's user flow, but gets a token that
   lists no installations.
5. Bots are a large share of the open pull requests.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

DESIGN-0001's visibility model, its sign-in gate and RFC-0001's Supporting
Data table all rest on behaviour that had not been checked against the
real API. IMPL-0001 makes each a Phase 1 spike so that a wrong assumption
changes the design before code depends on it.

**Triggered by:** [IMPL-0001](../impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md),
Phase 1

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Create the GitHub App and authorise it once as `donaldgifford` to get
   a user access token.
2. Call the two listing endpoints with that token, page through every
   repository, and count by visibility. Time the whole refresh.
3. Count the backlog with the search API, scoped to `user:donaldgifford`.
4. Repeat the listing as a second account with partial access, and try to
   authorise the App as an account with none.
5. Submit one review with the user token on an agreed pull request and
   read back how GitHub shows it.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| GitHub App | `lore-fartlab-dev`, id 6190074, private, owned by `donaldgifford` |
| Installation | `donaldgifford`, all repositories |
| Permissions | Metadata, Contents, Checks and Commit statuses read; Pull requests and Issues read and write; organisation Members read |
| Secrets | 1Password item `lore-fartlab-dev` in the `homelab` vault |
| REST API version | `2022-11-28` |
| Date measured | 2026-12-12 |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Observation 1: the listing covers public and private repositories the person owns

As `donaldgifford`, `GET /user/installations` returned one installation.
`GET /user/installations/{id}/repositories` returned `total_count: 216`
and listed all 216: 128 public and 88 private, the same counts as
`GET /user/repos?affiliation=owner`. Forks (21) and archived repositories
(17) are included, so the `scope` filters in `lore.hcl` have to remove
them.

Every repository carried a `permissions` object with five keys:
`admin`, `maintain`, `push`, `triage` and `pull`. DESIGN-0001 names three
(`pull`, `push`, `admin`). The store should keep all five.

The case that decides the public-repository rule, a public repository the
person has no role on, cannot be produced with one account. **Deferred -
human required:** it needs a second GitHub account.

### Observation 2: a full refresh is 4 requests and about 3 seconds

One request for installations and three pages of repositories, 3.09 s in
total from a home connection, sequentially. The calls count against the
person's own limit of 5,000 an hour, not the installation's. A refresh
every 10 minutes for one person is 24 requests an hour.

### Observation 3: user tokens expire as the design assumes

The code exchange returned an access token with `expires_in: 28800`
(8 hours) and a refresh token with `refresh_token_expires_in: 15724800`
(about 6 months). `scope` was empty, as expected for a GitHub App.
`GET /user` with the token returned the authorising person.

### Observation 4: an organisation permission does not appear on a personal installation

The App declares organisation Members read. The installation on a
personal account lists the six repository permissions and not that one,
while still listing all fifteen subscribed events. Team and membership
data will only arrive from an organisation installation.

### Observation 5: the backlog

Scoped to `user:donaldgifford`:

| Measure | Count |
| ------- | ----- |
| Open pull requests with a review requested from the person | 167 |
| Open pull requests | 668 |
| Of those, opened by Dependabot | 260 |
| Of those, opened by Renovate | 8 |
| Of those, opened by the person | 49 |
| All pull requests | 3,552 |
| Of those, opened by Dependabot or Renovate | 770 |
| All issues | 348 |
| Pull requests updated since 2026-01-01 | 3,186 |

Bots opened 268 of the 668 open pull requests, 40 per cent. The backfill
is about 3,900 threads.

### Not yet observed

- **Review attribution and required approvals (question 3). Deferred -
  human required.** It writes a review to a real pull request, and whether
  it counts toward a required approval needs a second account, since
  GitHub does not let an author approve their own pull request.
- **Authorising a private App as an outsider (question 4). Deferred -
  human required.** It needs a GitHub account with no access.
- Time and clicks for ten approvals by hand, and a week of webhook volume,
  from RFC-0001's table.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** Inconclusive. Questions 2 and 5 are answered, question 1 in
part, and questions 3 and 4 wait on a second GitHub account.

Nothing observed contradicts DESIGN-0001. Two details differ: GitHub
returns five permission levels where the design lists three, and
organisation permissions are absent from a personal installation.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Keep the visibility design in ADR-0004 as it is. Its cost is measured
  and small.
- Store all five permission keys in `user_repo_access`.
- Do not build team review requests around the home account. They can
  only be exercised against an organisation installation.
- Sweeps should open IMPL-0002 ahead of search: 40 per cent of the open
  queue is bot pull requests, which is the case IMPL-0001 open question
  12 named.
- Backfill needs no special handling at about 3,900 threads.
- Run the three deferred checks before Phase 5 is called complete, and
  set this investigation to Concluded then.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [IMPL-0001](../impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md)
- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md)
- [RFC-0001](../rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md),
  Supporting Data
- [List repositories accessible to the user access token](https://docs.github.com/en/rest/apps/installations#list-repositories-accessible-to-the-user-access-token)

<!--docz:references:end-->
