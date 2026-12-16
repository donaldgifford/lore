//go:build integration

package activities

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/search/searchtest"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/storetest"
)

// The containers the package's integration tests share: Postgres, and
// Meilisearch.
var (
	server *storetest.Server
	meili  *searchtest.Server
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	srv, err := storetest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := srv.Stop(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	server = srv

	ms, err := searchtest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := ms.Stop(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	meili = ms
	return m.Run()
}

// indexWriterDB is a migrated database and a writer that queues index
// rows, as the roles' does with a search block.
func indexWriterDB(t *testing.T) *store.Writer {
	t.Helper()
	ctx := t.Context()
	db := server.Database(t)
	if _, err := store.Migrate(ctx, db.OwnerDSN(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}
	pool, err := store.Open(ctx, db.WriterDSN())
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	t.Cleanup(pool.Close)
	return store.NewWriter(pool, store.WithIndex())
}

// memDoc is what memIndex keeps of a document.
type memDoc struct {
	digest string
	repoID int64
	number int
}

// memIndex is a pair of indexes in memory: an indexWriter that
// understands the two filters write sends.
type memIndex map[string]map[string]memDoc

var (
	inFilter     = regexp.MustCompile(`^repo_id IN \[([0-9, -]*)\]$`)
	threadFilter = regexp.MustCompile(`repo_id = (\d+)\) AND \(number = (\d+)`)
)

func (m memIndex) index(uid string) map[string]memDoc {
	if m[uid] == nil {
		m[uid] = map[string]memDoc{}
	}
	return m[uid]
}

func (m memIndex) Add(_ context.Context, uid string, docs any, _ int) error {
	ix := m.index(uid)
	switch docs := docs.(type) {
	case []search.ThreadDocument:
		for i := range docs {
			d := &docs[i]
			ix[d.ID] = memDoc{digest: d.Digest, repoID: d.RepoID, number: d.Number}
		}
	case []search.EntryDocument:
		for i := range docs {
			d := &docs[i]
			ix[d.ID] = memDoc{digest: d.Digest, repoID: d.RepoID, number: d.Number}
		}
	default:
		return fmt.Errorf("documents of type %T", docs)
	}
	return nil
}

func (m memIndex) Delete(_ context.Context, uid string, ids []string) error {
	for _, id := range ids {
		delete(m.index(uid), id)
	}
	return nil
}

func (m memIndex) DeleteWhere(_ context.Context, uid, filter string) error {
	match := func(memDoc) bool { return false }
	if g := inFilter.FindStringSubmatch(filter); g != nil {
		repos := map[int64]bool{}
		for _, s := range regexp.MustCompile(`-?\d+`).FindAllString(g[1], -1) {
			id, _ := strconv.ParseInt(s, 10, 64)
			repos[id] = true
		}
		match = func(d memDoc) bool { return repos[d.repoID] }
	} else {
		threads := map[store.IndexRef]bool{}
		for _, g := range threadFilter.FindAllStringSubmatch(filter, -1) {
			repo, _ := strconv.ParseInt(g[1], 10, 64)
			number, _ := strconv.Atoi(g[2])
			threads[store.IndexRef{RepoID: repo, Number: number}] = true
		}
		if len(threads) == 0 {
			return fmt.Errorf("a filter memIndex does not know: %q", filter)
		}
		match = func(d memDoc) bool { return threads[store.IndexRef{RepoID: d.repoID, Number: d.number}] }
	}
	ix := m.index(uid)
	maps.DeleteFunc(ix, func(_ string, d memDoc) bool { return match(d) })
	return nil
}

// digests is every document of the pair, by index and id.
func (m memIndex) digests() map[string]string {
	out := map[string]string{}
	for uid, ix := range m {
		for id, d := range ix {
			out[uid+"/"+id] = d.digest
		}
	}
	return out
}

// sequence generates one log of events on two repositories of its own:
// syncs, comments and reviews, edits and deletions, a label renamed and
// deleted, and the second repository leaving scope and being purged. It
// comes shuffled, with some events twice, so that the store sees them
// out of order and again.
func sequence(rng *rand.Rand, seq int) (events []store.Event, threads []store.IndexRef) {
	org := store.User{ID: 1, Login: "acme", Type: "Organization"}
	alice := store.User{ID: 11, Login: "alice", Type: "User"}
	base := int64(seq * 10)
	repos := []int64{base + 1, base + 2}
	at := func(m int) time.Time { return time.Date(2026, 6, 1, 12, m, 0, 0, time.UTC) }
	n := 0
	ev := func(observed int, m store.Mutation) {
		n++
		events = append(events, store.Event{
			Key: fmt.Sprintf("s%d:%d", seq, n), Source: store.SourceSync, InstallationID: 9001,
			ObservedAt: at(observed), Mutation: m,
		})
	}
	repo := func(id int64, inScope bool) *store.RepoUpserted {
		return &store.RepoUpserted{Repo: store.Repo{
			ID: id, Owner: org, Name: fmt.Sprintf("r%d", id), InstallationID: 9001, DefaultBranch: "main", InScope: inScope,
		}}
	}
	labels := []store.Label{{Name: "bug"}, {Name: "area/api"}, {Name: "ui"}}

	ev(0, &store.InstallationUpserted{Installation: store.Installation{
		ID: 9001, App: "lore", Account: org, RepositorySelection: "all",
	}})
	for _, r := range repos {
		ev(0, repo(r, true))
		for number := 1; number <= 3; number++ {
			threads = append(threads, store.IndexRef{RepoID: r, Number: number})
		}
	}
	for range 4 + rng.IntN(8) {
		r, number, t := repos[rng.IntN(2)], 1+rng.IntN(3), 1+rng.IntN(40)
		var picked []store.Label
		for _, l := range labels {
			if rng.IntN(2) == 0 {
				picked = append(picked, l)
			}
		}
		state := store.StateOpen
		if rng.IntN(4) == 0 {
			state = store.StateClosed
		}
		ev(t, &store.ThreadSynced{
			Thread: store.Thread{
				RepoID: r, Number: number, NodeID: fmt.Sprintf("PR_%d_%d", r, number),
				Title: fmt.Sprintf("Change %d as of %d", number, t), State: state, Author: &alice,
				BaseRef: "main", HeadRef: "f", HeadSHA: fmt.Sprintf("h%d", t), CreatedAt: at(0), UpdatedAt: at(t),
			},
			Labels: picked,
			Files:  []store.File{{Path: fmt.Sprintf("dir%d/a.go", t%3), Status: "modified"}},
		})
	}
	for range rng.IntN(10) {
		r, number, t := repos[rng.IntN(2)], 1+rng.IntN(3), 1+rng.IntN(40)
		// An entry belongs to one thread for good, as on GitHub: its id
		// says which.
		id := r*1000 + int64(number*10+rng.IntN(3))
		switch rng.IntN(4) {
		case 0:
			ev(t, &store.EntryDeleted{EntryKind: store.EntryComment, ID: id, RepoID: r, Number: number})
		case 1:
			ev(t, &store.EntryUpserted{Entry: store.Entry{
				Kind: store.EntryReview, ID: id + 50, RepoID: r, Number: number, Author: &alice,
				Body: fmt.Sprintf("review %d", t), State: "APPROVED", CreatedAt: at(t), UpdatedAt: at(t),
			}})
		default:
			ev(t, &store.EntryUpserted{Entry: store.Entry{
				Kind: store.EntryComment, ID: id, RepoID: r, Number: number, Author: &alice,
				Body: fmt.Sprintf("comment %d", t), CreatedAt: at(1), UpdatedAt: at(t),
			}})
		}
	}
	if rng.IntN(2) == 0 {
		ev(41, &store.LabelUpserted{RepoID: repos[0], Label: store.Label{Name: "defect"}, PreviousName: "bug"})
	}
	if rng.IntN(2) == 0 {
		ev(42, &store.LabelDeleted{RepoID: repos[0], Name: "area/api"})
	}
	if rng.IntN(3) == 0 {
		ev(43, repo(repos[1], false))
		ev(44, &store.RepoPurged{ID: repos[1]})
	}

	// Setup first, as an installation is always known before its
	// threads; the rest shuffled, and a few of them twice.
	rest := events[3:]
	rng.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	for range rng.IntN(4) {
		events = append(events, rest[rng.IntN(len(rest))])
	}
	return events, threads
}

// drain writes every index row waiting to ix, as IndexBatch does.
func drain(ctx context.Context, t *testing.T, w *store.Writer, ix memIndex, pair search.Pair) {
	t.Helper()
	for {
		claims, err := w.ClaimIndex(ctx, 1000, time.Minute)
		if err != nil {
			t.Fatalf("ClaimIndex() = %v", err)
		}
		if len(claims) == 0 {
			return
		}
		refs := make([]store.IndexRef, len(claims))
		ids := make([]int64, len(claims))
		for i, c := range claims {
			refs[i], ids[i] = c.Ref, c.ID
		}
		snap, err := w.IndexSnapshot(ctx, refs)
		if err != nil {
			t.Fatalf("IndexSnapshot() = %v", err)
		}
		ch := planIndex(refs, snap)
		if err := ch.write(ctx, ix, pair); err != nil {
			t.Fatalf("write() = %v", err)
		}
		if err := w.CompleteIndex(ctx, ids); err != nil {
			t.Fatalf("CompleteIndex() = %v", err)
		}
	}
}

// TestIndexMatchesARebuild: whatever order the events arrive in, with
// whatever repeated, and however the index rows are batched, the index
// the changes built holds what one built from empty holds. It is the
// store's TestRebuild, one layer further.
func TestIndexMatchesARebuild(t *testing.T) {
	ctx := t.Context()
	w := indexWriterDB(t)
	pair := search.PairNamed("eq")
	sequences := 1000
	if testing.Short() {
		sequences = 50
	}
	for seq := 1; seq <= sequences; seq++ {
		rng := rand.New(rand.NewPCG(uint64(seq), 2)) //nolint:gosec // a test's reproducible sequence
		events, threads := sequence(rng, seq)

		changed := memIndex{}
		for _, e := range events {
			if _, err := w.AppendAndApply(ctx, e); err != nil {
				t.Fatalf("sequence %d: AppendAndApply(%s) = %v", seq, e.Key, err)
			}
			if rng.IntN(3) == 0 {
				drain(ctx, t, w, changed, pair)
			}
		}
		drain(ctx, t, w, changed, pair)

		snap, err := w.IndexSnapshot(ctx, threads)
		if err != nil {
			t.Fatalf("IndexSnapshot() = %v", err)
		}
		rebuilt := memIndex{}
		ch := planIndex(threads, snap)
		if err := ch.write(ctx, rebuilt, pair); err != nil {
			t.Fatalf("write() = %v", err)
		}

		got, want := changed.digests(), rebuilt.digests()
		if !maps.Equal(got, want) {
			for id, d := range want {
				if got[id] != d {
					t.Errorf("sequence %d: %s is %q, a rebuild has %q", seq, id, got[id], d)
				}
			}
			for id := range got {
				if _, ok := want[id]; !ok {
					t.Errorf("sequence %d: %s is in the index, not in a rebuild", seq, id)
				}
			}
			t.FailNow()
		}
	}
}
