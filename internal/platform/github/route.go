package github

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/donaldgifford/lore/internal/observability"
)

// apiNouns are the path segments of GitHub's API that name a kind of
// thing and never a particular one. Route keeps them and replaces every
// other segment, so that no owner, repository, login, label, branch or
// file name reaches a span.
var apiNouns = map[string]bool{
	"access_tokens": true, "app": true, "applications": true, "assignees": true, "attempts": true,
	"check-runs": true, "check-suites": true, "collaborators": true, "comments": true, "commits": true,
	"compare": true, "contents": true, "deliveries": true, "dismissals": true, "events": true,
	"files": true, "git": true, "grant": true, "graphql": true, "hook": true, "hooks": true,
	"installation": true, "installations": true, "issues": true, "labels": true, "login": true,
	"members": true, "memberships": true, "merge": true, "oauth": true, "orgs": true, "permission": true,
	"pulls": true, "rate_limit": true, "reactions": true, "refs": true, "repos": true,
	"repositories": true, "requested_reviewers": true, "reviews": true, "search": true, "status": true,
	"statuses": true, "teams": true, "timeline": true, "token": true, "user": true, "users": true,
	"access_token": true, "api": true, "v3": true,
}

var (
	numericRE = regexp.MustCompile(`^\d+$`)
	shaRE     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// nameAfter is how many segments after a noun are always names, whatever
// they spell: a repository called "api" is still a name. -1 is the rest
// of the path, a file or a ref.
var nameAfter = map[string]int{
	"repos": 2, "users": 1, "orgs": 1, "labels": 1, "teams": 1, "members": 1,
	"collaborators": 1, "memberships": 1, "contents": -1, "refs": -1, "compare": -1,
}

// Route is the template of a GitHub API request's path:
// /repos/acme/api/pulls/7/files is "/repos/{}/{}/pulls/{n}/files". Ids
// become {n}, commit hashes {sha}, and any other segment {}.
func Route(req *http.Request) string {
	segs := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
	names := 0
	for i, s := range segs {
		switch {
		case names != 0:
			segs[i] = "{}"
			names--
			continue
		case apiNouns[s]:
			names = nameAfter[s]
		case numericRE.MatchString(s):
			segs[i] = "{n}"
		case shaRE.MatchString(s):
			segs[i] = "{sha}"
		default:
			segs[i] = "{}"
		}
	}
	return "/" + strings.Join(segs, "/")
}

// traced records a client span for every request, named by its Route.
// GitHub is not sent lore's traceparent.
func traced(base http.RoundTripper) http.RoundTripper {
	return observability.ClientTransport(base, "github", Route, false)
}
