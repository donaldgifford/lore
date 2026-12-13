package fakegithub

import (
	"net/http"
	"strconv"
	"strings"
)

// DiffMediaType is the media type that asks GitHub for a pull request as
// a diff.
const DiffMediaType = "application/vnd.github.diff"

// DiffTooLargeMessage is what GitHub says when it refuses a diff for its
// size.
const DiffTooLargeMessage = "Sorry, the diff exceeded the maximum number of files (300). " +
	"Consider using 'List pull requests files' API or locally cloning the repository instead."

// File statuses, as the REST files listing names them.
var restFileStatus = map[string]string{
	"ADDED": "added", "MODIFIED": "modified", "DELETED": "removed",
	"RENAMED": "renamed", "COPIED": "copied", "CHANGED": "changed",
}

// Diff is the pull request as GitHub's diff media type writes it: one
// section per file that has a patch.
func (pr *PR) Diff() string {
	var b strings.Builder
	for i := range pr.Files {
		f := &pr.Files[i]
		if f.Patch == "" {
			continue
		}
		from, to := orDefault(f.PreviousPath, f.Path), f.Path
		b.WriteString("diff --git a/" + from + " b/" + to + "\n")
		switch f.Status {
		case "ADDED":
			b.WriteString("new file mode 100644\n--- /dev/null\n+++ b/" + to + "\n")
		case "DELETED":
			b.WriteString("deleted file mode 100644\n--- a/" + from + "\n+++ /dev/null\n")
		default:
			b.WriteString("--- a/" + from + "\n+++ b/" + to + "\n")
		}
		b.WriteString(strings.TrimSuffix(f.Patch, "\n") + "\n")
	}
	return b.String()
}

func fileJSON(f *File) map[string]any {
	m := map[string]any{
		"filename": f.Path, keyStatus: orDefault(restFileStatus[f.Status], "modified"),
		"additions": f.Additions, "deletions": f.Deletions, "changes": f.Additions + f.Deletions,
	}
	if f.PreviousPath != "" {
		m["previous_filename"] = f.PreviousPath
	}
	if f.Patch != "" {
		m["patch"] = f.Patch
	}
	return m
}

// repoForPersonLocked is the repository owner/name as a person sees it,
// or nil: one they hold a role on, or a public one. s.mu is held.
func (s *Server) repoForPersonLocked(p *Person, owner, name string) *Repo {
	for i := range s.repos {
		repo := &s.repos[i]
		if !strings.EqualFold(repo.Owner, owner) || !strings.EqualFold(repo.Name, name) {
			continue
		}
		if _, held := p.Roles[repo.ID]; held || !repo.Private {
			return repo
		}
	}
	return nil
}

// userPullLocked serves what a person's token reads of a pull request:
// /repos/{owner}/{repo}/pulls/{n}, as a diff or as its state and two
// commits, and .../pulls/{n}/files.
// rest is the path after /repos/. A repository the person holds no role
// on is not found unless it is public. s.mu is held.
func (s *Server) userPullLocked(w http.ResponseWriter, r *http.Request, p *Person, rest string) {
	parts := strings.Split(rest, "/")
	if len(parts) < 4 || len(parts) > 5 || parts[2] != "pulls" {
		notFound(w)
		return
	}
	number, err := strconv.Atoi(parts[3])
	repo := s.repoForPersonLocked(p, parts[0], parts[1])
	if err != nil || repo == nil {
		notFound(w)
		return
	}
	pr, ok := s.pulls[pullKey{repoID: repo.ID, number: number}]
	switch {
	case !ok:
		notFound(w)
	case len(parts) == 5 && parts[4] == "files":
		entries(s, w, r, pr.Files, fileJSON)
	case len(parts) == 5:
		notFound(w)
	case !strings.Contains(r.Header.Get("Accept"), DiffMediaType):
		writeJSON(w, http.StatusOK, map[string]any{
			keyNumber: pr.Number, keyState: pr.restState(),
			"head": refJSON(pr.HeadRef, pr.HeadSHA), "base": refJSON(pr.BaseRef, pr.BaseSHA),
		})
	case pr.DiffTooLarge:
		writeJSON(w, http.StatusNotAcceptable, map[string]any{
			keyMessage: DiffTooLargeMessage,
			"errors":   []map[string]string{{"resource": "PullRequest", "field": "diff", "code": "too_large"}},
		})
	default:
		w.Header().Set("Content-Type", DiffMediaType+"; charset=utf-8")
		if _, err := w.Write([]byte(pr.Diff())); err != nil {
			return // the client went away
		}
	}
}
