package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/donaldgifford/lore/internal/store/db"
)

// Backfill states of a repository.
const (
	BackfillPending = "pending"
	BackfillRunning = "running"
	BackfillDone    = "done"
)

// Installations returns the installations that have not been removed.
func (w *Writer) Installations(ctx context.Context) ([]db.Installation, error) {
	rows, err := db.New(w.pool).ListInstallations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list installations: %w", err)
	}
	return rows, nil
}

// Installation returns one installation, or ErrNotFound.
func (w *Writer) Installation(ctx context.Context, id int64) (db.Installation, error) {
	row, err := db.New(w.pool).GetInstallation(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Installation{}, fmt.Errorf("installation %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return db.Installation{}, fmt.Errorf("read installation %d: %w", id, err)
	}
	return row, nil
}

// InstallationRepos returns the repositories recorded for an
// installation that have not been removed, in scope or not.
func (w *Writer) InstallationRepos(ctx context.Context, installationID int64) ([]db.Repo, error) {
	rows, err := db.New(w.pool).ListInstallationRepos(ctx, installationID)
	if err != nil {
		return nil, fmt.Errorf("list repositories of installation %d: %w", installationID, err)
	}
	return rows, nil
}

// Repo returns one repository, or ErrNotFound.
func (w *Writer) Repo(ctx context.Context, id int64) (db.Repo, error) {
	row, err := db.New(w.pool).GetRepo(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Repo{}, fmt.Errorf("repository %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return db.Repo{}, fmt.Errorf("read repository %d: %w", id, err)
	}
	return row, nil
}

// ThreadKind returns what a stored thread is, and false for a thread
// the store does not hold.
func (w *Writer) ThreadKind(ctx context.Context, repoID int64, number int) (ThreadKind, bool, error) {
	kind, err := db.New(w.pool).GetThreadKind(ctx, db.GetThreadKindParams{RepoID: repoID, Number: i32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read the kind of thread %d/%d: %w", repoID, number, err)
	}
	return ThreadKind(kind), true, nil
}

// ReposToPurge returns the repositories that left scope before the
// cutoff and still have their threads.
func (w *Writer) ReposToPurge(ctx context.Context, before time.Time) ([]int64, error) {
	ids, err := db.New(w.pool).ListReposToPurge(ctx, &before)
	if err != nil {
		return nil, fmt.Errorf("list repositories to purge: %w", err)
	}
	return ids, nil
}

// OpenThreadsByHead returns the numbers of a repository's open pull
// requests whose head is the commit.
func (w *Writer) OpenThreadsByHead(ctx context.Context, repoID int64, sha string) ([]int, error) {
	rows, err := db.New(w.pool).ListOpenThreadsByHead(ctx, db.ListOpenThreadsByHeadParams{RepoID: repoID, HeadSha: sha})
	if err != nil {
		return nil, fmt.Errorf("list threads of %d at %s: %w", repoID, sha, err)
	}
	out := make([]int, 0, len(rows))
	for _, n := range rows {
		out = append(out, int(n))
	}
	return out, nil
}

// ThreadKey names a thread.
type ThreadKey struct {
	RepoID int64
	Number int
}

// ThreadVersions returns GitHub's updated_at for each of the threads the
// store holds. A thread it does not hold is absent from the result.
func (w *Writer) ThreadVersions(ctx context.Context, keys []ThreadKey) (map[ThreadKey]time.Time, error) {
	p := db.ListThreadVersionsParams{
		RepoIds: make([]int64, 0, len(keys)),
		Numbers: make([]int32, 0, len(keys)),
	}
	for _, k := range keys {
		p.RepoIds = append(p.RepoIds, k.RepoID)
		p.Numbers = append(p.Numbers, i32(k.Number))
	}
	rows, err := db.New(w.pool).ListThreadVersions(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("read thread versions: %w", err)
	}
	out := make(map[ThreadKey]time.Time, len(rows))
	for _, r := range rows {
		out[ThreadKey{RepoID: r.RepoID, Number: int(r.Number)}] = r.UpdatedAt
	}
	return out, nil
}

// RepoSync is where a repository's backfill has got to.
type RepoSync struct {
	// State is BackfillPending, BackfillRunning or BackfillDone.
	State string
	// Cursor says where the backfill carries on from. It is the
	// backfill's own, opaque to the store.
	Cursor string
	// StartedAt is when the backfill first saved its state, zero before
	// it has.
	StartedAt time.Time
}

// RepoSync returns a repository's backfill state: pending, with no
// cursor, for a repository that has never been backfilled.
func (w *Writer) RepoSync(ctx context.Context, repoID int64) (RepoSync, error) {
	pulls, _, err := w.repoSyncs(ctx, repoID)
	return pulls, err
}

// IssueSync returns the state of a repository's issue backfill, which is
// separate from its pull requests'.
func (w *Writer) IssueSync(ctx context.Context, repoID int64) (RepoSync, error) {
	_, issues, err := w.repoSyncs(ctx, repoID)
	return issues, err
}

// SaveIssueSync records the state of a repository's issue backfill.
func (w *Writer) SaveIssueSync(ctx context.Context, repoID int64, s RepoSync) error {
	if err := db.New(w.pool).UpsertIssueSync(ctx, db.UpsertIssueSyncParams{
		RepoID: repoID, IssuesState: s.State, IssuesCursor: s.Cursor,
	}); err != nil {
		return fmt.Errorf("save issue backfill state of %d: %w", repoID, err)
	}
	return nil
}

// repoSyncs reads both backfills of a repository.
func (w *Writer) repoSyncs(ctx context.Context, repoID int64) (pulls, issues RepoSync, err error) {
	row, err := db.New(w.pool).GetRepoSync(ctx, repoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return RepoSync{State: BackfillPending}, RepoSync{State: BackfillPending}, nil
	}
	if err != nil {
		return RepoSync{}, RepoSync{}, fmt.Errorf("read backfill state of %d: %w", repoID, err)
	}
	pulls = RepoSync{State: row.BackfillState, Cursor: row.BackfillCursor}
	if row.BackfillStartedAt != nil {
		pulls.StartedAt = *row.BackfillStartedAt
	}
	issues = RepoSync{State: row.IssuesState, Cursor: row.IssuesCursor}
	if row.IssuesStartedAt != nil {
		issues.StartedAt = *row.IssuesStartedAt
	}
	return pulls, issues, nil
}

// SaveRepoSync records where a repository's backfill has got to, so a
// restart resumes after the last page applied. StartedAt is the store's
// to set, the first time.
func (w *Writer) SaveRepoSync(ctx context.Context, repoID int64, s RepoSync) error {
	if err := db.New(w.pool).UpsertRepoSync(ctx, db.UpsertRepoSyncParams{
		RepoID: repoID, BackfillState: s.State, BackfillCursor: s.Cursor,
	}); err != nil {
		return fmt.Errorf("save backfill state of %d: %w", repoID, err)
	}
	return nil
}

// InstallationSync is where an installation's repair has got to.
type InstallationSync struct {
	// RepairedThrough is the watermark of the last successful repair:
	// every thread GitHub changed before it has been checked. Zero when
	// no repair has succeeded.
	RepairedThrough time.Time
	// LastDeliveryID is the newest hook delivery examined.
	LastDeliveryID int64
}

// InstallationSync returns an installation's repair state, zero for one
// that has never been repaired.
func (w *Writer) InstallationSync(ctx context.Context, installationID int64) (InstallationSync, error) {
	row, err := db.New(w.pool).GetInstallationSync(ctx, installationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallationSync{}, nil
	}
	if err != nil {
		return InstallationSync{}, fmt.Errorf("read repair state of installation %d: %w", installationID, err)
	}
	out := InstallationSync{LastDeliveryID: row.LastDeliveryID}
	if row.RepairedThrough != nil {
		out.RepairedThrough = *row.RepairedThrough
	}
	return out, nil
}

// SaveRepair records the result of a repair run. A failed run (repairErr
// not empty) leaves the watermark where it was; neither field ever moves
// backwards.
func (w *Writer) SaveRepair(ctx context.Context, installationID int64, s InstallationSync, repairErr string) error {
	p := db.UpsertInstallationSyncParams{
		InstallationID:  installationID,
		LastDeliveryID:  s.LastDeliveryID,
		LastRepairError: repairErr,
	}
	if repairErr == "" && !s.RepairedThrough.IsZero() {
		p.RepairedThrough = &s.RepairedThrough
	}
	if err := db.New(w.pool).UpsertInstallationSync(ctx, p); err != nil {
		return fmt.Errorf("save repair state of installation %d: %w", installationID, err)
	}
	return nil
}

// UnfinishedBackfills returns the in-scope repositories of an
// installation whose backfill has not finished.
func (w *Writer) UnfinishedBackfills(ctx context.Context, installationID int64) ([]int64, error) {
	ids, err := db.New(w.pool).ListUnfinishedBackfills(ctx, installationID)
	if err != nil {
		return nil, fmt.Errorf("list unfinished backfills of installation %d: %w", installationID, err)
	}
	return ids, nil
}

// SaveLastDelivery records the newest hook delivery examined for an
// installation. It never moves backwards.
func (w *Writer) SaveLastDelivery(ctx context.Context, installationID, deliveryID int64) error {
	if err := db.New(w.pool).SetLastDelivery(ctx, db.SetLastDeliveryParams{
		InstallationID: installationID, LastDeliveryID: deliveryID,
	}); err != nil {
		return fmt.Errorf("save last delivery of installation %d: %w", installationID, err)
	}
	return nil
}

// RecordedDeliveries returns which of the deliveries the store recorded
// and understood. One recorded as failed is not among them: GitHub
// sending it again may go better.
func (w *Writer) RecordedDeliveries(ctx context.Context, guids []string) (map[string]bool, error) {
	rows, err := db.New(w.pool).ListDeliveryGUIDs(ctx, guids)
	if err != nil {
		return nil, fmt.Errorf("read recorded deliveries: %w", err)
	}
	out := make(map[string]bool, len(rows))
	for _, g := range rows {
		out[g] = true
	}
	return out, nil
}

// EntryKey names an entry.
type EntryKey struct {
	Kind string
	ID   int64
}

// EntryVersion is what the store holds of an entry that says whether a
// new observation of it would change anything.
type EntryVersion struct {
	UpdatedAt time.Time
	State     string
	Deleted   bool
}

// EntryVersions returns the version of each of the entries the store
// holds. An entry it does not hold is absent from the result.
func (w *Writer) EntryVersions(ctx context.Context, keys []EntryKey) (map[EntryKey]EntryVersion, error) {
	p := db.ListEntryVersionsParams{
		Kinds: make([]string, 0, len(keys)),
		Ids:   make([]int64, 0, len(keys)),
	}
	for _, k := range keys {
		p.Kinds = append(p.Kinds, k.Kind)
		p.Ids = append(p.Ids, k.ID)
	}
	rows, err := db.New(w.pool).ListEntryVersions(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("read entry versions: %w", err)
	}
	out := make(map[EntryKey]EntryVersion, len(rows))
	for _, r := range rows {
		out[EntryKey{Kind: r.Kind, ID: r.ID}] = EntryVersion{UpdatedAt: r.UpdatedAt, State: r.State, Deleted: r.Deleted}
	}
	return out, nil
}

// Teams returns the teams recorded for an organisation.
func (w *Writer) Teams(ctx context.Context, ownerID int64) ([]db.Team, error) {
	rows, err := db.New(w.pool).ListTeamsByOwner(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list teams of %d: %w", ownerID, err)
	}
	return rows, nil
}

// TeamMemberIDs returns the ids of a team's members, in order.
func (w *Writer) TeamMemberIDs(ctx context.Context, teamID int64) ([]int64, error) {
	ids, err := db.New(w.pool).ListTeamMemberIDs(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("list members of team %d: %w", teamID, err)
	}
	return ids, nil
}
