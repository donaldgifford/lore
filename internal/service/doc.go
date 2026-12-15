// Package service is what lore does for a principal, apart from any way
// of asking for it. The HTTP API calls it today; anything else that
// answers the same questions (DESIGN-0003's agents) calls the same
// functions, so the rules are written once.
//
// Every function takes the auth.Principal it acts for and reads only
// through that principal's AllowedRepos (ADR-0004). Nothing here knows
// about HTTP: results are plain types, and failures are errors a
// transport maps.
//
// Inbox answers what wants a person's attention. Review answers what
// the review screen shows of one pull request (its header, its diff and
// the comments already on it) and keeps what the person leaves on it
// before they submit: a draft review and the files they marked viewed,
// each per head commit. Threads answers the thread page: any issue or
// pull request and its conversation, oldest first, paged both ways from
// any entry.
//
// A diff is source code, and it is never stored (ADR-0008). Review.Diff
// reads it from GitHub with the person's own token, so GitHub checks
// their access on that request, and keeps the text in memory for
// DiffCacheTTL under the repository and the two commits it is between.
// The cache is looked at only after the pull request has been found in
// the person's repositories.
//
// # Actions
//
// Review.SubmitReview and Review.Comment are the writes: a review, or a
// comment on the conversation, made on GitHub as the person asking, with
// their own token, through package act (ADR-0005). Each attempt is
// written to the audit log before anything else is decided and
// completed after, so one lore refuses is in the log like one GitHub
// refuses. The log holds who, what, which thread and commit, and never
// what was written.
//
// lore refuses three things itself: any action when actions.enabled is
// false (ErrActionsOff), input GitHub would refuse for want of words
// (ErrInvalid), and an approval of a commit that is no longer the pull
// request's head (*HeadMovedError), for which GitHub is asked what the
// head is, since the store may be a webhook behind. Everything else is
// GitHub's to decide, and its refusal is passed on as a *RefusedError
// with its status and its words. When GitHub asks for a pause for pace
// the request waits as long as it was told, up to ActionOptions.MaxPause
// and a couple of times, before it gives up.
//
// After GitHub takes an action the draft it was written in is removed
// and the worker is asked to read the thread at once, so the inbox does
// not wait for GitHub's webhook.
//
// # Search
//
// ParseQuery reads a search box's text: words and quoted phrases, `-`
// to negate, the prefixes of RFC-0002 (org:, repo:, author:, label:,
// path:, is:, review:, checks:, before:, after: and the rest), and a
// thread named outright as acme/api#418, #418 or its GitHub URL. An
// unknown prefix is text; a known one with a bad value is a
// *QueryError. Repeating org:, repo:, author:, commenter: or a kind or
// state widens a search, and repeating assignee:, label: or path:
// narrows it.
//
// Search.Search answers it over threads or comments from the live pair
// of Meilisearch indexes, never past the person's AllowedRepos: every
// query filters on the set, which org: and repo: can only narrow, so a
// repository the person cannot see and one that does not exist give the
// same filter and the same answer. Every hit is then read again from
// Postgres with the set, and what it does not return is dropped. A
// person with no repositories is answered without asking Meilisearch.
// Each person runs a few searches at once at most (ErrTooManySearches),
// Meilisearch has DefaultSearchTimeout to answer (ErrSearchUnavailable),
// and without a search block every call is ErrSearchDisabled. The
// query's text is never logged, traced or counted.
//
// # Status
//
// Status computes whether lore is healthy and caught up on a timer
// (DefaultStatusEvery) and keeps the last Report in memory, so reading
// it asks nothing of Postgres. Its components are a closed list, each
// operational, degraded, down or unknown, and unknown until the first
// refresh; none names or counts a repository, an account or an
// installation, since anyone may read it. SyncStatus is the admin's
// detail and reads at once.
package service
