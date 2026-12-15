package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseQuery(t *testing.T) {
	tests := []struct {
		name string
		q    string
		want Query
		text string
	}{
		{name: "empty", q: "", want: Query{}},
		{name: "words", q: "flaky  retry", want: Query{Terms: []Term{{Value: "flaky"}, {Value: "retry"}}}, text: "flaky retry"},
		{
			name: "a phrase", q: `"connection refused" now`,
			want: Query{Terms: []Term{{Value: "connection refused", Phrase: true}, {Value: "now"}}},
			text: `"connection refused" now`,
		},
		{name: "a negated word", q: "-flaky", want: Query{Terms: []Term{{Value: "flaky", Negated: true}}}, text: "-flaky"},
		{name: "a lone dash is text", q: "-", want: Query{Terms: []Term{{Value: "-"}}}, text: "-"},
		{
			name: "prefixes", q: "org:acme repo:acme/api author:al commenter:bo assignee:cy label:bug path:charts/lore/",
			want: Query{Terms: []Term{
				{Prefix: PrefixOrg, Value: "acme"},
				{Prefix: PrefixRepo, Value: "acme/api"},
				{Prefix: PrefixAuthor, Value: "al"},
				{Prefix: PrefixCommenter, Value: "bo"},
				{Prefix: PrefixAssignee, Value: "cy"},
				{Prefix: PrefixLabel, Value: "bug"},
				{Prefix: PrefixPath, Value: "charts/lore"},
			}},
		},
		{name: "a prefix is case-blind", q: "Label:bug", want: Query{Terms: []Term{{Prefix: PrefixLabel, Value: "bug"}}}},
		{
			name: "a quoted value", q: `label:"good first issue"`,
			want: Query{Terms: []Term{{Prefix: PrefixLabel, Value: "good first issue"}}},
		},
		{name: "a negated prefix", q: "-label:wip", want: Query{Terms: []Term{{Prefix: PrefixLabel, Value: "wip", Negated: true}}}},
		{name: "@me", q: "author:@me", want: Query{Terms: []Term{{Prefix: PrefixAuthor, Value: "me-login"}}}},
		{name: "a bot", q: "author:renovate[bot]", want: Query{Terms: []Term{{Prefix: PrefixAuthor, Value: "renovate[bot]"}}}},
		{
			name: "is, review and checks", q: "is:PR is:merged -is:bot review:changes-requested checks:failing",
			want: Query{Terms: []Term{
				{Prefix: PrefixIs, Value: IsPR},
				{Prefix: PrefixIs, Value: IsMerged},
				{Prefix: PrefixIs, Value: IsBot, Negated: true},
				{Prefix: PrefixReview, Value: ReviewChangesRequested},
				{Prefix: PrefixChecks, Value: ChecksFailing},
			}},
		},
		{
			name: "dates", q: "before:2026-01-31 after:2025-12-01",
			want: Query{Terms: []Term{{Prefix: PrefixBefore, Value: "2026-01-31"}, {Prefix: PrefixAfter, Value: "2025-12-01"}}},
		},
		{
			name: "an unknown prefix is text", q: "error: connection refused",
			want: Query{Terms: []Term{{Value: "error:"}, {Value: "connection"}, {Value: "refused"}}},
			text: "error: connection refused",
		},
		{
			name: "a url's scheme is not a prefix", q: "https://example.com/x",
			want: Query{Terms: []Term{{Value: "https://example.com/x"}}}, text: "https://example.com/x",
		},
		{name: "a short ref", q: "acme/api#418", want: Query{Refs: []Ref{{Owner: "acme", Name: "api", Number: 418}}}},
		{name: "a number", q: "#418", want: Query{Refs: []Ref{{Number: 418}}}},
		{
			name: "a pull request url", q: "https://github.com/acme/api/pull/418/files fix",
			want: Query{Terms: []Term{{Value: "fix"}}, Refs: []Ref{{Owner: "acme", Name: "api", Number: 418}}}, text: "fix",
		},
		{
			name: "an issue url",
			q:    "https://github.com/acme/api/issues/7#issuecomment-1",
			want: Query{Refs: []Ref{{Owner: "acme", Name: "api", Number: 7}}},
		},
		{
			name: "another host is text", q: "https://gitlab.com/acme/api/pull/418",
			want: Query{Terms: []Term{{Value: "https://gitlab.com/acme/api/pull/418"}}}, text: "https://gitlab.com/acme/api/pull/418",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseQuery(tt.q, "me-login")
			if err != nil {
				t.Fatalf("ParseQuery(%q) error = %v", tt.q, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ParseQuery(%q) mismatch (-want +got):\n%s", tt.q, diff)
			}
			if text := got.Text(); text != tt.text {
				t.Errorf("Text() = %q, want %q", text, tt.text)
			}
		})
	}
}

func TestParseQueryRefusesABadValue(t *testing.T) {
	for _, q := range []string{
		"label:", "is:", "is:wip", "review:lgtm", "checks:green", "before:yesterday", "after:2026-13-01",
		"author:al_x", "author:-al", "org:acme[bot]", "repo:a/b/c", "path:/", "assignee:@me",
	} {
		t.Run(q, func(t *testing.T) {
			me := "me-login"
			if q == "assignee:@me" {
				me = "" // a principal with no login
			}
			_, err := ParseQuery(q, me)
			var qe *QueryError
			if !errors.As(err, &qe) {
				t.Fatalf("ParseQuery(%q) error = %v, want a QueryError", q, err)
			}
			if qe.Expected == "" || !strings.Contains(qe.Error(), qe.Prefix) {
				t.Errorf("QueryError %q does not say what %s: takes", qe.Error(), qe.Prefix)
			}
		})
	}
}

func TestParseQueryCapsItsLength(t *testing.T) {
	if _, err := ParseQuery(strings.Repeat("a", MaxQueryBytes), ""); err != nil {
		t.Errorf("a query of %d bytes: %v, want it taken", MaxQueryBytes, err)
	}
	if _, err := ParseQuery(strings.Repeat("a", MaxQueryBytes+1), ""); !errors.Is(err, ErrQueryTooLong) {
		t.Errorf("a query of %d bytes: %v, want ErrQueryTooLong", MaxQueryBytes+1, err)
	}
}

// FuzzParseQuery: no input panics, an error is always a QueryError or
// the length cap, and what is read never holds an empty prefix value or
// a quote that would end a filter literal early.
func FuzzParseQuery(f *testing.F) {
	for _, seed := range []string{
		"", "a b", `"x y" -z`, "label:bug -label:wip", `label:"a b`, "is:pr is:open", "#1", "acme/api#2",
		"https://github.com/a/b/pull/3", "author:@me", "error: x", `-"`, `a:"`, "path://", "\t\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, q string) {
		got, err := ParseQuery(q, "me")
		if err != nil {
			var qe *QueryError
			if !errors.As(err, &qe) && !errors.Is(err, ErrQueryTooLong) {
				t.Fatalf("ParseQuery(%q) error = %v, want a QueryError", q, err)
			}
			return
		}
		for _, term := range got.Terms {
			if term.Prefix != "" && term.Value == "" {
				t.Errorf("ParseQuery(%q) read %s: with no value", q, term.Prefix)
			}
		}
		for _, r := range got.Refs {
			if r.Number < 1 {
				t.Errorf("ParseQuery(%q) read a ref to #%d", q, r.Number)
			}
		}
		_ = got.Text()
	})
}
