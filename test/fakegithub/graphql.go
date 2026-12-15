package fakegithub

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The GraphQL operations the fake answers, by the name in the query
// document.
const (
	// OpThread reads one pull request.
	OpThread = "Thread"
	// OpThreadFiles reads a further page of a pull request's files.
	OpThreadFiles = "ThreadFiles"
	// OpPulls pages a repository's pull requests, most recently updated
	// first.
	OpPulls = "Pulls"
	// OpUpdatedThreads searches for the pull requests updated in a window.
	OpUpdatedThreads = "UpdatedThreads"
)

const (
	// DefaultFilesPageSize is how many files a pull request's first page
	// and each ThreadFiles page carry.
	DefaultFilesPageSize = 100
	// DefaultSearchCap is how many results GitHub's search reaches.
	DefaultSearchCap = 1000
	// maxFirst is GitHub's cap on a connection's first argument.
	maxFirst = 100
)

// operationRE finds an operation definition: its kind and its name.
var operationRE = regexp.MustCompile(`\b(query|mutation|subscription)\s+([A-Za-z_][A-Za-z0-9_]*)`)

// operation is the kind and name of the first named operation in a
// GraphQL document; both are empty when it names none.
func operation(document string) (kind, name string) {
	m := operationRE.FindStringSubmatch(document)
	if m == nil {
		return "", ""
	}
	return m[1], m[2]
}

// SetFilesPageSize sets how many files a pull request's first page and
// each ThreadFiles page carry, so that a test needs few files to page.
// n < 1 restores DefaultFilesPageSize, which is also the most a page
// holds.
func (s *Server) SetFilesPageSize(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < 1 || n > maxFirst {
		n = DefaultFilesPageSize
	}
	s.filesPageSize = n
}

// SetSearchCap sets how many results the UpdatedThreads search reaches
// before paging stops; n < 1 restores DefaultSearchCap, GitHub's 1,000.
func (s *Server) SetSearchCap(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < 1 {
		n = DefaultSearchCap
	}
	s.searchCap = n
}

// GraphQLCalls returns how many GraphQL requests named operation arrived
// with a working token, whatever they were answered. An empty operation
// counts them all.
func (s *Server) GraphQLCalls(operation string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if operation == "" {
		return s.graphqlTotal
	}
	return s.graphqlCalls[operation]
}

// SearchQueries returns the q of every UpdatedThreads search that
// arrived, in order.
func (s *Server) SearchQueries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.searchQueries)
}

// graphqlError is one entry of a GraphQL answer's errors.
type graphqlError struct {
	Type    string   `json:"type,omitempty"`
	Path    []string `json:"path,omitempty"`
	Message string   `json:"message"`
}

// graphqlVars are the variables of every operation the fake answers.
type graphqlVars struct {
	Owner  string `json:"owner"`
	Name   string `json:"name"`
	Number int    `json:"number"`
	// States filters Pulls; none means every state.
	States []string `json:"states"`
	Q      string   `json:"q"`
	First  int      `json:"first"`
	After  *string  `json:"after"`
}

// graphql serves POST /graphql. It dispatches on the operation's name and
// reads the variables; it does not parse the document further.
func (s *Server) graphql(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string          `json:"query"`
		Variables json.RawMessage `json:"variables"`
	}
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, message("fakegithub: GraphQL request: "+err.Error()))
		return
	}
	var vars graphqlVars
	if len(req.Variables) > 0 {
		if err := json.Unmarshal(req.Variables, &vars); err != nil {
			writeJSON(w, http.StatusBadRequest, message("fakegithub: GraphQL variables: "+err.Error()))
			return
		}
	}
	kind, name := operation(req.Query)

	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokenLocked(r)
	if !ok {
		badCredentials(w)
		return
	}
	s.rateHeadersLocked(w, tok, resourceGraphQL)
	s.graphqlTotal++
	s.graphqlCalls[name]++
	if kind == "mutation" {
		s.writes = append(s.writes, Request{Method: r.Method, Path: graphqlPath})
	}
	if s.secondaryLocked(w, SecondaryGraphQL) {
		return
	}
	if kind != "query" {
		name = strings.TrimSpace(kind + " " + name)
	}
	switch name {
	case OpThread:
		s.threadLocked(w, tok, &vars)
	case OpThreadFiles:
		s.threadFilesLocked(w, tok, &vars)
	case OpPulls:
		s.pullsLocked(w, tok, &vars)
	case OpUpdatedThreads:
		s.updatedThreadsLocked(w, tok, &vars)
	case OpIssue:
		s.issueLocked(w, tok, &vars)
	case OpIssues:
		s.issuesLocked(w, tok, &vars)
	default:
		writeJSON(w, http.StatusBadRequest, message(fmt.Sprintf(
			"fakegithub: unknown GraphQL operation %q: the fake answers the named queries %s, %s, %s, %s, %s and %s",
			name, OpThread, OpThreadFiles, OpPulls, OpUpdatedThreads, OpIssue, OpIssues)))
	}
}

// writeDataLocked writes a GraphQL answer: data with the rateLimit every
// answer carries, and errors if any. s.mu is held.
func (s *Server) writeDataLocked(w http.ResponseWriter, tok *Mint, data map[string]any, errs ...graphqlError) {
	rate := s.rateLocked(tok.InstallationID, resourceGraphQL)
	data["rateLimit"] = map[string]any{"cost": 1, "remaining": rate.Remaining, "resetAt": formatTime(rate.Reset)}
	out := map[string]any{"data": data}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	writeJSON(w, http.StatusOK, out)
}

// repositoryLocked resolves an operation's repository. When the token
// cannot see it, it writes GitHub's answer, a null repository with a
// NOT_FOUND error, and returns nil. s.mu is held.
func (s *Server) repositoryLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) *Repo {
	repo := s.repoByNameLocked(tok, vars.Owner, vars.Name)
	if repo == nil {
		s.writeDataLocked(w, tok, map[string]any{keyRepository: nil}, graphqlError{
			Type:    errNotFound,
			Path:    []string{keyRepository},
			Message: fmt.Sprintf("Could not resolve to a Repository with the name '%s/%s'.", vars.Owner, vars.Name),
		})
	}
	return repo
}

// window is the page of a connection: items lo to hi of the limit that
// can be reached.
type window struct {
	lo, hi, limit int
}

// windowLocked resolves a connection's after and first arguments over n
// items of which only the first limit can be reached. For a cursor that
// is not the fake's it writes the answer and reports false. s.mu is held.
func (s *Server) windowLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars, size, n, limit int) (window, bool) {
	offset, ok := decodeCursor(vars.After)
	if !ok {
		s.writeDataLocked(w, tok, map[string]any{}, graphqlError{
			Type:    "INVALID_CURSOR_ARGUMENTS",
			Message: fmt.Sprintf("`%s` does not appear to be a valid cursor.", *vars.After),
		})
		return window{}, false
	}
	if size < 1 || size > maxFirst {
		size = maxFirst
	}
	limit = min(limit, n)
	lo := min(offset, limit)
	return window{lo: lo, hi: min(lo+size, limit), limit: limit}, true
}

// pageInfo is a connection's pageInfo.
type pageInfo struct {
	HasNextPage bool    `json:"hasNextPage"`
	EndCursor   *string `json:"endCursor"`
}

func (p window) pageInfo() pageInfo {
	info := pageInfo{HasNextPage: p.hi < p.limit}
	if p.hi > p.lo {
		c := encodeCursor(p.hi)
		info.EndCursor = &c
	}
	return info
}

const cursorPrefix = "cursor:"

// encodeCursor is the opaque cursor of the item before offset.
func encodeCursor(offset int) string {
	return base64.StdEncoding.EncodeToString([]byte(cursorPrefix + strconv.Itoa(offset)))
}

// decodeCursor is the offset a cursor stands for; no cursor is the start.
// It is false for a cursor the fake did not hand out.
func decodeCursor(cursor *string) (int, bool) {
	if cursor == nil || *cursor == "" {
		return 0, true
	}
	raw, err := base64.StdEncoding.DecodeString(*cursor)
	if err != nil {
		return 0, false
	}
	digits, ok := strings.CutPrefix(string(raw), cursorPrefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	return n, err == nil && n >= 0
}

// threadLocked answers Thread: one pull request, or null when the
// repository has none with that number. s.mu is held.
func (s *Server) threadLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	repo := s.repositoryLocked(w, tok, vars)
	if repo == nil {
		return
	}
	pr, ok := s.pulls[pullKey{repoID: repo.ID, number: vars.Number}]
	if !ok {
		// GitHub answers a number that is no pull request with an error
		// beside the repository it did resolve.
		s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{keyPullRequest: nil}}, graphqlError{
			Type: errNotFound, Path: []string{keyRepository, keyPullRequest},
			Message: fmt.Sprintf("Could not resolve to a PullRequest with the number of %d.", vars.Number),
		})
		return
	}
	s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{keyPullRequest: s.prNodeLocked(repo, pr)}})
}

// threadFilesLocked answers ThreadFiles: the page of a pull request's
// files after a cursor. s.mu is held.
func (s *Server) threadFilesLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	repo := s.repositoryLocked(w, tok, vars)
	if repo == nil {
		return
	}
	var node any
	if pr, ok := s.pulls[pullKey{repoID: repo.ID, number: vars.Number}]; ok {
		page, ok := s.windowLocked(w, tok, vars, s.filesPageSize, len(pr.Files), len(pr.Files))
		if !ok {
			return
		}
		node = map[string]any{"files": filesPage(pr, page)}
	}
	s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{keyPullRequest: node}})
}

// pullsLocked answers Pulls: a page of a repository's pull requests in
// the states asked for, most recently updated first. s.mu is held.
func (s *Server) pullsLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	repo := s.repositoryLocked(w, tok, vars)
	if repo == nil {
		return
	}
	pulls := s.pullsOfLocked(repo.ID, vars.States)
	page, ok := s.windowLocked(w, tok, vars, vars.First, len(pulls), len(pulls))
	if !ok {
		return
	}
	nodes := make([]*prNode, 0, page.hi-page.lo)
	for _, pr := range pulls[page.lo:page.hi] {
		nodes = append(nodes, s.prNodeLocked(repo, pr))
	}
	s.writeDataLocked(w, tok, map[string]any{keyRepository: map[string]any{
		"pullRequests": map[string]any{keyNodes: nodes, keyPageInfo: page.pageInfo()},
	}})
}

// searchHit is one pull request or issue a search matched.
type searchHit struct {
	repo      *Repo
	number    int
	updatedAt time.Time
	typename  string
}

// searchNode is one node of the UpdatedThreads search.
type searchNode struct {
	Typename   string  `json:"__typename"`
	Number     int     `json:"number"`
	UpdatedAt  string  `json:"updatedAt"`
	Repository repoRef `json:"repository"`
}

// updatedThreadsLocked answers UpdatedThreads: the pull requests and
// issues the search query q matches, oldest update first. Like GitHub's search it
// counts every match in issueCount and pages only as far as the search
// cap. s.mu is held.
func (s *Server) updatedThreadsLocked(w http.ResponseWriter, tok *Mint, vars *graphqlVars) {
	s.searchQueries = append(s.searchQueries, vars.Q)
	query, err := parseSearch(vars.Q)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, message(err.Error()))
		return
	}
	var hits []searchHit
	hit := func(repoID int64, h searchHit) {
		h.repo = s.repoByIDLocked(repoID)
		if h.repo != nil && tok.sees(h.repo) && query.matches(h.repo, h.typename, h.updatedAt) {
			hits = append(hits, h)
		}
	}
	for _, pr := range s.pulls {
		hit(pr.RepoID, searchHit{number: pr.Number, updatedAt: pr.UpdatedAt, typename: typePullRequest})
	}
	for _, is := range s.issues {
		hit(is.RepoID, searchHit{number: is.Number, updatedAt: is.UpdatedAt, typename: typeIssue})
	}
	slices.SortFunc(hits, func(a, b searchHit) int {
		return cmp.Or(a.updatedAt.Compare(b.updatedAt), cmp.Compare(a.repo.ID, b.repo.ID), cmp.Compare(a.number, b.number))
	})
	page, ok := s.windowLocked(w, tok, vars, vars.First, len(hits), s.searchCap)
	if !ok {
		return
	}
	nodes := make([]searchNode, 0, page.hi-page.lo)
	for _, hit := range hits[page.lo:page.hi] {
		nodes = append(nodes, searchNode{
			Typename: hit.typename, Number: hit.number, UpdatedAt: formatTime(hit.updatedAt), Repository: newRepoRef(hit.repo),
		})
	}
	s.writeDataLocked(w, tok, map[string]any{"search": map[string]any{
		"issueCount": len(hits), keyPageInfo: page.pageInfo(), keyNodes: nodes,
	}})
}

// searchQuery is a parsed search query: the qualifiers the fake knows.
type searchQuery struct {
	// owners are the org: and user: logins, lower-cased; none means any.
	owners []string
	// from and to bound updated, inclusive; zero is unbounded.
	from, to time.Time
	// is is the typename is:pr or is:issue asked for; empty is both.
	is string
}

// The GraphQL typenames of the two kinds of thread a search finds.
const (
	typePullRequest = "PullRequest"
	typeIssue       = "Issue"
)

// parseSearch reads the qualifiers of a search query: org:<login> and
// user:<login> (the repository's owner), is:pr, is:issue,
// sort:updated-asc and
// updated:<from>..<to>, where either end may be *, or updated: with >=,
// >, <= or < and one RFC 3339 time. Anything else is an error, so that a
// query the fake would answer wrongly fails the test instead.
func parseSearch(q string) (*searchQuery, error) {
	query := &searchQuery{}
	for _, term := range strings.Fields(q) {
		name, value, _ := strings.Cut(term, ":")
		switch {
		case term == "sort:updated-asc":
			// The fake always sorts so.
		case term == "is:pr":
			query.is = typePullRequest
		case term == "is:issue":
			query.is = typeIssue
		case (name == "org" || name == "user") && value != "":
			query.owners = append(query.owners, strings.ToLower(value))
		case name == "updated" && value != "":
			if err := query.parseUpdated(value); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("fakegithub: search term %q of %q is not one the fake understands", term, q)
		}
	}
	return query, nil
}

// parseUpdated reads the value of an updated: qualifier.
func (q *searchQuery) parseUpdated(value string) error {
	var err error
	switch from, to, isRange := strings.Cut(value, ".."); {
	case isRange:
		if q.from, err = parseSearchTime(from); err == nil {
			q.to, err = parseSearchTime(to)
		}
	case strings.HasPrefix(value, ">="):
		q.from, err = parseSearchTime(value[2:])
	case strings.HasPrefix(value, "<="):
		q.to, err = parseSearchTime(value[2:])
	case strings.HasPrefix(value, ">"):
		if q.from, err = parseSearchTime(value[1:]); err == nil {
			q.from = q.from.Add(time.Second)
		}
	case strings.HasPrefix(value, "<"):
		if q.to, err = parseSearchTime(value[1:]); err == nil {
			q.to = q.to.Add(-time.Second)
		}
	default:
		err = fmt.Errorf("fakegithub: search qualifier updated:%s is neither a range nor a comparison", value)
	}
	return err
}

// parseSearchTime is one end of an updated: qualifier; * is unbounded.
func parseSearchTime(value string) (time.Time, error) {
	if value == "*" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("fakegithub: search qualifier updated: %q is not an RFC 3339 time: %w", value, err)
	}
	return t, nil
}

// matches reports whether a thread is one the query finds. Search
// compares times to the second.
func (q *searchQuery) matches(repo *Repo, typename string, updatedAt time.Time) bool {
	if q.is != "" && q.is != typename {
		return false
	}
	if len(q.owners) > 0 && !slices.Contains(q.owners, strings.ToLower(repo.Owner)) {
		return false
	}
	updated := updatedAt.Truncate(time.Second)
	if !q.from.IsZero() && updated.Before(q.from) {
		return false
	}
	return q.to.IsZero() || !updated.After(q.to)
}
