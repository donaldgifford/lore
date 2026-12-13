package user

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
)

// diffMediaType asks GitHub for a pull request as a diff.
const diffMediaType = "application/vnd.github.diff"

// MaxFiles is the most files the fallback listing reads. GitHub lists no
// more than 3000 for a pull request.
const MaxFiles = 300

// ErrDiffTooLarge is returned when GitHub refuses to render a pull
// request as a diff because of its size.
var ErrDiffTooLarge = errors.New("github: the diff is too large")

// Diff reads a pull request as a unified diff. GitHub checks the
// person's access on the request. A diff past GitHub's size limits is
// ErrDiffTooLarge.
func (c *Client) Diff(ctx context.Context, owner, repo string, number int) ([]byte, error) {
	var raw bytes.Buffer
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	resp, err := c.gh.Do(ctx, http.MethodGet, path, nil, &raw, diffMediaType)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotAcceptable {
			return nil, fmt.Errorf("%w: %w", ErrDiffTooLarge, err)
		}
		return nil, err
	}
	return raw.Bytes(), nil
}

// File is one changed file of a pull request as the files listing
// reports it.
type File struct {
	Path string `json:"filename"`
	// Status is added, removed, modified, renamed, copied, changed or
	// unchanged.
	Status       string `json:"status"`
	PreviousPath string `json:"previous_filename"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	// Patch is the file's hunks. GitHub leaves it out for a binary file
	// and for one that is too large.
	Patch string `json:"patch"`
}

// Files lists a pull request's changed files with their patches, up to
// MaxFiles of them. more reports that the pull request has others.
func (c *Client) Files(ctx context.Context, owner, repo string, number int) (files []File, more bool, err error) {
	for page := 1; page != 0; {
		var out []File
		path := fmt.Sprintf("repos/%s/%s/pulls/%d/files?per_page=%d&page=%d", owner, repo, number, pageSize, page)
		resp, err := c.gh.Do(ctx, http.MethodGet, path, nil, &out, "")
		if err != nil {
			return nil, false, err
		}
		files = append(files, out...)
		page = resp.NextPage
		if len(files) >= MaxFiles {
			return files[:MaxFiles], page != 0 || len(files) > MaxFiles, nil
		}
	}
	return files, false, nil
}

// Head reads the commit a pull request's branch is at now, as GitHub
// shows it to the person.
func (c *Client) Head(ctx context.Context, owner, repo string, number int) (string, error) {
	var out struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if _, err := c.gh.Do(ctx, http.MethodGet, fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number), nil, &out, ""); err != nil {
		return "", err
	}
	if out.Head.SHA == "" {
		return "", fmt.Errorf("github: pull request %s/%s#%d answered with no head commit", owner, repo, number)
	}
	return out.Head.SHA, nil
}
