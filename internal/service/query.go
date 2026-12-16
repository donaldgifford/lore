package service

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The prefixes a search query understands (DESIGN-0001, "Threads and
// search"). A word with any other prefix is text, so that a pasted error
// message (`error: connection refused`) still searches.
const (
	PrefixOrg       = "org"
	PrefixRepo      = "repo"
	PrefixAuthor    = "author"
	PrefixCommenter = "commenter"
	PrefixAssignee  = "assignee"
	PrefixLabel     = "label"
	PrefixPath      = "path"
	PrefixIs        = "is"
	PrefixReview    = "review"
	PrefixChecks    = "checks"
	PrefixBefore    = "before"
	PrefixAfter     = "after"
)

// The values of is:, review: and checks:.
const (
	IsPR     = "pr"
	IsIssue  = "issue"
	IsOpen   = "open"
	IsClosed = "closed"
	IsMerged = "merged"
	IsDraft  = "draft"
	IsBot    = "bot"

	ReviewApproved         = "approved"
	ReviewChangesRequested = "changes_requested"
	ReviewRequired         = "required"
	ReviewNone             = "none"

	ChecksPassing = "passing"
	ChecksFailing = "failing"
	ChecksPending = "pending"
	ChecksNone    = "none"
)

// Me stands for the person searching wherever a login goes.
const Me = "@me"

// MaxQueryBytes is the longest query a search takes.
const MaxQueryBytes = 512

// Term is one thing a query asks for: a prefix and its value, or text
// when Prefix is empty. Negated is a leading -. Phrase is text that was
// in double quotes.
type Term struct {
	Prefix  string
	Value   string
	Negated bool
	Phrase  bool
}

// Ref is a thread named outright: acme/api#418, #418, or a GitHub URL.
// Owner and Name are empty for #418, which means any repository.
type Ref struct {
	Owner, Name string
	Number      int
}

// Query is a search as a person typed it, read: its terms in order, and
// the threads it names outright.
type Query struct {
	Terms []Term
	Refs  []Ref
}

// QueryError is a known prefix with a value it cannot take: what a
// transport answers 400 with.
type QueryError struct {
	Prefix, Value string
	// Expected says what the prefix takes, for a person to read.
	Expected string
}

func (e *QueryError) Error() string {
	if e.Value == "" {
		return fmt.Sprintf("%s: needs a value: %s", e.Prefix, e.Expected)
	}
	return fmt.Sprintf("%s:%s is not understood: %s takes %s", e.Prefix, e.Value, e.Prefix, e.Expected)
}

// ErrQueryTooLong is a query over MaxQueryBytes.
var ErrQueryTooLong = fmt.Errorf("a search is at most %d bytes", MaxQueryBytes)

var (
	// login is a GitHub account name, or an App's bot account.
	login = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\[bot\])?$`)
	// repoName is owner/name or name.
	repoName = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?/)?[A-Za-z0-9._-]+$`)
	// shortRef is acme/api#418 or #418.
	shortRef = regexp.MustCompile(`^(?:([A-Za-z0-9-]+)/([A-Za-z0-9._-]+))?#(\d{1,9})$`)
	// threadPath is a GitHub URL's path to an issue or a pull request,
	// and anything after it (/files, #issuecomment-1).
	threadPath = regexp.MustCompile(`^/([A-Za-z0-9-]+)/([A-Za-z0-9._-]+)/(?:pull|issues)/(\d{1,9})(?:/.*)?$`)
)

// expectLogin is what a prefix naming a person takes.
const expectLogin = "a login or @me"

// expected is what each prefix takes, for QueryError.
var expected = map[string]string{
	PrefixOrg:       "an account name",
	PrefixRepo:      "owner/name or a name",
	PrefixAuthor:    expectLogin,
	PrefixCommenter: expectLogin,
	PrefixAssignee:  expectLogin,
	PrefixLabel:     "a label's name",
	PrefixPath:      "a file or a directory",
	PrefixIs:        "pr, issue, open, closed, merged, draft or bot",
	PrefixReview:    "approved, changes_requested, required or none",
	PrefixChecks:    "passing, failing, pending or none",
	PrefixBefore:    "a date, YYYY-MM-DD",
	PrefixAfter:     "a date, YYYY-MM-DD",
}

// ParseQuery reads what a person typed. me is their login, which @me
// stands for. Words are split on spaces, except inside double quotes,
// which make a phrase of text or a value with spaces (label:"good first
// issue"). A leading - negates a word or a prefix.
func ParseQuery(q, me string) (Query, error) {
	if len(q) > MaxQueryBytes {
		return Query{}, ErrQueryTooLong
	}
	var out Query
	for _, word := range splitWords(q) {
		t, ref, err := parseWord(word, me)
		switch {
		case err != nil:
			return Query{}, err
		case ref != nil:
			out.Refs = append(out.Refs, *ref)
		case t.Value != "" || t.Prefix != "":
			out.Terms = append(out.Terms, t)
		}
	}
	return out, nil
}

// splitWords splits q on spaces outside double quotes. A quote left open
// runs to the end.
func splitWords(q string) []string {
	var (
		words []string
		cur   strings.Builder
		in    bool
	)
	for _, r := range q {
		switch {
		case r == '"':
			in = !in
			cur.WriteRune(r)
		case unicode.IsSpace(r) && !in:
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

// unquote takes the quotes off a value, and reports whether it had them.
func unquote(s string) (string, bool) {
	if strings.HasPrefix(s, `"`) {
		return strings.TrimSuffix(strings.TrimPrefix(s, `"`), `"`), true
	}
	return s, false
}

// parseWord reads one word: a ref, a prefix with its value, or text.
func parseWord(word, me string) (Term, *Ref, error) {
	if ref := parseRef(word); ref != nil {
		return Term{}, ref, nil
	}
	t := Term{}
	rest := word
	if len(rest) > 1 && rest[0] == '-' {
		t.Negated, rest = true, rest[1:]
	}
	if name, value, ok := strings.Cut(rest, ":"); ok && !strings.HasPrefix(rest, `"`) {
		prefix := strings.ToLower(name)
		if _, known := expected[prefix]; known {
			v, _ := unquote(value)
			norm, err := prefixValue(prefix, strings.TrimSpace(v), me)
			if err != nil {
				return Term{}, nil, err
			}
			t.Prefix, t.Value = prefix, norm
			return t, nil, nil
		}
	}
	t.Value, t.Phrase = unquote(rest)
	if t.Value == "" {
		return Term{}, nil, nil
	}
	return t, nil, nil
}

// parseRef reads acme/api#418, #418, or a GitHub URL of an issue or a
// pull request.
func parseRef(word string) *Ref {
	if m := shortRef.FindStringSubmatch(word); m != nil {
		n, err := strconv.Atoi(m[3])
		if err != nil || n < 1 {
			return nil
		}
		return &Ref{Owner: m[1], Name: m[2], Number: n}
	}
	u, err := url.Parse(word)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, "github.com") {
		return nil
	}
	m := threadPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil
	}
	n, err := strconv.Atoi(m[3])
	if err != nil || n < 1 {
		return nil
	}
	return &Ref{Owner: m[1], Name: m[2], Number: n}
}

// prefixValue checks and normalizes a known prefix's value.
func prefixValue(prefix, v, me string) (string, error) {
	if v != "" {
		if norm, ok := normalizers[prefix](v, me); ok {
			return norm, nil
		}
	}
	return "", &QueryError{Prefix: prefix, Value: v, Expected: expected[prefix]}
}

// oneOf normalizes a word that must be one of words, case-blind, with
// fix applied first.
func oneOf(fix func(string) string, words ...string) func(v, me string) (string, bool) {
	return func(v, _ string) (string, bool) {
		v = fix(strings.ToLower(v))
		return v, slices.Contains(words, v)
	}
}

func person(v, me string) (string, bool) {
	if strings.EqualFold(v, Me) {
		return me, me != ""
	}
	return v, login.MatchString(v)
}

func date(v, _ string) (string, bool) {
	_, err := time.Parse(time.DateOnly, v)
	return v, err == nil
}

func same(v string) string { return v }

// normalizers check each prefix's value and put it in the form the
// filter uses.
var normalizers = map[string]func(v, me string) (string, bool){
	PrefixOrg: func(v, _ string) (string, bool) {
		return v, login.MatchString(v) && !strings.HasSuffix(v, "[bot]")
	},
	PrefixRepo:      func(v, _ string) (string, bool) { return v, repoName.MatchString(v) },
	PrefixAuthor:    person,
	PrefixCommenter: person,
	PrefixAssignee:  person,
	PrefixLabel:     func(v, _ string) (string, bool) { return v, true },
	PrefixPath: func(v, _ string) (string, bool) {
		v = strings.Trim(v, "/")
		return v, v != ""
	},
	PrefixIs: oneOf(same, IsPR, IsIssue, IsOpen, IsClosed, IsMerged, IsDraft, IsBot),
	PrefixReview: oneOf(
		func(v string) string { return strings.ReplaceAll(v, "-", "_") },
		ReviewApproved,
		ReviewChangesRequested,
		ReviewRequired,
		ReviewNone,
	),
	PrefixChecks: oneOf(same, ChecksPassing, ChecksFailing, ChecksPending, ChecksNone),
	PrefixBefore: date,
	PrefixAfter:  date,
}

// Text is the query's text for the index: its words in order, phrases
// quoted and negated words with their -, as Meilisearch reads them.
func (q *Query) Text() string {
	var parts []string
	for _, t := range q.Terms {
		if t.Prefix != "" {
			continue
		}
		v := t.Value
		if t.Phrase {
			v = `"` + strings.ReplaceAll(v, `"`, "") + `"`
		}
		if t.Negated {
			v = "-" + v
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " ")
}

// values is every value of one prefix, split by whether it was negated.
func (q *Query) values(prefix string) (with, without []string) {
	for _, t := range q.Terms {
		if t.Prefix != prefix {
			continue
		}
		if t.Negated {
			without = append(without, t.Value)
		} else {
			with = append(with, t.Value)
		}
	}
	return with, without
}
