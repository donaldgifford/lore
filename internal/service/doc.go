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
// each per head commit.
//
// A diff is source code, and it is never stored (ADR-0008). Review.Diff
// reads it from GitHub with the person's own token, so GitHub checks
// their access on that request, and keeps the text in memory for
// DiffCacheTTL under the repository and the two commits it is between.
// The cache is looked at only after the pull request has been found in
// the person's repositories.
package service
