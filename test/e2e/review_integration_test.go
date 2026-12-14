//go:build integration

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/test/fakegithub"
)

// diffMarker is text that is only ever in a patch GitHub serves: no
// title, comment or stored diff hunk carries it.
const diffMarker = "difftext-9c1e77"

const (
	apiPull   = "/repos/acme/api/pulls/1"
	largePull = "/repos/acme/api/pulls/2"
)

// get reads a path as session and decodes a 200 into out.
func (s *signInStack) get(path, session string, out any) int {
	s.t.Helper()
	a := s.call(http.MethodGet, path, session, nil)
	if a.status == http.StatusOK {
		if err := json.Unmarshal(a.body, out); err != nil {
			s.t.Fatalf("GET %s answered %s: %v", path, a.body, err)
		}
	}
	return a.status
}

// requestsTo counts the requests the fake GitHub saw for a path.
func (s *signInStack) requestsTo(path string) int {
	var n int
	for _, r := range s.gh.Requests() {
		if r.Path == path {
			n++
		}
	}
	return n
}

// TestReview runs the review screen's reads and writes through the API
// against the fakes.
func TestReview(t *testing.T) {
	s := startSignIn(t)
	s.seedInbox(&api, bob, "review")
	files := []fakegithub.File{
		{Path: "a.go", Status: "MODIFIED", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-old\n+" + diffMarker},
		{Path: "huge.sql", Status: "MODIFIED", Additions: 90000},
	}
	s.gh.PutPull(fakegithub.PR{RepoID: api.ID, Number: 1, Files: files})
	s.gh.PutPull(fakegithub.PR{RepoID: api.ID, Number: 2, Files: files, DiffTooLarge: true})
	alice, bobs := s.signIn("alice"), s.signIn("bob")

	t.Run("the header says who is asking", func(t *testing.T) {
		var mine, theirs gen.Pull
		if status := s.get("/repos/acme/api/pulls/4", bobs, &mine); status != http.StatusOK || !mine.IsAuthor {
			t.Errorf("GET #4 as bob = %d, author %t, want 200 as its author", status, mine.IsAuthor)
		}
		if status := s.get(apiPull, bobs, &theirs); status != http.StatusOK || theirs.IsAuthor {
			t.Errorf("GET #1 as bob = %d, author %t, want 200 and not its author", status, theirs.IsAuthor)
		}
		if theirs.Title != "review change 1" || theirs.Checks != gen.PullChecksPassing || theirs.Repository.Name != "api" ||
			theirs.HeadSha != "review-head-1" || len(theirs.Labels) != 1 {
			t.Errorf("GET #1 = %+v", theirs)
		}
		if !strings.HasSuffix(theirs.Url, "/acme/api/pull/1") {
			t.Errorf("GET #1 url = %s", theirs.Url)
		}
	})

	t.Run("the diff is read from GitHub once and then from memory", func(t *testing.T) {
		var first, second gen.Diff
		if status := s.get(apiPull+"/diff", alice, &first); status != http.StatusOK {
			t.Fatalf("GET diff as alice = %d, want 200", status)
		}
		if !strings.Contains(first.Patch, "diff --git a/a.go b/a.go") || !strings.Contains(first.Patch, diffMarker) || first.Partial {
			t.Errorf("GET diff = %+v, want the whole diff", first)
		}
		if status := s.get(apiPull+"/diff", bobs, &second); status != http.StatusOK || second.Patch != first.Patch {
			t.Errorf("GET diff as bob = %d, want the same diff", status)
		}
		if got := s.requestsTo("/repos/acme/api/pulls/1"); got != 1 {
			t.Errorf("GitHub was asked for the diff %d times, want 1", got)
		}
	})

	t.Run("a diff GitHub refuses for size comes from the files listing, marked partial", func(t *testing.T) {
		var got gen.Diff
		if status := s.get(largePull+"/diff", alice, &got); status != http.StatusOK {
			t.Fatalf("GET diff of #2 = %d, want 200", status)
		}
		if !got.Partial || !strings.Contains(got.Patch, diffMarker) {
			t.Errorf("GET diff of #2 = partial %t, patch %q", got.Partial, got.Patch)
		}
		if len(got.Omitted) != 1 || got.Omitted[0].Path != "huge.sql" || got.Omitted[0].Additions != 90000 {
			t.Errorf("GET diff of #2 omitted %+v, want huge.sql", got.Omitted)
		}
		if !strings.HasSuffix(got.Url, "/acme/api/pull/2/files") {
			t.Errorf("GET diff of #2 url = %s", got.Url)
		}
	})

	t.Run("existing comments come with their place in the diff", func(t *testing.T) {
		var got gen.ReviewCommentList
		if status := s.get(apiPull+"/comments", bobs, &got); status != http.StatusOK || len(got.Items) != 1 {
			t.Fatalf("GET comments = %d with %d items, want 200 with 1", status, len(got.Items))
		}
		c := got.Items[0]
		if c.Path != "review.go" || c.Side != gen.RIGHT || c.Line == nil || *c.Line != 1 || c.Outdated || !strings.HasPrefix(c.DiffHunk, "@@") {
			t.Errorf("the comment = %+v, want review.go RIGHT line 1 with its hunk", c)
		}
	})

	head := "d31467b0000000000000000000000000000000aa"
	t.Run("a draft and a viewed mark survive signing in again", func(t *testing.T) {
		draft := map[string]any{
			"head_sha": head, "body": "nearly there",
			"comments": []map[string]any{{"id": "c1", "path": "a.go", "side": "RIGHT", "line": 1, "body": "why this?"}},
		}
		if a := s.call(http.MethodPut, apiPull+"/draft", bobs, draft); a.status != http.StatusOK {
			t.Fatalf("PUT draft = %d %s, want 200", a.status, a.body)
		}
		viewed := map[string]any{"head_sha": head, "path": "a.go", "viewed": true}
		if a := s.call(http.MethodPut, apiPull+"/viewed", bobs, viewed); a.status != http.StatusOK {
			t.Fatalf("PUT viewed = %d %s, want 200", a.status, a.body)
		}
		if a := s.call(http.MethodDelete, "/session", bobs, nil); a.status != http.StatusNoContent {
			t.Fatalf("DELETE /session = %d, want 204", a.status)
		}
		if status := s.get(apiPull+"/draft?head_sha="+head, bobs, new(gen.Draft)); status != http.StatusUnauthorized {
			t.Fatalf("GET draft on the old session = %d, want 401", status)
		}
		bobs = s.signIn("bob")
		var got gen.Draft
		if status := s.get(apiPull+"/draft?head_sha="+head, bobs, &got); status != http.StatusOK {
			t.Fatalf("GET draft = %d, want 200", status)
		}
		if got.Body != "nearly there" || len(got.Comments) != 1 || got.Comments[0].Body != "why this?" || got.Comments[0].Line != 1 {
			t.Errorf("the draft after signing in again = %+v", got)
		}
		if len(got.Viewed) != 1 || got.Viewed[0] != "a.go" || got.UpdatedAt == nil {
			t.Errorf("the draft after signing in again: viewed %v, updated %v", got.Viewed, got.UpdatedAt)
		}

		var others gen.Draft
		if status := s.get(apiPull+"/draft?head_sha="+head, alice, &others); status != http.StatusOK || others.Body != "" || len(others.Viewed) != 0 {
			t.Errorf("alice's draft = %d %+v, want her own, which is empty", status, others)
		}
		var moved gen.Draft
		if status := s.get(apiPull+"/draft?head_sha=feedface", bobs, &moved); status != http.StatusOK || moved.Body != "" || len(moved.Viewed) != 0 {
			t.Errorf("bob's draft at another head = %d %+v, want nothing", status, moved)
		}
		if a := s.call(
			http.MethodPut,
			apiPull+"/draft",
			bobs,
			map[string]any{"head_sha": "main", "body": "", "comments": []any{}},
		); a.status != http.StatusBadRequest {
			t.Errorf("PUT draft at head_sha main = %d, want 400", a.status)
		}
	})

	t.Run("someone who loses the repository cannot read its diff, cached or not", func(t *testing.T) {
		before := s.requestsTo("/repos/acme/api/pulls/1")
		s.gh.SetRole("bob", api.ID, "")
		s.markStale(bob)
		for _, suffix := range []string{"", "/diff", "/comments", "/draft?head_sha=" + head} {
			if a := s.call(http.MethodGet, apiPull+suffix, bobs, nil); a.status != http.StatusNotFound {
				t.Errorf("GET %s as bob after losing access = %d %s, want 404", apiPull+suffix, a.status, a.body)
			}
		}
		// The copy is still there for someone who may read it, and it
		// was not fetched again for bob.
		var got gen.Diff
		if status := s.get(apiPull+"/diff", alice, &got); status != http.StatusOK || !strings.Contains(got.Patch, diffMarker) {
			t.Errorf("GET diff as alice = %d, want the cached diff", status)
		}
		if after := s.requestsTo("/repos/acme/api/pulls/1"); after != before {
			t.Errorf("GitHub was asked for the diff %d more times, want none", after-before)
		}
	})

	t.Run("no diff text is in Postgres", func(t *testing.T) {
		rows, err := s.owner.Query(
			t.Context(),
			`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`,
		)
		if err != nil {
			t.Fatal(err)
		}
		var tables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		if err := rows.Err(); err != nil || len(tables) < 10 {
			t.Fatalf("listed %d tables, %v: the check is not reading the schema", len(tables), err)
		}
		for _, table := range tables {
			var n int
			// The table names come from the catalogue, not from input.
			query := fmt.Sprintf(`SELECT count(*) FROM %q AS t WHERE t::text LIKE '%%' || $1 || '%%'`, table)
			if err := s.owner.QueryRow(t.Context(), query, diffMarker).Scan(&n); err != nil {
				t.Fatalf("search %s: %v", table, err)
			}
			if n != 0 {
				t.Errorf("%d rows of %s hold text from a diff", n, table)
			}
		}
		// The search finds what is stored: a draft comment is.
		var n int
		if err := s.owner.QueryRow(t.Context(), `SELECT count(*) FROM review_drafts AS t WHERE t::text LIKE '%why this?%'`).
			Scan(&n); err != nil ||
			n != 1 {
			t.Errorf("the same search finds the draft comment in %d rows, %v, want 1", n, err)
		}
	})
}
