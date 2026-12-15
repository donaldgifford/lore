package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
)

// Errors a transport maps.
var (
	// ErrSearchDisabled is a search where lore.hcl has no search block.
	ErrSearchDisabled = errors.New("search is not enabled")
	// ErrSearchUnavailable is Meilisearch not answering in time, or no
	// index built yet.
	ErrSearchUnavailable = errors.New("search is unavailable")
	// ErrTooManySearches is a person with SearchOptions.PerPerson
	// searches already running.
	ErrTooManySearches = errors.New("too many searches at once")
	// ErrBadSearch is a request with an in or a sort there is not.
	ErrBadSearch = errors.New("in is threads or comments, and sort is relevance, updated or created")
)

// SearchIn is which list a search pages through.
type SearchIn string

// The two lists, one per index.
const (
	InThreads  SearchIn = "threads"
	InComments SearchIn = "comments"
)

// SearchSort is a search's order.
type SearchSort string

// The orders. Updated and created are newest first; a comment has no
// updated time in the index, so both order comments by when they were
// made.
const (
	SortRelevance SearchSort = "relevance"
	SortUpdated   SearchSort = "updated"
	SortCreated   SearchSort = "created"
)

// Names of the index's fields and sorts used more than once.
const (
	attrBody    = "body"
	fieldRepoID = "repo_id"
	fieldState  = "state"
	idAsc       = "id:asc"
	// gitHubApproved is GitHub's word for an approving review, and for
	// a pull request with the approvals it needs.
	gitHubApproved = "APPROVED"
)

// Search sizes.
const (
	// SearchPageSize is a page of hits when the caller does not say.
	SearchPageSize = 20
	// MaxSearchPageSize is the most hits on a page.
	MaxSearchPageSize = 50
	// maxSearchHits is how deep pages go: Meilisearch's maxTotalHits.
	maxSearchHits = 1000
	// DefaultSearchTimeout is how long Meilisearch has to answer.
	DefaultSearchTimeout = 2 * time.Second
	// DefaultSearchesPerPerson is how many searches one person may have
	// running at once.
	DefaultSearchesPerPerson = 4
)

// SearchRequest is a search as a transport receives it.
type SearchRequest struct {
	Q         string
	In        SearchIn
	Sort      SearchSort
	PageToken string
	Limit     int
}

// Segment is a piece of a snippet, marked when it matched.
type Segment struct {
	Text string
	Mark bool
}

// ThreadHit is a thread a search found: an inbox row's fields, and the
// matches in its title and body. Named is true for one the query named
// outright (acme/api#418), which comes first.
type ThreadHit struct {
	store.SearchThread

	TitleSegments []Segment
	Snippet       []Segment
	Named         bool
}

// CommentHit is an entry a search found, with the match in its body.
type CommentHit struct {
	store.SearchEntry

	Snippet []Segment
}

// FacetValue is one value of a facet and how many hits have it.
type FacetValue struct {
	Value string
	Count int
}

// RepoFacet is a repository and how many hits are in it.
type RepoFacet struct {
	store.RepoName

	Count int
}

// Facets count the values of the list paged through, among all its
// hits. Kind is pull or issue, State open, closed or merged, and Bot
// true for what bots opened.
type Facets struct {
	Kind   []FacetValue
	State  []FacetValue
	Bot    []FacetValue
	Author []FacetValue
	Label  []FacetValue
	Repo   []RepoFacet
}

// SearchResult is a page of one list, its facets, the totals of both
// lists, and how the query was read.
type SearchResult struct {
	Query         Query
	Threads       []ThreadHit
	Comments      []CommentHit
	Facets        Facets
	ThreadsTotal  int
	CommentsTotal int
	Next          string
}

// SearchReader is the part of the store a search reads. *store.Reader
// implements it.
type SearchReader interface {
	SearchThreads(ctx context.Context, set store.RepoSet, refs []store.IndexRef) (map[store.IndexRef]store.SearchThread, error)
	SearchEntries(ctx context.Context, set store.RepoSet, refs []store.EntryRef) (map[store.EntryRef]store.SearchEntry, error)
	LookupThreads(ctx context.Context, set store.RepoSet, owner, name string, number int) ([]store.IndexRef, error)
	RepoNames(ctx context.Context, set store.RepoSet) ([]store.RepoName, error)
}

// LiveIndex names the pair searches answer from. *store.Health
// implements it.
type LiveIndex interface {
	LiveSearchIndex(ctx context.Context) (store.SearchIndex, bool, error)
}

// SearchEngine runs searches. *search.Client implements it.
type SearchEngine interface {
	Search(ctx context.Context, queries ...*search.Query) ([]search.Result, error)
}

// SearchMetrics records searches. *observability.Metrics implements it.
type SearchMetrics interface {
	Searched(in, outcome string, took, engine time.Duration)
}

// SearchOptions are what a Search needs.
type SearchOptions struct {
	Reader SearchReader
	Index  LiveIndex
	// Engine is nil without a search block: every search is then
	// ErrSearchDisabled.
	Engine SearchEngine
	// Timeout is how long the engine has; DefaultSearchTimeout when zero.
	Timeout time.Duration
	// PerPerson is how many searches one person may run at once;
	// DefaultSearchesPerPerson when zero.
	PerPerson int
	// Metrics may be nil.
	Metrics SearchMetrics
}

// Search answers searches of threads and comments for a principal.
type Search struct {
	reader    SearchReader
	index     LiveIndex
	engine    SearchEngine
	timeout   time.Duration
	perPerson int
	metrics   SearchMetrics

	mu      sync.Mutex
	running map[string]int
}

// NewSearch returns a Search over opts.
func NewSearch(opts *SearchOptions) *Search {
	s := &Search{
		reader: opts.Reader, index: opts.Index, engine: opts.Engine, timeout: opts.Timeout, perPerson: opts.PerPerson,
		metrics: opts.Metrics, running: map[string]int{},
	}
	if s.timeout <= 0 {
		s.timeout = DefaultSearchTimeout
	}
	if s.perPerson <= 0 {
		s.perPerson = DefaultSearchesPerPerson
	}
	return s
}

// Enabled reports whether there is a search engine to ask.
func (s *Search) Enabled() bool { return s != nil && s.engine != nil }

// Outcomes of a search, for metrics and spans.
const (
	outcomeOK          = "ok"
	outcomeBadRequest  = "bad_request"
	outcomeUnavailable = "unavailable"
	outcomeLimited     = "limited"
	outcomeFailed      = "failed"
)

// Search runs req for p. The query text never leaves this function in a
// log, a span or a metric.
func (s *Search) Search(ctx context.Context, p auth.Principal, req *SearchRequest) (res SearchResult, err error) {
	if !s.Enabled() {
		return SearchResult{}, ErrSearchDisabled
	}
	began := time.Now()
	ctx, span := observability.Tracer().Start(ctx, "search")
	var engine time.Duration
	defer func() {
		outcome := searchOutcome(err)
		span.SetAttributes(
			attribute.String("search.in", string(req.In)), attribute.String("search.sort", string(req.Sort)),
			attribute.String(observability.FieldOutcome, outcome), attribute.Int64("search.engine_ms", engine.Milliseconds()),
		)
		if err != nil && outcome == outcomeFailed {
			span.SetStatus(codes.Error, "search failed")
		}
		span.End()
		if s.metrics != nil {
			s.metrics.Searched(string(req.In), outcome, time.Since(began), engine)
		}
	}()

	run, err := newSearchRun(s, req, p.Login())
	if err != nil {
		return SearchResult{}, err
	}
	release, ok := s.acquire(p.Login())
	if !ok {
		return SearchResult{}, ErrTooManySearches
	}
	defer release()

	set, err := p.AllowedRepos(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	res = SearchResult{Query: *run.q}
	if set.Len() == 0 {
		// Nothing to see: nothing to ask Meilisearch.
		return res, nil
	}
	run.set = set
	if err := run.do(ctx, &res); err != nil {
		return SearchResult{}, err
	}
	engine = run.engine
	return res, nil
}

func searchOutcome(err error) string {
	var qe *QueryError
	switch {
	case err == nil:
		return outcomeOK
	case errors.As(err, &qe), errors.Is(err, ErrQueryTooLong), errors.Is(err, ErrBadSearch), errors.Is(err, ErrBadPageToken):
		return outcomeBadRequest
	case errors.Is(err, ErrSearchUnavailable), errors.Is(err, ErrSearchDisabled):
		return outcomeUnavailable
	case errors.Is(err, ErrTooManySearches):
		return outcomeLimited
	}
	return outcomeFailed
}

// acquire takes one of who's search slots, and returns how to give it
// back.
func (s *Search) acquire(who string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[who] >= s.perPerson {
		return nil, false
	}
	s.running[who]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.running[who]--
		if s.running[who] <= 0 {
			delete(s.running, who)
		}
	}, true
}

// searchRun is one search under way.
type searchRun struct {
	s           *Search
	set         store.RepoSet
	q           *Query
	req         *SearchRequest
	page, limit int
	names       map[int64]store.RepoName
	engine      time.Duration
}

// newSearchRun checks req and reads its query, before anything is
// asked of the store or the engine.
func newSearchRun(s *Search, req *SearchRequest, me string) (*searchRun, error) {
	if req.In == "" {
		req.In = InThreads
	}
	if req.Sort == "" {
		req.Sort = SortRelevance
	}
	if !slices.Contains([]SearchIn{InThreads, InComments}, req.In) ||
		!slices.Contains([]SearchSort{SortRelevance, SortUpdated, SortCreated}, req.Sort) {
		return nil, ErrBadSearch
	}
	q, err := ParseQuery(req.Q, me)
	if err != nil {
		return nil, err
	}
	page, err := decodeSearchPage(req.PageToken)
	if err != nil {
		return nil, err
	}
	return &searchRun{s: s, q: &q, req: req, page: page, limit: min(max(req.Limit, 0), MaxSearchPageSize)}, nil
}

// prepare reads the live pair and the names of the set's repositories.
func (r *searchRun) prepare(ctx context.Context) (search.Pair, error) {
	live, ok, err := r.s.index.LiveSearchIndex(ctx)
	if err != nil {
		return search.Pair{}, err
	}
	if !ok {
		return search.Pair{}, fmt.Errorf("%w: no index is built yet", ErrSearchUnavailable)
	}
	names, err := r.s.reader.RepoNames(ctx, r.set)
	if err != nil {
		return search.Pair{}, err
	}
	r.names = make(map[int64]store.RepoName, len(names))
	for _, n := range names {
		r.names[n.ID] = n
	}
	return search.PairNamed(live.Suffix), nil
}

func (r *searchRun) do(ctx context.Context, res *SearchResult) error {
	if r.limit == 0 {
		r.limit = SearchPageSize
	}
	pair, err := r.prepare(ctx)
	if err != nil {
		return err
	}
	named, err := r.lookups(ctx)
	if err != nil {
		return err
	}
	if len(r.q.Terms) == 0 && len(r.q.Refs) > 0 {
		// Only threads named outright: nothing to search for.
		if r.req.In == InThreads && r.page == 1 {
			res.Threads = named
		}
		res.ThreadsTotal = len(named)
		return nil
	}

	repos := r.repoFilter()
	threads := &search.Query{
		Index: pair.Threads, Text: r.q.Text(), Filter: search.And(repos, r.filter(false)), Sort: r.sort(false),
	}
	entries := &search.Query{
		Index: pair.Entries, Text: r.q.Text(), Filter: search.And(repos, r.filter(true)), Sort: r.sort(true),
	}
	paged := threads
	if r.req.In == InComments {
		paged = entries
		paged.Highlight, paged.Crop = []string{attrBody}, []string{attrBody}
	} else {
		paged.Highlight, paged.Crop = []string{"title", attrBody}, []string{attrBody}
	}
	paged.Page, paged.PerPage = r.page, r.limit
	paged.Facets = []string{"kind", fieldState, "author_is_bot", "author", "labels", fieldRepoID}

	ctx, cancel := context.WithTimeout(ctx, r.s.timeout)
	defer cancel()
	results, err := r.s.engine.Search(ctx, threads, entries)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSearchUnavailable, err)
	}
	r.engine = max(results[0].Took, results[1].Took)
	res.ThreadsTotal, res.CommentsTotal = results[0].Total, results[1].Total

	answer := &results[0]
	if r.req.In == InComments {
		answer = &results[1]
		res.Comments, err = r.comments(ctx, answer.Hits)
	} else {
		res.Threads, err = r.threads(ctx, answer.Hits)
		if r.page == 1 {
			res.Threads = firstNamed(named, res.Threads)
		}
	}
	if err != nil {
		return err
	}
	res.Facets = r.facets(answer.Facets)
	if seen := r.page * r.limit; seen < answer.Total && seen < maxSearchHits {
		res.Next = encodeSearchPage(r.page + 1)
	}
	return nil
}

// lookups reads the threads the query names outright.
func (r *searchRun) lookups(ctx context.Context) ([]ThreadHit, error) {
	var refs []store.IndexRef
	for _, ref := range r.q.Refs {
		found, err := r.s.reader.LookupThreads(ctx, r.set, ref.Owner, ref.Name, ref.Number)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			if !slices.Contains(refs, f) {
				refs = append(refs, f)
			}
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	rows, err := r.s.reader.SearchThreads(ctx, r.set, refs)
	if err != nil {
		return nil, err
	}
	out := make([]ThreadHit, 0, len(refs))
	for _, ref := range refs {
		if t, ok := rows[ref]; ok {
			out = append(out, ThreadHit{SearchThread: t, TitleSegments: []Segment{{Text: t.Title}}, Named: true})
		}
	}
	return out, nil
}

// firstNamed puts the threads named outright first, each once.
func firstNamed(named, hits []ThreadHit) []ThreadHit {
	if len(named) == 0 {
		return hits
	}
	out := slices.Clone(named)
	for i := range hits {
		h := &hits[i]
		if !slices.ContainsFunc(named, func(n ThreadHit) bool { return n.RepoID == h.RepoID && n.Number == h.Number }) {
			out = append(out, *h)
		}
	}
	return out
}

// repoFilter is the visibility filter, narrowed by org: and repo:. The
// set is always applied, so a repository outside it is nothing whether
// or not it exists: both give repo_id IN [-1].
func (r *searchRun) repoFilter() string {
	ids := r.set.IDs()
	orgs, notOrgs := r.q.values(PrefixOrg)
	repos, notRepos := r.q.values(PrefixRepo)
	matches := func(id int64, owners, names []string) bool {
		n := r.names[id]
		for _, o := range owners {
			if strings.EqualFold(n.Owner, o) {
				return true
			}
		}
		for _, v := range names {
			owner, name, full := strings.Cut(v, "/")
			if !full {
				owner, name = "", v
			}
			if strings.EqualFold(n.Name, name) && (owner == "" || strings.EqualFold(n.Owner, owner)) {
				return true
			}
		}
		return false
	}
	var keep []int64
	for _, id := range ids {
		if (len(orgs)+len(repos) == 0 || matches(id, orgs, repos)) && !matches(id, notOrgs, notRepos) {
			keep = append(keep, id)
		}
	}
	return search.InIDs(fieldRepoID, keep)
}

// The values the documents hold for a review decision and a check
// rollup, by the word a person types.
var (
	reviewValues = map[string][]string{
		ReviewApproved: {gitHubApproved}, ReviewChangesRequested: {decisionChangesRequested},
		ReviewRequired: {"REVIEW_REQUIRED"}, ReviewNone: {""},
	}
	checksValues = map[string][]string{
		ChecksPassing: {"SUCCESS"}, ChecksFailing: {"FAILURE", "ERROR"},
		ChecksPending: {"PENDING", "EXPECTED"}, ChecksNone: {""},
	}
)

// filter is the query's prefixes as a filter on one index. Repeated
// author:, commenter:, review:, checks: and kinds or states of is: widen;
// repeated label:, path: and assignee: narrow; every negation narrows.
// commenter: is the entry's, so it finds no thread.
func (r *searchRun) filter(entries bool) string {
	var parts []string
	widen := func(field, prefix string) {
		values, negated := r.q.values(prefix)
		if len(values) > 0 {
			parts = append(parts, search.In(field, values))
		}
		for _, v := range negated {
			parts = append(parts, search.Not(search.Eq(field, v)))
		}
	}
	narrow := func(field, prefix string) {
		values, negated := r.q.values(prefix)
		for _, v := range values {
			parts = append(parts, search.Eq(field, v))
		}
		for _, v := range negated {
			parts = append(parts, search.Not(search.Eq(field, v)))
		}
	}
	widen("author", PrefixAuthor)
	if commenters, _ := r.q.values(PrefixCommenter); entries {
		widen("commenter", PrefixCommenter)
	} else if len(commenters) > 0 {
		parts = append(parts, search.InIDs(fieldRepoID, nil))
	}
	narrow("assignees", PrefixAssignee)
	narrow("labels", PrefixLabel)
	paths, notPaths := r.q.values(PrefixPath)
	for _, p := range paths {
		parts = append(parts, search.Or(search.Eq("dirs", p), search.Eq("paths", p)))
	}
	for _, p := range notPaths {
		parts = append(parts, search.Not(search.Or(search.Eq("dirs", p), search.Eq("paths", p))))
	}
	parts = append(parts, r.isFilter()...)
	parts = append(parts, mapped("review_decision", reviewValues, r.q, PrefixReview)...)
	parts = append(parts, mapped("checks", checksValues, r.q, PrefixChecks)...)
	// The parser has checked the dates.
	before, _ := r.q.values(PrefixBefore)
	for _, d := range before {
		if t, err := time.Parse(time.DateOnly, d); err == nil {
			parts = append(parts, "created_at < "+strconv.FormatInt(t.Unix(), 10))
		}
	}
	after, _ := r.q.values(PrefixAfter)
	for _, d := range after {
		if t, err := time.Parse(time.DateOnly, d); err == nil {
			parts = append(parts, "created_at >= "+strconv.FormatInt(t.AddDate(0, 0, 1).Unix(), 10))
		}
	}
	return search.And(parts...)
}

// isFilter is is:'s values: kinds widen, states widen, draft and bot
// narrow.
func (r *searchRun) isFilter() []string {
	var parts []string
	is, isNot := r.q.values(PrefixIs)
	kinds := map[string]string{IsPR: string(store.ThreadPull), IsIssue: string(store.ThreadIssue)}
	var wantKinds, wantStates []string
	for _, v := range is {
		switch v {
		case IsPR, IsIssue:
			wantKinds = append(wantKinds, kinds[v])
		case IsOpen, IsClosed, IsMerged:
			wantStates = append(wantStates, v)
		case IsDraft:
			parts = append(parts, "is_draft = true")
		case IsBot:
			parts = append(parts, "author_is_bot = true")
		}
	}
	if len(wantKinds) > 0 {
		parts = append(parts, search.In("kind", wantKinds))
	}
	if len(wantStates) > 0 {
		parts = append(parts, search.In(fieldState, wantStates))
	}
	for _, v := range isNot {
		switch v {
		case IsPR, IsIssue:
			parts = append(parts, search.Not(search.Eq("kind", kinds[v])))
		case IsOpen, IsClosed, IsMerged:
			parts = append(parts, search.Not(search.Eq(fieldState, v)))
		case IsDraft:
			parts = append(parts, "is_draft = false")
		case IsBot:
			parts = append(parts, "author_is_bot = false")
		}
	}
	return parts
}

// mapped is a prefix whose words stand for values of the documents'.
func mapped(field string, values map[string][]string, q *Query, prefix string) []string {
	var parts []string
	with, without := q.values(prefix)
	var want []string
	for _, v := range with {
		want = append(want, values[v]...)
	}
	if len(want) > 0 {
		parts = append(parts, search.In(field, want))
	}
	for _, v := range without {
		parts = append(parts, search.Not(search.In(field, values[v])))
	}
	return parts
}

// sort is the order asked for, with the document id last so that it is
// a total order across pages. Relevance is Meilisearch's own.
func (r *searchRun) sort(entries bool) []string {
	switch r.req.Sort {
	case SortUpdated:
		if entries {
			return []string{"created_at:desc", idAsc}
		}
		return []string{"updated_at:desc", idAsc}
	case SortCreated:
		return []string{"created_at:desc", idAsc}
	}
	return nil
}

// threadHit is what a hit on a thread carries that a search reads.
type threadHit struct {
	RepoID    int64 `json:"repo_id"`
	Number    int   `json:"number"`
	Formatted struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	} `json:"_formatted"`
}

// threads re-reads the thread hits from Postgres under the set and drops
// the ones that are not there.
func (r *searchRun) threads(ctx context.Context, raw []json.RawMessage) ([]ThreadHit, error) {
	hits := make([]threadHit, 0, len(raw))
	refs := make([]store.IndexRef, 0, len(raw))
	for _, h := range raw {
		var hit threadHit
		if err := json.Unmarshal(h, &hit); err != nil {
			return nil, fmt.Errorf("decode a thread hit: %w", err)
		}
		hits = append(hits, hit)
		refs = append(refs, store.IndexRef{RepoID: hit.RepoID, Number: hit.Number})
	}
	rows, err := r.s.reader.SearchThreads(ctx, r.set, refs)
	if err != nil {
		return nil, err
	}
	out := make([]ThreadHit, 0, len(hits))
	for i := range hits {
		t, ok := rows[refs[i]]
		if !ok {
			continue
		}
		out = append(out, ThreadHit{
			SearchThread: t, TitleSegments: Segments(hits[i].Formatted.Title), Snippet: Segments(hits[i].Formatted.Body),
		})
	}
	return out, nil
}

// entryHit is what a hit on an entry carries that a search reads.
type entryHit struct {
	ID        string `json:"id"`
	Formatted struct {
		Body string `json:"body"`
	} `json:"_formatted"`
}

// comments re-reads the entry hits from Postgres under the set and
// drops the ones that are not there.
func (r *searchRun) comments(ctx context.Context, raw []json.RawMessage) ([]CommentHit, error) {
	hits := make([]entryHit, 0, len(raw))
	refs := make([]store.EntryRef, 0, len(raw))
	for _, h := range raw {
		var hit entryHit
		if err := json.Unmarshal(h, &hit); err != nil {
			return nil, fmt.Errorf("decode a comment hit: %w", err)
		}
		cut := strings.LastIndexByte(hit.ID, '-')
		id, err := strconv.ParseInt(hit.ID[cut+1:], 10, 64)
		if cut < 1 || err != nil {
			return nil, fmt.Errorf("a comment hit with id %q", hit.ID)
		}
		hits = append(hits, hit)
		refs = append(refs, store.EntryRef{Kind: hit.ID[:cut], ID: id})
	}
	rows, err := r.s.reader.SearchEntries(ctx, r.set, refs)
	if err != nil {
		return nil, err
	}
	out := make([]CommentHit, 0, len(hits))
	for i := range hits {
		e, ok := rows[refs[i]]
		if !ok {
			continue
		}
		out = append(out, CommentHit{SearchEntry: e, Snippet: Segments(hits[i].Formatted.Body)})
	}
	return out, nil
}

// facets turns Meilisearch's counts into the answer's, with repository
// ids named only for repositories in the set.
func (r *searchRun) facets(raw map[string]map[string]int) Facets {
	values := func(attr string) []FacetValue {
		out := make([]FacetValue, 0, len(raw[attr]))
		for v, n := range raw[attr] {
			out = append(out, FacetValue{Value: v, Count: n})
		}
		slices.SortFunc(out, func(a, b FacetValue) int {
			if a.Count != b.Count {
				return b.Count - a.Count
			}
			return strings.Compare(a.Value, b.Value)
		})
		return out
	}
	f := Facets{
		Kind: values("kind"), State: values(fieldState), Bot: values("author_is_bot"),
		Author: values("author"), Label: values("labels"),
	}
	for _, v := range values(fieldRepoID) {
		id, err := strconv.ParseInt(v.Value, 10, 64)
		if err != nil || !r.set.Contains(id) {
			continue
		}
		if name, ok := r.names[id]; ok {
			f.Repo = append(f.Repo, RepoFacet{RepoName: name, Count: v.Count})
		}
	}
	return f
}

// Segments splits a formatted field at Meilisearch's marks.
func Segments(formatted string) []Segment {
	var out []Segment
	rest := formatted
	for rest != "" {
		start := strings.Index(rest, search.MarkStart)
		if start < 0 {
			out = append(out, Segment{Text: rest})
			break
		}
		if start > 0 {
			out = append(out, Segment{Text: rest[:start]})
		}
		rest = rest[start+len(search.MarkStart):]
		end := strings.Index(rest, search.MarkEnd)
		if end < 0 {
			out = append(out, Segment{Text: rest, Mark: true})
			break
		}
		if end > 0 {
			out = append(out, Segment{Text: rest[:end], Mark: true})
		}
		rest = rest[end+len(search.MarkEnd):]
	}
	return out
}

// A search page token is the page number; the query is the caller's to
// send again.
func encodeSearchPage(page int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("p" + strconv.Itoa(page)))
}

func decodeSearchPage(token string) (int, error) {
	if token == "" {
		return 1, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < 2 || raw[0] != 'p' {
		return 0, ErrBadPageToken
	}
	page, err := strconv.Atoi(string(raw[1:]))
	if err != nil || page < 2 || page > maxSearchHits {
		return 0, ErrBadPageToken
	}
	return page, nil
}
