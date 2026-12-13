package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store/db"
)

// Outcomes of an audited action.
const (
	// AuditIntent: the row was written and the action has not finished.
	// A row left like this is an action whose end lore did not see.
	AuditIntent = "intent"
	// AuditDone: GitHub took it.
	AuditDone = "done"
	// AuditRefused: lore or GitHub said no.
	AuditRefused = "refused"
	// AuditFailed: it could not be carried out, or its end is unknown.
	AuditFailed = "failed"
)

// SurfaceUI is the surface of an action made in the web UI.
const SurfaceUI = "ui"

// ErrAuditClosed is returned when an audit row is completed twice.
var ErrAuditClosed = errors.New("audit row is already complete")

// Audit records every action a person attempts through lore: the intent
// before GitHub is called and the result after (ADR-0005). Its pool logs
// in as lore_api, which can add a row and complete it and nothing else.
type Audit struct {
	pool *pgxpool.Pool
}

// NewAudit returns an Audit on pool.
func NewAudit(pool *pgxpool.Pool) *Audit {
	return &Audit{pool: pool}
}

// Intent is an action about to be attempted.
type Intent struct {
	UserID int64
	Login  string
	// Action names what is attempted, such as "review.approve".
	Action string
	// Surface is where it was asked for, SurfaceUI when empty.
	Surface string
	// RepoID and Number are the thread, zero when the action names one
	// the person cannot see.
	RepoID int64
	Number int
	// CommitSHA is the commit the person was shown.
	CommitSHA string
	RequestID string
	// Detail is what else describes the attempt, as a JSON object. It
	// never holds what the person wrote.
	Detail map[string]any
}

// AuditResult is how an attempt ended.
type AuditResult struct {
	// Outcome is AuditDone, AuditRefused or AuditFailed.
	Outcome string
	// GitHubStatus is the status GitHub answered with, zero when it was
	// not asked or did not answer.
	GitHubStatus int
	Error        string
	// Detail is merged into the intent's.
	Detail map[string]any
}

// AuditEntry is one row of the log.
type AuditEntry struct {
	ID           int64
	UserID       int64
	Login        string
	Action       string
	Surface      string
	RepoID       int64
	Number       int
	CommitSHA    string
	RequestID    string
	Detail       map[string]any
	Outcome      string
	GitHubStatus int
	Error        string
	CreatedAt    time.Time
	CompletedAt  *time.Time
}

func detailJSON(d map[string]any) ([]byte, error) {
	if d == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(d)
}

// Begin records an intent and returns its id. The caller attempts the
// action only after Begin has returned without error.
func (a *Audit) Begin(ctx context.Context, in *Intent, now time.Time) (int64, error) {
	detail, err := detailJSON(in.Detail)
	if err != nil {
		return 0, fmt.Errorf("audit %s by user %d: %w", in.Action, in.UserID, err)
	}
	p := db.InsertAuditIntentParams{
		UserID: in.UserID, Login: in.Login, Action: in.Action, Surface: in.Surface,
		CommitSha: in.CommitSHA, RequestID: in.RequestID, Detail: detail, Now: now,
	}
	if p.Surface == "" {
		p.Surface = SurfaceUI
	}
	if in.RepoID != 0 {
		number := i32(in.Number)
		p.RepoID, p.Number = &in.RepoID, &number
	}
	id, err := db.New(a.pool).InsertAuditIntent(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("audit %s by user %d: %w", in.Action, in.UserID, err)
	}
	return id, nil
}

// Complete records how the attempt with this id ended. A row is
// completed once: ErrAuditClosed for a second time.
func (a *Audit) Complete(ctx context.Context, id int64, res *AuditResult, now time.Time) error {
	detail, err := detailJSON(res.Detail)
	if err != nil {
		return fmt.Errorf("complete audit row %d: %w", id, err)
	}
	p := db.CompleteAuditParams{ID: id, Outcome: res.Outcome, Error: res.Error, Detail: detail, Now: &now}
	if res.GitHubStatus != 0 {
		status := i32(res.GitHubStatus)
		p.GithubStatus = &status
	}
	n, err := db.New(a.pool).CompleteAudit(ctx, p)
	if err != nil {
		return fmt.Errorf("complete audit row %d: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("complete audit row %d: %w", id, ErrAuditClosed)
	}
	return nil
}

// OfUser returns the latest attempts by one person, newest first.
func (a *Audit) OfUser(ctx context.Context, userID int64, limit int) ([]AuditEntry, error) {
	rows, err := db.New(a.pool).ListAuditOfUser(ctx, db.ListAuditOfUserParams{UserID: userID, MaxRows: i32(limit)})
	if err != nil {
		return nil, fmt.Errorf("read audit log of user %d: %w", userID, err)
	}
	out := make([]AuditEntry, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		e := AuditEntry{
			ID: r.ID, UserID: r.UserID, Login: r.Login, Action: r.Action, Surface: r.Surface,
			CommitSHA: r.CommitSha, RequestID: r.RequestID, Outcome: r.Outcome, Error: r.Error,
			CreatedAt: r.CreatedAt, CompletedAt: r.CompletedAt,
		}
		if r.RepoID != nil {
			e.RepoID = *r.RepoID
		}
		if r.Number != nil {
			e.Number = int(*r.Number)
		}
		if r.GithubStatus != nil {
			e.GitHubStatus = int(*r.GithubStatus)
		}
		if err := json.Unmarshal(r.Detail, &e.Detail); err != nil {
			return nil, fmt.Errorf("read detail of audit row %d: %w", r.ID, err)
		}
		out = append(out, e)
	}
	return out, nil
}
