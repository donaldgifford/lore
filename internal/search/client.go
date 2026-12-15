package search

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/meilisearch/meilisearch-go"
)

// taskPollInterval is how often a write polls Meilisearch's task status.
const taskPollInterval = 50 * time.Millisecond

// Client is lore's Meilisearch client. One serves a process.
type Client struct {
	svc meilisearch.ServiceManager
}

// New returns a Client for the Meilisearch at url, authenticating with
// key, which may be empty for a server with no master key. It does not
// connect: Health and the first write do.
func New(url, key string, client *http.Client) *Client {
	opts := []meilisearch.Option{meilisearch.WithAPIKey(key)}
	if client != nil {
		opts = append(opts, meilisearch.WithCustomClient(client))
	}
	return &Client{svc: meilisearch.New(url, opts...)}
}

// Health reports whether Meilisearch answers.
func (c *Client) Health(ctx context.Context) error {
	if _, err := c.svc.Health(ctx); err != nil {
		return fmt.Errorf("meilisearch health: %w", err)
	}
	return nil
}

// Index is one index and the settings it should have.
type Index struct {
	UID      string
	Settings *meilisearch.Settings
}

// Ensure creates each index that is missing and gives it its settings,
// and blocks until Meilisearch has applied them. It is safe to call on
// every start: Meilisearch runs an index's tasks in order, so on a new
// index the create runs before the settings, and on an existing one the
// create fails, unwaited, and the settings that are already there change
// nothing.
func (c *Client) Ensure(ctx context.Context, indexes ...Index) error {
	for _, ix := range indexes {
		if _, err := c.svc.CreateIndex(ctx, &meilisearch.IndexConfig{Uid: ix.UID, PrimaryKey: primaryKey}); err != nil {
			return fmt.Errorf("create index %q: %w", ix.UID, err)
		}
		task, err := c.svc.Index(ix.UID).UpdateSettings(ctx, ix.Settings)
		if err != nil {
			return fmt.Errorf("update settings of index %q: %w", ix.UID, err)
		}
		if err := c.waitTask(ctx, task.TaskUID); err != nil {
			return fmt.Errorf("settings of index %q: %w", ix.UID, err)
		}
	}
	return nil
}

// Settings returns the settings an index has.
func (c *Client) Settings(ctx context.Context, uid string) (*meilisearch.Settings, error) {
	s, err := c.svc.Index(uid).GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read settings of index %q: %w", uid, err)
	}
	return s, nil
}

// Add adds or replaces documents by their id, and blocks until the write
// is done, so a search after it sees it. No documents is no request.
func (c *Client) Add(ctx context.Context, uid string, docs any, n int) error {
	if n == 0 {
		return nil
	}
	pk := primaryKey
	task, err := c.svc.Index(uid).AddDocuments(ctx, docs, &meilisearch.DocumentOptions{PrimaryKey: &pk})
	if err != nil {
		return fmt.Errorf("add %d documents to %q: %w", n, uid, err)
	}
	return c.waitTask(ctx, task.TaskUID)
}

// Delete removes documents by id, and blocks until it is done.
func (c *Client) Delete(ctx context.Context, uid string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	task, err := c.svc.Index(uid).DeleteDocuments(ctx, ids, nil)
	if err != nil {
		return fmt.Errorf("delete %d documents from %q: %w", len(ids), uid, err)
	}
	return c.waitTask(ctx, task.TaskUID)
}

// DeleteWhere removes the documents a filter matches, such as every
// document of one repository, and blocks until it is done.
func (c *Client) DeleteWhere(ctx context.Context, uid, filter string) error {
	if filter == "" {
		return errors.New("search: refusing to delete with an empty filter")
	}
	task, err := c.svc.Index(uid).DeleteDocumentsByFilter(ctx, filter, nil)
	if err != nil {
		return fmt.Errorf("delete from %q where %s: %w", uid, filter, err)
	}
	return c.waitTask(ctx, task.TaskUID)
}

// waitTask blocks until a task is done, and fails unless it succeeded:
// WaitForTask itself fails only when it cannot ask.
func (c *Client) waitTask(ctx context.Context, taskUID int64) error {
	task, err := c.svc.WaitForTask(ctx, taskUID, taskPollInterval)
	if err != nil {
		return fmt.Errorf("wait for task %d: %w", taskUID, err)
	}
	if task.Status != meilisearch.TaskStatusSucceeded {
		return fmt.Errorf("meilisearch task %d ended %s: %s", taskUID, task.Status, task.Error.Message)
	}
	return nil
}

// Ensure's retry backoff, while Meilisearch does not answer.
const (
	ensureFirstRetry = time.Second
	ensureMaxRetry   = time.Minute
)

// KeepEnsured runs Ensure until it succeeds, backing off while
// Meilisearch is unreachable, then waits for ctx to end. It is a role's
// background task: search being down leaves the role ready and every
// other part of it working, and the indexes appear when Meilisearch
// does.
func (c *Client) KeepEnsured(ctx context.Context, log *slog.Logger, indexes ...Index) error {
	wait := ensureFirstRetry
	for {
		err := c.Ensure(ctx, indexes...)
		if err == nil {
			log.InfoContext(ctx, "search indexes ensured", "version", Version)
			break
		}
		log.WarnContext(ctx, "search indexes not ensured; retrying", "error", err, "retry_in", wait)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, ensureMaxRetry)
	}
	<-ctx.Done()
	return ctx.Err()
}

// Exists reports whether an index exists. Meilisearch being unreachable
// is an error, not a missing index.
func (c *Client) Exists(ctx context.Context, uid string) (bool, error) {
	_, err := c.svc.GetIndex(ctx, uid)
	if err == nil {
		return true, nil
	}
	var me *meilisearch.Error
	if errors.As(err, &me) && me.StatusCode == http.StatusNotFound {
		return false, nil
	}
	return false, fmt.Errorf("read index %q: %w", uid, err)
}

// DeleteIndex deletes an index and every document in it, and blocks
// until it is gone. An index that is not there is already gone.
func (c *Client) DeleteIndex(ctx context.Context, uid string) error {
	task, err := c.svc.DeleteIndex(ctx, uid)
	if err != nil {
		return fmt.Errorf("delete index %q: %w", uid, err)
	}
	t, err := c.svc.WaitForTask(ctx, task.TaskUID, taskPollInterval)
	if err != nil {
		return fmt.Errorf("wait for task %d: %w", task.TaskUID, err)
	}
	if t.Status != meilisearch.TaskStatusSucceeded && t.Error.Code != "index_not_found" {
		return fmt.Errorf("meilisearch task %d ended %s: %s", task.TaskUID, t.Status, t.Error.Message)
	}
	return nil
}

// Stored is what an index holds for one document: enough to compare it
// with what the store would build, and to find its thread.
type Stored struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	RepoID int64  `json:"repo_id"`
	Number int    `json:"number"`
}

// storedPage is how many documents one read of an index takes.
const storedPage = 1000

// Stored reads every document of an index, its id, digest and thread
// only, a page at a time.
func (c *Client) Stored(ctx context.Context, uid string) ([]Stored, error) {
	var out []Stored
	for offset := int64(0); ; offset += storedPage {
		var res meilisearch.DocumentsResult
		if err := c.svc.Index(uid).GetDocuments(ctx, &meilisearch.DocumentsQuery{
			Offset: offset, Limit: storedPage, Fields: []string{primaryKey, "digest", attrRepoID, attrNumber},
		}, &res); err != nil {
			return nil, fmt.Errorf("read documents of %q: %w", uid, err)
		}
		var page []Stored
		if err := res.Results.DecodeInto(&page); err != nil {
			return nil, fmt.Errorf("decode documents of %q: %w", uid, err)
		}
		out = append(out, page...)
		if int64(len(page)) < storedPage {
			return out, nil
		}
	}
}
