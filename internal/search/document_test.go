package search

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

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
				ReviewDecision: "APPROVED", Checks: "success", JiraKeys: []string{},
				CreatedAt: opened.Unix(), UpdatedAt: closed.Unix(), ClosedAt: closed.Unix(),
			},
		},
		{
			name: "an open issue has empty lists and no close",
			in:   &Thread{RepoID: 7, Number: 3, Kind: "issue", State: "open", Title: "Flaky", CreatedAt: opened, UpdatedAt: opened},
			want: ThreadDocument{
				ID: "7-3", RepoID: 7, Number: 3, Kind: "issue", State: "open", Title: "Flaky",
				Labels: []string{}, Assignees: []string{}, Paths: []string{}, JiraKeys: []string{},
				CreatedAt: opened.Unix(), UpdatedAt: opened.Unix(),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ThreadDoc(tt.in)
			if diff := cmp.Diff(tt.want, got); diff != "" {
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
