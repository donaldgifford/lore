package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/donaldgifford/lore/internal/store/db"
)

// applier applies one event's mutation to the projections, inside the
// transaction that recorded it or inside a rebuild. Everything it writes
// is a function of the event and of the projections as earlier events
// left them, never of the clock, so a replay in id order writes the same
// rows.
type applier struct {
	q *db.Queries
	// id is the event's id in the log.
	id int64
	e  *Event
	// digest is the digest of a ThreadSynced's payload.
	digest string
}

// apply reports false when the projections already held something newer
// and were left alone.
func (a *applier) apply(ctx context.Context) (bool, error) {
	return a.e.Mutation.apply(ctx, a)
}

func (m *InstallationUpserted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.installationUpserted(ctx, &m.Installation)
}

func (m *InstallationRemoved) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.installationRemoved(ctx, m.ID)
}

func (m *RepoUpserted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.repoUpserted(ctx, &m.Repo)
}

func (m *RepoRemoved) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.q.RemoveRepo(ctx, db.RemoveRepoParams{ObservedAt: a.e.ObservedAt, ID: m.ID})
}

func (m *RepoPurged) apply(ctx context.Context, a *applier) (bool, error) {
	return a.repoPurged(ctx, m.ID)
}

func (m *ThreadSynced) apply(ctx context.Context, a *applier) (bool, error) {
	return a.threadSynced(ctx, m)
}

func (m *ThreadHinted) apply(ctx context.Context, a *applier) (bool, error) {
	return a.threadHinted(ctx, m)
}

func (m *ThreadRemoved) apply(ctx context.Context, a *applier) (bool, error) {
	return a.threadRemoved(ctx, m)
}

func (m *EntryUpserted) apply(ctx context.Context, a *applier) (bool, error) {
	return a.entryUpserted(ctx, &m.Entry)
}

func (m *EntryDeleted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.q.TombstoneEntry(ctx, db.TombstoneEntryParams{
		Kind: m.EntryKind, ID: m.ID, RepoID: m.RepoID, Number: i32(m.Number), ObservedAt: a.e.ObservedAt,
	})
}

func (m *LabelUpserted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.labelUpserted(ctx, m)
}

func (m *LabelDeleted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.labelDeleted(ctx, m.RepoID, m.Name)
}

func (m *TeamUpserted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.teamUpserted(ctx, &m.Team)
}

func (m *TeamDeleted) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.q.DeleteTeam(ctx, m.ID)
}

func (m *TeamMembersSet) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.teamMembersSet(ctx, m)
}

func (m *TeamMemberChanged) apply(ctx context.Context, a *applier) (bool, error) {
	return true, a.teamMemberChanged(ctx, m)
}

// apply does nothing: a noted delivery has no projection.
func (*Noted) apply(context.Context, *applier) (bool, error) { return true, nil }

// accountType is the type of an account GitHub did not give one for.
const accountUser = "User"

func accountType(t string) string {
	if t == "" {
		return accountUser
	}
	return t
}

// upsertUsers records the accounts an event mentions. An account seen in
// an older observation does not overwrite a newer one.
func (a *applier) upsertUsers(ctx context.Context, users ...*User) error {
	byID := make(map[int64]*User, len(users))
	for _, u := range users {
		if u != nil && u.ID != 0 {
			byID[u.ID] = u
		}
	}
	if len(byID) == 0 {
		return nil
	}

	p := db.UpsertUsersParams{ObservedAt: a.e.ObservedAt}
	for id := range byID {
		p.Ids = append(p.Ids, id)
	}
	slices.Sort(p.Ids)
	for _, id := range p.Ids {
		u := byID[id]
		p.Logins = append(p.Logins, u.Login)
		p.Names = append(p.Names, u.Name)
		p.AvatarUrls = append(p.AvatarUrls, u.AvatarURL)
		p.Types = append(p.Types, accountType(u.Type))
	}
	if err := a.q.UpsertUsers(ctx, p); err != nil {
		return fmt.Errorf("upsert users: %w", err)
	}
	return nil
}

func (a *applier) upsertOwner(ctx context.Context, u *User) error {
	return a.q.UpsertOwner(ctx, db.UpsertOwnerParams{
		ID: u.ID, Login: u.Login, Type: accountType(u.Type), AvatarUrl: u.AvatarURL, ObservedAt: a.e.ObservedAt,
	})
}

func (a *applier) installationUpserted(ctx context.Context, in *Installation) error {
	if err := a.upsertOwner(ctx, &in.Account); err != nil {
		return err
	}
	selection := in.RepositorySelection
	if selection == "" {
		selection = "all"
	}
	return a.q.UpsertInstallation(ctx, db.UpsertInstallationParams{
		ID:                  in.ID,
		App:                 in.App,
		AccountID:           in.Account.ID,
		AccountLogin:        in.Account.Login,
		AccountType:         accountType(in.Account.Type),
		RepositorySelection: selection,
		SuspendedAt:         in.SuspendedAt,
		ObservedAt:          a.e.ObservedAt,
	})
}

func (a *applier) installationRemoved(ctx context.Context, id int64) error {
	if err := a.q.RemoveInstallation(ctx, db.RemoveInstallationParams{ObservedAt: a.e.ObservedAt, ID: id}); err != nil {
		return err
	}
	return a.q.RemoveInstallationRepos(ctx, db.RemoveInstallationReposParams{
		ObservedAt: a.e.ObservedAt, InstallationID: id,
	})
}

func (a *applier) repoUpserted(ctx context.Context, r *Repo) error {
	if err := a.upsertOwner(ctx, &r.Owner); err != nil {
		return err
	}
	return a.q.UpsertRepo(ctx, db.UpsertRepoParams{
		ID:             r.ID,
		OwnerID:        r.Owner.ID,
		OwnerLogin:     r.Owner.Login,
		Name:           r.Name,
		InstallationID: r.InstallationID,
		Private:        r.Private,
		Archived:       r.Archived,
		Fork:           r.Fork,
		DefaultBranch:  r.DefaultBranch,
		InScope:        r.InScope,
		ObservedAt:     a.e.ObservedAt,
	})
}

// repoPurged removes a repository's threads. It does nothing to a
// repository that is in scope: a purge decided before the repository
// came back must not empty it.
func (a *applier) repoPurged(ctx context.Context, id int64) (bool, error) {
	inScope, err := a.q.GetRepoScopeForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if inScope {
		return false, nil
	}
	for _, del := range []func(context.Context, int64) error{
		a.q.DeleteRepoThreads, a.q.DeleteRepoEntries, a.q.DeleteRepoLabels, a.q.DeleteRepoRemovedThreads,
	} {
		if err := del(ctx, id); err != nil {
			return false, err
		}
	}
	return true, a.q.MarkRepoPurged(ctx, db.MarkRepoPurgedParams{ObservedAt: a.e.ObservedAt, ID: id})
}

// newer reports whether an observation of t is not older than the one
// the projections hold: GitHub's updated_at is later, or the same with an
// observation that is not earlier. A check run moves neither, so the
// observation time is what lets a later sync replace an earlier one.
func (a *applier) newer(ctx context.Context, t *Thread) (bool, error) {
	removed, err := a.q.IsThreadRemoved(ctx, db.IsThreadRemovedParams{RepoID: t.RepoID, Number: i32(t.Number)})
	if err != nil {
		return false, fmt.Errorf("read thread removal: %w", err)
	}
	if removed {
		return false, nil
	}
	cur, err := a.q.GetThreadForUpdate(ctx, db.GetThreadForUpdateParams{RepoID: t.RepoID, Number: i32(t.Number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read thread version: %w", err)
	}
	if !t.UpdatedAt.Equal(cur.UpdatedAt) {
		return t.UpdatedAt.After(cur.UpdatedAt), nil
	}
	return !a.e.ObservedAt.Before(cur.ObservedAt), nil
}

func (a *applier) upsertThread(ctx context.Context, t *Thread, comments int32) error {
	p := db.UpsertThreadParams{
		RepoID:        t.RepoID,
		Number:        i32(t.Number),
		Kind:          string(t.Of()),
		NodeID:        t.NodeID,
		Title:         t.Title,
		Body:          t.Body,
		State:         t.State,
		StateReason:   t.StateReason,
		Locked:        t.Locked,
		CommentsCount: comments,
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
		ClosedAt:      t.ClosedAt,
		ObservedAt:    a.e.ObservedAt,
	}
	if t.Author != nil {
		p.AuthorID = nullInt64(t.Author.ID)
		p.AuthorLogin = t.Author.Login
	}
	if err := a.q.UpsertThread(ctx, p); err != nil {
		return fmt.Errorf("upsert thread: %w", err)
	}
	return nil
}

// pullOf returns the pulls row for t's own fields. The caller fills in
// the rest.
func pullOf(t *Thread) db.UpsertPullParams {
	p := db.UpsertPullParams{
		RepoID:        t.RepoID,
		Number:        i32(t.Number),
		Draft:         t.Draft,
		MergedAt:      t.MergedAt,
		BaseRef:       t.BaseRef,
		BaseSha:       t.BaseSHA,
		HeadRef:       t.HeadRef,
		HeadSha:       t.HeadSHA,
		HeadChangedAt: t.HeadChangedAt,
	}
	if t.MergedBy != nil {
		p.MergedByLogin = t.MergedBy.Login
	}
	return p
}

func (a *applier) threadSynced(ctx context.Context, m *ThreadSynced) (bool, error) {
	// The people are recorded even from a stale snapshot: an account's
	// row keeps its newest observation whatever order they arrive in.
	users := make([]*User, 0, 2+len(m.Assignees))
	users = append(users, m.Author, m.MergedBy)
	for i := range m.Assignees {
		users = append(users, &m.Assignees[i])
	}
	if err := a.upsertUsers(ctx, users...); err != nil {
		return false, err
	}

	newer, err := a.newer(ctx, &m.Thread)
	if err != nil || !newer {
		return false, err
	}
	if err := a.upsertThread(ctx, &m.Thread, i32(m.CommentsCount)); err != nil {
		return false, err
	}
	if m.IsIssue() {
		// An issue has labels and assignees, and none of a pull
		// request's own: no pulls row, no files, no review requests.
		if err := a.setLabels(ctx, &m.Thread, m.Labels); err != nil {
			return false, err
		}
		return true, a.setAssignees(ctx, &m.Thread, m.Assignees)
	}

	p := pullOf(&m.Thread)
	p.Additions = i32(m.Additions)
	p.Deletions = i32(m.Deletions)
	p.ChangedFiles = i32(m.ChangedFiles)
	p.Mergeable = m.Mergeable
	p.ReviewDecision = m.ReviewDecision
	p.ChecksState = m.ChecksState
	p.FilesHeadSha = m.HeadSHA
	p.SnapshotDigest = a.digest
	if err := a.q.UpsertPull(ctx, p); err != nil {
		return false, fmt.Errorf("upsert pull: %w", err)
	}

	if err := a.setFiles(ctx, &m.Thread, m.Files); err != nil {
		return false, err
	}
	if err := a.setLabels(ctx, &m.Thread, m.Labels); err != nil {
		return false, err
	}
	if err := a.setReviewRequests(ctx, &m.Thread, m.ReviewRequests); err != nil {
		return false, err
	}
	return true, a.setAssignees(ctx, &m.Thread, m.Assignees)
}

func (a *applier) threadHinted(ctx context.Context, m *ThreadHinted) (bool, error) {
	users := []*User{m.Author, m.MergedBy}
	if m.Assignees != nil {
		for i := range *m.Assignees {
			users = append(users, &(*m.Assignees)[i])
		}
	}
	if err := a.upsertUsers(ctx, users...); err != nil {
		return false, err
	}

	newer, err := a.newer(ctx, &m.Thread)
	if err != nil {
		return false, err
	}
	if newer {
		if err := a.applyHint(ctx, m); err != nil {
			return false, err
		}
	}

	// What happened is recorded whether or not the hint was the newest
	// word on the thread. A stale hint's thread exists: that is what made
	// it stale.
	for i, act := range m.Activity {
		if err := a.q.InsertTimeline(ctx, db.InsertTimelineParams{
			EventID:    a.id,
			Seq:        i32(i),
			RepoID:     m.RepoID,
			Number:     i32(m.Number),
			Kind:       act.Kind,
			ActorLogin: a.e.ActorLogin,
			Subject:    act.Subject,
			OccurredAt: m.UpdatedAt,
		}); err != nil {
			return false, fmt.Errorf("insert timeline: %w", err)
		}
	}
	return newer, nil
}

// applyHint writes a hint over what is stored, keeping every field the
// hint does not carry.
func (a *applier) applyHint(ctx context.Context, m *ThreadHinted) error {
	if m.IsIssue() {
		return a.applyIssueHint(ctx, m)
	}
	key := db.GetPullParams{RepoID: m.RepoID, Number: i32(m.Number)}
	cur, err := a.q.GetPull(ctx, key)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read pull: %w", err)
	}

	var comments int32
	if known {
		comments, err = a.q.GetThreadComments(ctx, db.GetThreadCommentsParams(key))
		if err != nil {
			return fmt.Errorf("read thread: %w", err)
		}
	}
	if m.CommentsCount != nil {
		comments = i32(*m.CommentsCount)
	}
	if err := a.upsertThread(ctx, &m.Thread, comments); err != nil {
		return err
	}

	p := hintedPull(m, &cur)
	if !known || cur.HeadSha != m.HeadSHA {
		// The head moved: its files are not this head's.
		if err := a.q.DeletePullFiles(ctx, db.DeletePullFilesParams(key)); err != nil {
			return fmt.Errorf("delete pull files: %w", err)
		}
	}
	if err := a.q.UpsertPull(ctx, p); err != nil {
		return fmt.Errorf("upsert pull: %w", err)
	}
	return a.hintedSets(ctx, m)
}

// applyIssueHint writes a hint about an issue: the thread and its sets,
// keeping the comment count when the hint carries none.
func (a *applier) applyIssueHint(ctx context.Context, m *ThreadHinted) error {
	key := db.GetThreadCommentsParams{RepoID: m.RepoID, Number: i32(m.Number)}
	comments, err := a.q.GetThreadComments(ctx, key)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read thread: %w", err)
	}
	if m.CommentsCount != nil {
		comments = i32(*m.CommentsCount)
	}
	if err := a.upsertThread(ctx, &m.Thread, comments); err != nil {
		return err
	}
	return a.hintedSets(ctx, m)
}

// hintedPull is the pulls row after a hint: the hint's own fields over
// cur, the row as it is (zero when there is none). The digest is cleared,
// because the row no longer matches the last complete snapshot and the
// next sync must be applied even if it reads what the last one did.
func hintedPull(m *ThreadHinted, cur *db.Pull) db.UpsertPullParams {
	p := pullOf(&m.Thread)
	p.Additions, p.Deletions, p.ChangedFiles = cur.Additions, cur.Deletions, cur.ChangedFiles
	if m.Additions != nil {
		p.Additions = i32(*m.Additions)
	}
	if m.Deletions != nil {
		p.Deletions = i32(*m.Deletions)
	}
	if m.ChangedFiles != nil {
		p.ChangedFiles = i32(*m.ChangedFiles)
	}

	// What GitHub computed for a head (mergeability, the review decision,
	// the checks) holds only while the head does. A moved head leaves
	// them unknown until the next sync.
	if cur.HeadSha == m.HeadSHA {
		p.Mergeable, p.ReviewDecision, p.ChecksState = cur.Mergeable, cur.ReviewDecision, cur.ChecksState
		p.FilesHeadSha = cur.FilesHeadSha
		if p.HeadChangedAt == nil {
			p.HeadChangedAt = cur.HeadChangedAt
		}
	}
	return p
}

// hintedSets replaces the sets a hint carries.
func (a *applier) hintedSets(ctx context.Context, m *ThreadHinted) error {
	if m.Labels != nil {
		if err := a.setLabels(ctx, &m.Thread, *m.Labels); err != nil {
			return err
		}
	}
	if m.ReviewRequests != nil {
		if err := a.setReviewRequests(ctx, &m.Thread, *m.ReviewRequests); err != nil {
			return err
		}
	}
	if m.Assignees != nil {
		return a.setAssignees(ctx, &m.Thread, *m.Assignees)
	}
	return nil
}

// threadRemoved deletes a thread; its pull request row, files, sets and
// timeline go with it, and what was written on it is deleted beside.
func (a *applier) threadRemoved(ctx context.Context, m *ThreadRemoved) (bool, error) {
	key := db.DeleteThreadParams{RepoID: m.RepoID, Number: i32(m.Number)}
	if err := a.q.InsertRemovedThread(ctx, db.InsertRemovedThreadParams{
		RepoID: m.RepoID, Number: i32(m.Number), RemovedAt: a.e.ObservedAt,
	}); err != nil {
		return false, fmt.Errorf("record thread removal: %w", err)
	}
	n, err := a.q.DeleteThread(ctx, key)
	if err != nil {
		return false, fmt.Errorf("delete thread: %w", err)
	}
	if err := a.q.DeleteThreadEntries(ctx, db.DeleteThreadEntriesParams(key)); err != nil {
		return false, fmt.Errorf("delete thread entries: %w", err)
	}
	return n > 0, nil
}

func (a *applier) setFiles(ctx context.Context, t *Thread, files []File) error {
	if err := a.q.DeletePullFiles(ctx, db.DeletePullFilesParams{RepoID: t.RepoID, Number: i32(t.Number)}); err != nil {
		return fmt.Errorf("delete pull files: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	p := db.InsertPullFilesParams{RepoID: t.RepoID, Number: i32(t.Number)}
	for i := range files {
		f := &files[i]
		p.Paths = append(p.Paths, f.Path)
		p.Statuses = append(p.Statuses, f.Status)
		p.PreviousPaths = append(p.PreviousPaths, f.PreviousPath)
		p.Additions = append(p.Additions, i32(f.Additions))
		p.Deletions = append(p.Deletions, i32(f.Deletions))
	}
	if err := a.q.InsertPullFiles(ctx, p); err != nil {
		return fmt.Errorf("insert pull files: %w", err)
	}
	return nil
}

func (a *applier) setLabels(ctx context.Context, t *Thread, labels []Label) error {
	if err := a.q.DeleteThreadLabels(ctx, db.DeleteThreadLabelsParams{RepoID: t.RepoID, Number: i32(t.Number)}); err != nil {
		return fmt.Errorf("delete thread labels: %w", err)
	}
	if len(labels) == 0 {
		return nil
	}
	p := db.InsertThreadLabelsParams{RepoID: t.RepoID, Number: i32(t.Number)}
	for i := range labels {
		p.Names = append(p.Names, labels[i].Name)
		p.Colors = append(p.Colors, labels[i].Color)
	}
	if err := a.q.InsertThreadLabels(ctx, p); err != nil {
		return fmt.Errorf("insert thread labels: %w", err)
	}
	return nil
}

func (a *applier) setReviewRequests(ctx context.Context, t *Thread, reqs []ReviewRequest) error {
	if err := a.q.DeleteReviewRequests(ctx, db.DeleteReviewRequestsParams{RepoID: t.RepoID, Number: i32(t.Number)}); err != nil {
		return fmt.Errorf("delete review requests: %w", err)
	}
	if len(reqs) == 0 {
		return nil
	}
	p := db.InsertReviewRequestsParams{RepoID: t.RepoID, Number: i32(t.Number)}
	for i := range reqs {
		p.Kinds = append(p.Kinds, reqs[i].Kind)
		p.Ids = append(p.Ids, reqs[i].ID)
		p.Names = append(p.Names, reqs[i].Name)
	}
	if err := a.q.InsertReviewRequests(ctx, p); err != nil {
		return fmt.Errorf("insert review requests: %w", err)
	}
	return nil
}

func (a *applier) setAssignees(ctx context.Context, t *Thread, users []User) error {
	if err := a.q.DeleteAssignees(ctx, db.DeleteAssigneesParams{RepoID: t.RepoID, Number: i32(t.Number)}); err != nil {
		return fmt.Errorf("delete assignees: %w", err)
	}
	if len(users) == 0 {
		return nil
	}
	p := db.InsertAssigneesParams{RepoID: t.RepoID, Number: i32(t.Number)}
	for i := range users {
		p.Ids = append(p.Ids, users[i].ID)
		p.Logins = append(p.Logins, users[i].Login)
	}
	if err := a.q.InsertAssignees(ctx, p); err != nil {
		return fmt.Errorf("insert assignees: %w", err)
	}
	return nil
}

// entryUpserted applies an entry unless what is stored is newer, the
// entry was deleted, or it would bring a dismissed review back.
func (a *applier) entryUpserted(ctx context.Context, en *Entry) (bool, error) {
	if err := a.upsertUsers(ctx, en.Author); err != nil {
		return false, err
	}

	cur, err := a.q.GetEntryForUpdate(ctx, db.GetEntryForUpdateParams{Kind: en.Kind, ID: en.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, fmt.Errorf("read entry version: %w", err)
	case cur.DeletedAt != nil:
		return false, nil
	case en.UpdatedAt.Before(cur.UpdatedAt):
		return false, nil
	case en.UpdatedAt.Equal(cur.UpdatedAt):
		// A review keeps the time it was submitted when it is dismissed,
		// so only its state says which observation is the later one.
		if a.e.ObservedAt.Before(cur.ObservedAt) || (cur.State == ReviewDismissed && en.State != ReviewDismissed) {
			return false, nil
		}
	}

	p := db.UpsertEntryParams{
		Kind:         en.Kind,
		ID:           en.ID,
		RepoID:       en.RepoID,
		Number:       i32(en.Number),
		NodeID:       en.NodeID,
		Body:         en.Body,
		State:        en.State,
		CommitSha:    en.CommitSHA,
		ReviewID:     en.ReviewID,
		InReplyToID:  en.InReplyToID,
		Path:         en.Path,
		Side:         en.Side,
		Line:         i32p(en.Line),
		StartLine:    i32p(en.StartLine),
		StartSide:    en.StartSide,
		OriginalLine: i32p(en.OriginalLine),
		DiffHunk:     en.DiffHunk,
		CreatedAt:    en.CreatedAt,
		UpdatedAt:    en.UpdatedAt,
		ObservedAt:   a.e.ObservedAt,
	}
	if en.Author != nil {
		p.AuthorID = nullInt64(en.Author.ID)
		p.AuthorLogin = en.Author.Login
	}
	if err := a.q.UpsertEntry(ctx, p); err != nil {
		return false, fmt.Errorf("upsert entry: %w", err)
	}
	return true, nil
}

func (a *applier) labelUpserted(ctx context.Context, m *LabelUpserted) error {
	if m.PreviousName != "" && m.PreviousName != m.Label.Name {
		if err := a.q.RenameThreadLabel(ctx, db.RenameThreadLabelParams{
			Name: m.Label.Name, RepoID: m.RepoID, PreviousName: m.PreviousName,
		}); err != nil {
			return fmt.Errorf("rename thread label: %w", err)
		}
		if err := a.labelDeleted(ctx, m.RepoID, m.PreviousName); err != nil {
			return err
		}
	}
	if err := a.q.UpsertLabel(ctx, db.UpsertLabelParams{
		RepoID:      m.RepoID,
		Name:        m.Label.Name,
		Color:       m.Label.Color,
		Description: m.Label.Description,
		ObservedAt:  a.e.ObservedAt,
	}); err != nil {
		return fmt.Errorf("upsert label: %w", err)
	}
	// A colour change moves no thread's updated_at, so no sync follows it.
	if err := a.q.SetThreadLabelColor(ctx, db.SetThreadLabelColorParams{
		Color: m.Label.Color, RepoID: m.RepoID, Name: m.Label.Name,
	}); err != nil {
		return fmt.Errorf("recolour thread labels: %w", err)
	}
	return nil
}

func (a *applier) labelDeleted(ctx context.Context, repoID int64, name string) error {
	if err := a.q.DeleteThreadLabelByName(ctx, db.DeleteThreadLabelByNameParams{RepoID: repoID, Name: name}); err != nil {
		return fmt.Errorf("delete thread label: %w", err)
	}
	if err := a.q.DeleteLabel(ctx, db.DeleteLabelParams{RepoID: repoID, Name: name}); err != nil {
		return fmt.Errorf("delete label: %w", err)
	}
	return nil
}

func (a *applier) teamUpserted(ctx context.Context, t *Team) error {
	if err := a.q.UpsertTeam(ctx, db.UpsertTeamParams{
		ID: t.ID, OwnerID: t.OwnerID, Slug: t.Slug, Name: t.Name, ObservedAt: a.e.ObservedAt,
	}); err != nil {
		return fmt.Errorf("upsert team: %w", err)
	}
	return nil
}

func (a *applier) teamMembersSet(ctx context.Context, m *TeamMembersSet) error {
	if err := a.teamUpserted(ctx, &m.Team); err != nil {
		return err
	}
	users := make([]*User, 0, len(m.Members))
	ids := make([]int64, 0, len(m.Members))
	for i := range m.Members {
		users = append(users, &m.Members[i])
		ids = append(ids, m.Members[i].ID)
	}
	if err := a.upsertUsers(ctx, users...); err != nil {
		return err
	}
	if err := a.q.DeleteTeamMembers(ctx, m.Team.ID); err != nil {
		return fmt.Errorf("delete team members: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	if err := a.q.InsertTeamMembers(ctx, db.InsertTeamMembersParams{TeamID: m.Team.ID, UserIds: ids}); err != nil {
		return fmt.Errorf("insert team members: %w", err)
	}
	return nil
}

func (a *applier) teamMemberChanged(ctx context.Context, m *TeamMemberChanged) error {
	if err := a.teamUpserted(ctx, &m.Team); err != nil {
		return err
	}
	if m.Removed {
		return a.q.DeleteTeamMember(ctx, db.DeleteTeamMemberParams{TeamID: m.Team.ID, UserID: m.Member.ID})
	}
	if err := a.upsertUsers(ctx, &m.Member); err != nil {
		return err
	}
	return a.q.InsertTeamMembers(ctx, db.InsertTeamMembersParams{TeamID: m.Team.ID, UserIds: []int64{m.Member.ID}})
}
