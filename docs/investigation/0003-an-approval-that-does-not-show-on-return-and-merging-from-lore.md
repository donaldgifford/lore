---
id: INV-0003
title: "An approval that does not show on return, and merging from lore"
status: Concluded
author: Donald Gifford
created: 2026-12-31
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0003: An approval that does not show on return, and merging from lore

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Observation 1: the approval is sent, once, and recorded](#observation-1-the-approval-is-sent-once-and-recorded)
  - [Observation 2: "Approved on GitHub" lives only in the mounted component](#observation-2-approved-on-github-lives-only-in-the-mounted-component)
  - [Observation 3: the pull request is not read again after a review](#observation-3-the-pull-request-is-not-read-again-after-a-review)
  - [Observation 4: no field of Pull says what the caller's own review is](#observation-4-no-field-of-pull-says-what-the-callers-own-review-is)
  - [Observation 5: the reproduction, and a second approval](#observation-5-the-reproduction-and-a-second-approval)
  - [Observation 6: the queue keeping its place is intended](#observation-6-the-queue-keeping-its-place-is-intended)
  - [Observation 7: what lore has for a merge today](#observation-7-what-lore-has-for-a-merge-today)
  - [Observation 8: how a merge would fit](#observation-8-how-a-merge-would-fit)
  - [Not yet observed](#not-yet-observed)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
  - [Fix the approval, first and separately](#fix-the-approval-first-and-separately)
  - [Then merge, as its own piece of work](#then-merge-as-its-own-piece-of-work)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Two questions about the review screen.

1. Pressing `a a` approves a pull request on GitHub. Moving to the next
   pull request and back (`j`, then `k`) shows it as not approved. Why,
   and what has to change for the screen to say what GitHub says?
2. What would it take for lore to merge a pull request once it is
   approved, and should it?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

1. The approval is sent and GitHub takes it. The screen forgets: "Approved
   on GitHub" is state held by the mounted component, and nothing the API
   answers afterwards says that the person signed in has reviewed.
2. Merging fits the path a review already takes (audit row, the person's
   token, a hint to the worker), and the cost is outside the code: the
   App needs Contents write, which DESIGN-0001 declined in OQ6.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

lore is in daily use for review. An approval that appears to be lost makes
the screen untrustworthy for the one thing it is for, and it invites a
second approval of the same commit. Merging is the step that follows an
approval, and today it means leaving for GitHub every time.

**Triggered by:** use of the review screen after IMPL-0001 closed.
DESIGN-0001 OQ6 ("Should lore merge pull requests?") was answered "not in
the first version".

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Read the approve path end to end: the key handler and submit hook in
   the SPA, `submitReview` in the API, `Review.SubmitReview` in the
   service, `act.Client.CreateReview`, and the hint that asks the worker
   to read the thread.
2. Read what the screen is given when it opens a pull request again: the
   `Pull` schema, the query that fills it, and where `review_decision`
   comes from.
3. Reproduce the report in a throwaway `bun test` against the SPA's fake
   API: approve, `j`, `k`, and look at the panel and at the requests made.
4. Read what a merge would touch: the App's permissions, the two GitHub
   clients, how GitHub's refusals are classified, and what the store
   already knows about a pull request's mergeability.

Nothing here was run against GitHub itself. What is said about GitHub's
merge endpoint is from its documentation as remembered, and is listed
under [Not yet observed](#not-yet-observed).

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| lore | `main` at `5e16cab` |
| Reproduction | `bun test`, `ui/web` with `ui/web/testing/api.ts` as the API |
| GitHub | Not called |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Observation 1: the approval is sent, once, and recorded

`a` is bound in `ui/web/src/views/review.tsx` to `press("APPROVE")`.
`useConfirm` (`ui/web/src/review/submit.ts`) arms on the first press and
calls `submit` on the second. `submit` posts
`/repos/{owner}/{repo}/pulls/{number}/reviews` with the head commit on
screen.

`Review.SubmitReview` (`internal/service/act.go`) writes the audit row,
checks the head has not moved, calls `act.Client.CreateReview` with the
person's token, completes the audit row, clears the draft and hints the
thread's `SyncThread` with `Acted` set, which skips the debounce. This
matches the report: the pull request is approved on GitHub.

The existing test "a twice approves" covers this, and passes.

### Observation 2: "Approved on GitHub" lives only in the mounted component

The panel shows `SentPanel` when `submission.status === "sent"`.
`submission` is `useState` inside `useSubmit`, which is called from `Body`.
`ReviewView` renders `<Review key={item.id} …>`, so moving to another pull
request unmounts `Body` and coming back mounts a new one, with
`submission` at `{ status: "writing" }`.

Nothing else holds the fact. The same loss follows a page reload, or
opening the pull request from the inbox or on another machine.

### Observation 3: the pull request is not read again after a review

After a review is sent `useSubmit` invalidates `inboxKeys.all` and
`reviewKeys.comments(ref)`, at once and again after 1.5 and 5 seconds. It
does not invalidate `reviewKeys.pull(ref)`. The header's query has the
default `staleTime` of 30 seconds (`ui/web/src/api/query.ts`), so a return
within that time is answered from the cache without a request.

### Observation 4: no field of `Pull` says what the caller's own review is

Reading the pull request again would not help. `Pull` in
`api/openapi.yaml` carries `review_decision` and nothing about the person
asking. `GetPullByName` (`internal/store/queries/review.sql`) selects
`p.review_decision` and no row of `entries`.

`review_decision` is GitHub's `reviewDecision`, read in
`internal/github/read/graphql.go`. It is the branch's verdict, not a
person's review, and GitHub answers null for a repository whose branch
asks for no review. The schema says so already: `"none" when the
repository asks for no review or it is not known yet`. `decision("")` in
`internal/api/inbox.go` maps it to `none`, and `ReviewBadge` renders
nothing for `none`.

So in a repository with no required reviews, an approved pull request
has no badge in the header however long the worker is given. In one that
requires two approvals it reads "review required" after the first.

The store does know. The worker writes each reviewer's latest review into
`entries` (`latestReviews` in the same query), and the inbox views are
built on exactly that: `InboxNeedsReview` excludes a pull request with
`e.kind = 'review' AND e.author_id = @user_id AND e.commit_sha =
p.head_sha`. That is why the sidebar count drops after an approval while
the review screen still offers it.

### Observation 5: the reproduction, and a second approval

A throwaway test mounted the review screen on the fixture pull request
`acme-platform/gateway/418`, pressed `a a`, waited for "Approved on
GitHub", pressed `j`, then `k`, and pressed `a a` again:

```text
REPRO sent panel after return: false
REPRO approve offered again: true
REPRO pull header refetched on return: 0
REPRO reviews sent to GitHub: APPROVE,APPROVE
```

The fake API moves an approved pull request to the done view, as the
worker would, so this is the screen's behaviour with the store fully
caught up. The second approval is a second review on GitHub with a second
footer. The existing test guards against a third press while the panel is
still mounted, and not against this.

The test was not kept. It belongs with the fix, inverted.

### Observation 6: the queue keeping its place is intended

`useQueue` resolves the view once (`staleTime: Infinity`) so the list does
not shift under the reader. A pull request that has left "Needs my review"
is still at its place in the queue. That is by design, and it is what makes
the missing state visible: the reader can walk back to something they have
dealt with.

### Observation 7: what lore has for a merge today

- No code path merges. `act.Client` has `CreateReview` and
  `CreateIssueComment`, both through a `post` helper that returns a review
  or comment shape.
- The App's Contents permission is Read (DESIGN-0001, "The GitHub App").
  A user access token is the intersection of the App's permissions and the
  person's, so no one's token can merge through lore as the App stands.
- The worker's installation token is requested with `contents: read`
  (`internal/github/read/read.go`). Raising the App to Contents write does
  not widen what the worker holds.
- The store has `pulls.mergeable` (`MERGEABLE`, `CONFLICTING`, `UNKNOWN`),
  and `SyncThread` already reads again when GitHub has not finished
  computing it. `Pull` in the API does not expose it.
- `user_repo_access` has whether the person can push, exposed as
  `viewer_can_push`.
- The store holds nothing about which merge methods a repository allows.
- "Recently done" already counts a pull request the person merged, from
  `merged_by_login`, whoever's client did it.
- `classifyErr` (`internal/platform/github/errors.go`) has classes for
  401, 403, 404, 422, 429 and 5xx. Anything else, 405 and 409 included, is
  `ErrPermanent`. `refusal` in `internal/service/act.go` passes
  `ErrPermanent` through as a plain error, which the person would see as a
  failure of lore's and not as GitHub's answer.

### Observation 8: how a merge would fit

GitHub's endpoint is `PUT /repos/{owner}/{repo}/pulls/{number}/merge` with
`sha` (the head the merge is allowed for) and `merge_method` (`merge`,
`squash` or `rebase`). It answers 405 when the pull request cannot be
merged (conflicts, a required check or review missing) and 409 when `sha`
is not the head.

Laid against the review path:

| Step | A review today | A merge |
| ---- | -------------- | ------- |
| Audit | `review.approve` with the commit | `merge` with the commit and the method |
| lore's own checks | Actions on, input valid, head not moved | Actions on, open, not a draft, head not moved |
| GitHub call | `POST …/reviews` with `commit_id` | `PUT …/merge` with `sha` |
| Head moved | `HeadMovedError` before the call | The same, and GitHub's 409 for a push in between |
| Refusal | 403 and 422 as `RefusedError` | Also 405, in GitHub's words |
| After | Hint with `Acted` | The same: the sync records the merge as the action's |

Three things differ from an approval.

- **The author can merge.** GitHub refuses an author's approval, so the
  panel offers them only "Comment only". A merge is most wanted in "Mine:
  ready", on the person's own pull requests. What is offered has to turn
  on `viewer_can_push`, not on `is_author`.
- **Approve then merge is two calls with a wait between.** GitHub
  recomputes mergeability after a review lands. A merge sent straight
  after an approval can be refused with 405 for a moment, and a pull
  request with checks still running will be refused until they pass. One
  key that does both needs either a retry loop inside the request or
  GitHub's auto-merge (`enablePullRequestAutoMerge`), which does the
  waiting on GitHub's side.
- **The method is the repository's choice.** A repository may allow only
  squash. Sending a method it does not allow is a 405.

### Not yet observed

These need the real App and a throwaway repository, in the manner of
INV-0001. They are carried by
[#28](https://github.com/donaldgifford/lore/issues/28), to be answered
before the merge is built, and do not hold this investigation open:

1. Whether people who have already signed in must authorise again after
   the App's Contents permission is raised, or only the installation's
   owner must accept it.
2. The exact status and message GitHub gives a user token for: a merge
   with a required review missing, with checks pending, with conflicts,
   with a method the repository does not allow, and on a branch with a
   merge queue.
3. How long after an approval a merge is still refused on a branch that
   requires one.
4. Whether merging a pull request that changes `.github/workflows/` needs
   the App's Workflows permission as well.
5. Whether `mergeStateStatus` and the repository's allowed merge methods
   are readable with the worker's installation token.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** Yes to both. The cause of the first is found and reproduced.
The second is feasible, with one decision to reverse.

1. The approve function works: one review reaches GitHub, as the person,
   on the commit shown. What fails is the screen afterwards. "Approved" is
   kept in component state that a `j` discards, the pull request is not
   read again, and if it were, the API has no field for the caller's own
   review: `review_decision` is the branch's verdict and is empty where no
   review is required. The store has had the fact all along, in `entries`.
   A second `a a` on return sends a second approval.
2. A merge is the review path with a different GitHub call. The code is
   small: one client method, one service method, one operation, two error
   classes, a key. The real change is the App's Contents permission going
   from Read to Read and write, which reverses DESIGN-0001 OQ6 and widens
   what a person's token held by lore can do, to pushing commits. That
   wants an ADR, not a quiet edit.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

### Fix the approval, first and separately

Tracked in [#27](https://github.com/donaldgifford/lore/issues/27).

1. **Add the caller's own review to `Pull`.** A `viewer_review` object:
   `state`, `commit_sha`, `submitted_at`, absent when they have none. Read
   it from `entries` in `GetPullByName`, the person's latest review that
   is not deleted or pending, as the inbox queries do.
2. **Render from it.** When `viewer_review.commit_sha` is the head, the
   panel opens in the sent state ("You approved `d31467b`"), with "Write
   another" for a second review. When it is an older commit, say so: "You
   approved `ab12cd3`, and the head has moved". `a` does nothing while the
   head is approved by the caller.
3. **Show it in the header.** A badge of the caller's own review beside
   `ReviewBadge`. Leave `review_decision` as GitHub's: making up a
   decision for repositories that ask for none would put lore's judgement
   where GitHub's belongs.
4. **Cover the second before the worker has read.** On a successful
   submit, write `viewer_review` into the cached pull request from the
   `Sent` answer, and add `reviewKeys.pull(ref)` to the queries
   invalidated at the catch-up times. A reload inside that second would
   still show nothing. If that proves visible, the API can fall back to
   the `audit_log` row (`review.approve`, `done`, this commit), which the
   `api` role writes itself.
5. **Test it as reported:** approve, `j`, `k`, and expect the approval
   shown, one request for the pull request, and `a a` sending nothing.

This needs no decision and no new permission. It is a `fix` with a change
to `api/openapi.yaml`.

### Then merge, as its own piece of work

Tracked in [#28](https://github.com/donaldgifford/lore/issues/28).

1. **Decide the permission in an ADR** that supersedes OQ6: the App takes
   Contents write so that a person's token can merge, `act.Client` remains
   the only holder of that token and gains one method, and the worker's
   token stays read only. ADR-0005 already covers who acts and how it is
   audited.
2. **Run the spike** under [Not yet observed](#not-yet-observed) before
   the code is written. Items 1 and 2 decide the rollout and the error
   handling.
3. **Build the single action:**
   - `act.Client.Merge(owner, repo, number, sha, method)`.
   - Error classes for 405 and 409. 405 becomes a `RefusedError` in
     GitHub's words and 409 a `HeadMovedError`.
   - `Review.Merge` in the shape of `SubmitReview`, audit action `merge`.
   - `POST /repos/{owner}/{repo}/pulls/{number}/merge` with `head_sha` and
     `method`. `Pull` gains `mergeable` and the methods allowed.
   - The worker reads the repository's allowed methods and default during
     sync. A method is never guessed.
   - In the UI, `m m`, two presses as for approve, offered when the pull
     request is open, not a draft, not conflicting, and the caller can
     push. It is offered to the author.
   - A merge endpoint in `test/fakegithub`, and an e2e case.
4. **Keep approve and merge as separate presses** in the first version:
   `a a`, then `m m` when the header shows it can merge. Each press is one
   audited action with one outcome.
5. **Leave out for now:** "approve and merge when ready" through GitHub's
   auto-merge, merge queues beyond showing GitHub's refusal, deleting the
   branch (the repository's own setting does it), and merging in sweeps.
   Auto-merge is the natural second step, since it removes the wait
   between the two presses without lore holding a retry loop.

`actions { enabled = false }` turns merge off with every other action,
with no new configuration.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md):
  "The GitHub App", "Actions", and OQ6
- [ADR-0005](../adr/0005-writes-to-github-only-with-the-acting-persons-token.md):
  writes only with the acting person's token
- [ADR-0006](../adr/0006-webhooks-as-hints-with-a-debounced-sync-as-the-truth.md):
  the sync as the truth, which the acted hint shortens
- [INV-0001](0001-github-behaviours-lore-rests-on-and-the-size-of-the-backlog.md):
  how a review made with a user token is attributed
- The screen: [`review.tsx`](../../ui/web/src/views/review.tsx),
  [`submit.ts`](../../ui/web/src/review/submit.ts),
  [`api/review.ts`](../../ui/web/src/api/review.ts)
- The service and the store: [`service/act.go`](../../internal/service/act.go),
  [`github/act/act.go`](../../internal/github/act/act.go),
  [`queries/review.sql`](../../internal/store/queries/review.sql),
  [`queries/inbox.sql`](../../internal/store/queries/inbox.sql)
- [#27](https://github.com/donaldgifford/lore/issues/27): show the
  caller's own review on the review screen
- [#28](https://github.com/donaldgifford/lore/issues/28): merge a pull
  request from the review screen
- GitHub REST: [Merge a pull request](https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request)

<!--docz:references:end-->
