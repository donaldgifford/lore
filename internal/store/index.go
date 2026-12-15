package store

import (
	"context"
	"fmt"

	"github.com/donaldgifford/lore/internal/store/db"
)

// indexRefs is what an event changes in the search index if it applies,
// or nothing when the Writer does not index:
// the threads whose documents are built from what it writes, or the
// repository whose documents go. It is the one place that decides, so no
// caller has to remember to queue indexing.
//
// A thread's documents are its own and its entries', which copy the
// thread, so any change to a thread or an entry rewrites the thread. A
// label renamed or deleted changes every thread that carries it. A
// colour, a team, a hint that only adds to the timeline, and a
// repository's own fields change no document: nothing indexed holds
// them.
func indexRefs(ctx context.Context, q *db.Queries, m Mutation, index bool) ([]IndexRef, error) {
	if !index {
		return nil, nil
	}
	switch m := m.(type) {
	case *ThreadSynced, *ThreadHinted, *ThreadRemoved, *EntryUpserted, *EntryDeleted:
		repoID, number := m.thread()
		return []IndexRef{{RepoID: repoID, Number: number}}, nil
	case *LabelUpserted:
		if m.PreviousName == "" || m.PreviousName == m.Label.Name {
			return nil, nil
		}
		return labelled(ctx, q, m.RepoID, m.PreviousName)
	case *LabelDeleted:
		return labelled(ctx, q, m.RepoID, m.Name)
	case *RepoPurged:
		return []IndexRef{{RepoID: m.ID}}, nil
	}
	return nil, nil
}

// labelled is every thread of a repository that carries a label.
func labelled(ctx context.Context, q *db.Queries, repoID int64, name string) ([]IndexRef, error) {
	numbers, err := q.ListThreadsWithLabel(ctx, db.ListThreadsWithLabelParams{RepoID: repoID, Name: name})
	if err != nil {
		return nil, fmt.Errorf("list threads labelled %q: %w", name, err)
	}
	refs := make([]IndexRef, len(numbers))
	for i, n := range numbers {
		refs[i] = IndexRef{RepoID: repoID, Number: int(n)}
	}
	return refs, nil
}
