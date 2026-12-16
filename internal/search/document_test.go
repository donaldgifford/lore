package search

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// noDigest leaves the digest to TestDigest.
var noDigest = cmp.Options{
	cmpopts.IgnoreFields(ThreadDocument{}, "Digest"),
	cmpopts.IgnoreFields(EntryDocument{}, "Digest"),
}

var (
	opened = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	closed = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
)

func pull() *Thread {
	return &Thread{
		RepoID: 7, Number: 42, Kind: "pull", State: "merged", Title: "Retry the webhook", Body: "It times out.",
		Author: "renovate[bot]", AuthorIsBot: true,
		Labels: []string{"deps", "bug", "deps"}, Assignees: []string{"bo", "al"},
		Paths:          []string{"internal/ingest/handler.go", "go.mod", "internal/ingest/doc.go"},
		ReviewDecision: "APPROVED", Checks: "success",
		CreatedAt: opened, UpdatedAt: closed, ClosedAt: &closed,
	}
}

func TestThreadDoc(t *testing.T) {
	tests := []struct {
		name string
		in   *Thread
		want ThreadDocument
	}{
		{
			name: "a pull request",
			in:   pull(),
			want: ThreadDocument{
				ID: "7-42", RepoID: 7, Number: 42, Kind: "pull", State: "merged", Title: "Retry the webhook", Body: "It times out.",
				Author: "renovate[bot]", AuthorIsBot: true,
				Labels: []string{"bug", "deps"}, Assignees: []string{"al", "bo"},
				Paths:          []string{"go.mod", "internal/ingest/doc.go", "internal/ingest/handler.go"},
				Dirs:           []string{"internal", "internal/ingest"},
				ReviewDecision: "APPROVED", Checks: "success", JiraKeys: []string{},
				CreatedAt: opened.Unix(), UpdatedAt: closed.Unix(), ClosedAt: closed.Unix(),
			},
		},
		{
			name: "an open issue has empty lists and no close",
			in:   &Thread{RepoID: 7, Number: 3, Kind: "issue", State: "open", Title: "Flaky", CreatedAt: opened, UpdatedAt: opened},
			want: ThreadDocument{
				ID: "7-3", RepoID: 7, Number: 3, Kind: "issue", State: "open", Title: "Flaky",
				Labels: []string{}, Assignees: []string{}, Paths: []string{}, Dirs: []string{}, JiraKeys: []string{},
				CreatedAt: opened.Unix(), UpdatedAt: opened.Unix(),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ThreadDoc(tt.in)
			if diff := cmp.Diff(tt.want, got, noDigest); diff != "" {
				t.Errorf("ThreadDoc() mismatch (-want +got):\n%s", diff)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var back ThreadDocument
			if err := json.Unmarshal(raw, &back); err != nil || !cmp.Equal(back, got) {
				t.Errorf("document does not survive JSON: %v", err)
			}
		})
	}
}

func TestEntryDoc(t *testing.T) {
	e := &Entry{Kind: "review_comment", ID: 9001, Author: "al", Body: "Why retry here?", CreatedAt: closed}
	want := EntryDocument{
		ID: "review_comment-9001", RepoID: 7, Number: 42, EntryKind: "review_comment", Commenter: "al",
		Body: "Why retry here?", CreatedAt: closed.Unix(),
		Title: "Retry the webhook", Kind: "pull", State: "merged", Labels: []string{"bug", "deps"},
		Author: "renovate[bot]", AuthorIsBot: true, Assignees: []string{"al", "bo"},
		Paths:          []string{"go.mod", "internal/ingest/doc.go", "internal/ingest/handler.go"},
		Dirs:           []string{"internal", "internal/ingest"},
		ReviewDecision: "APPROVED", Checks: "success",
	}
	if diff := cmp.Diff(want, EntryDoc(pull(), e), noDigest); diff != "" {
		t.Errorf("EntryDoc() mismatch (-want +got):\n%s", diff)
	}
}

func TestEntryDocCopiesTheFirstPaths(t *testing.T) {
	th := pull()
	th.Paths = nil
	for i := range MaxEntryPaths + 50 {
		th.Paths = append(th.Paths, fmt.Sprintf("f/%04d/x.go", MaxEntryPaths+50-i))
	}
	doc := EntryDoc(th, &Entry{Kind: "comment", ID: 1})
	got := doc.Paths
	if n := len(doc.Dirs); n != MaxEntryPaths+50+1 {
		t.Errorf("copy has %d directories, want every one of the thread's %d", n, MaxEntryPaths+50+1)
	}
	if len(got) != MaxEntryPaths || got[0] != "f/0001/x.go" || got[MaxEntryPaths-1] != fmt.Sprintf("f/%04d/x.go", MaxEntryPaths) {
		t.Errorf("copy has %d paths, %s to %s; want the first %d in path order", len(got), got[0], got[len(got)-1], MaxEntryPaths)
	}
	if n := len(ThreadDoc(th).Paths); n != MaxEntryPaths+50 {
		t.Errorf("thread document has %d paths, want all %d", n, MaxEntryPaths+50)
	}
}

func TestDigest(t *testing.T) {
	base := ThreadDoc(pull())
	if len(base.Digest) != 64 {
		t.Fatalf("digest %q is not a hex SHA-256", base.Digest)
	}
	reordered := pull()
	reordered.Labels = []string{"bug", "deps"}
	reordered.Paths = []string{"internal/ingest/doc.go", "go.mod", "internal/ingest/handler.go"}
	if got := ThreadDoc(reordered).Digest; got != base.Digest {
		t.Error("the same content in another order has another digest")
	}
	changes := map[string]func(*Thread){
		"title":  func(t *Thread) { t.Title += "!" },
		"state":  func(t *Thread) { t.State = "closed" },
		"label":  func(t *Thread) { t.Labels = append(t.Labels, "wip") },
		"path":   func(t *Thread) { t.Paths = t.Paths[1:] },
		"checks": func(t *Thread) { t.Checks = "failure" },
	}
	entry := &Entry{Kind: "comment", ID: 1, Body: "ok"}
	baseEntry := EntryDoc(pull(), entry).Digest
	for name, change := range changes {
		th := pull()
		change(th)
		if ThreadDoc(th).Digest == base.Digest {
			t.Errorf("a change of %s leaves the thread's digest", name)
		}
		if EntryDoc(th, entry).Digest == baseEntry {
			t.Errorf("a change of %s leaves the entry's digest", name)
		}
	}
	if EntryDoc(pull(), &Entry{Kind: "comment", ID: 1, Body: "ok!"}).Digest == baseEntry {
		t.Error("a change of body leaves the entry's digest")
	}
}

func TestDirs(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  []string
	}{
		{"none", nil, []string{}},
		{"a file at the root has none", []string{"go.mod"}, []string{}},
		{"every level", []string{"charts/lore/templates/api.yaml"}, []string{"charts", "charts/lore", "charts/lore/templates"}},
		{"shared levels once", []string{"a/b/c.go", "a/b/d.go", "a/e.go"}, []string{"a", "a/b"}},
		{"a leading slash is not a directory", []string{"/x/y"}, []string{"/x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, Dirs(tt.paths)); diff != "" {
				t.Errorf("Dirs(%q) mismatch (-want +got):\n%s", tt.paths, diff)
			}
		})
	}
}

func TestChunks(t *testing.T) {
	docs := []EntryDocument{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	one, err := json.Marshal(&docs[0])
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		max  int
		want []int
	}{
		{"all fit", 10 * len(one), []int{3}},
		{"two a run", 2*len(one) + 2, []int{2, 1}},
		{"each over the limit", 1, []int{1, 1, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			for _, run := range Chunks(docs, tt.max) {
				got = append(got, len(run))
			}
			if !cmp.Equal(got, tt.want) {
				t.Errorf("runs %v, want %v", got, tt.want)
			}
		})
	}
	if Chunks([]EntryDocument{}, 10) != nil {
		t.Error("no documents give a run")
	}
}
