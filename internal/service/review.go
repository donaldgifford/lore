package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
)

// ErrInvalid is returned for input the review functions refuse. The
// error wrapping it says what was wrong, in words a person can read.
var ErrInvalid = errors.New("invalid input")

// Limits on what a person keeps in a draft. GitHub refuses a comment
// body past 65536 characters.
const (
	MaxBodyLen       = 65536
	MaxDraftComments = 500
	maxPathLen       = 4096
)

// Sides of a diff, as GitHub names them.
const (
	SideLeft  = "LEFT"
	SideRight = "RIGHT"
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// PullRef names a pull request the way GitHub's URLs do.
type PullRef struct {
	Owner  string
	Repo   string
	Number int
}

// ReviewReader is the part of the store the review screen reads.
// *store.Reader implements it.
type ReviewReader interface {
	PullByName(ctx context.Context, set store.RepoSet, owner, repo string, number int) (store.PullRecord, error)
	ReviewComments(ctx context.Context, set store.RepoSet, repoID int64, number int) ([]store.ReviewComment, error)
	CanPush(ctx context.Context, set store.RepoSet, userID, repoID int64) (bool, error)
	ViewerReview(ctx context.Context, set store.RepoSet, userID, repoID int64, number int) (*store.ViewerReview, error)
}

// ReviewState is where a person's drafts and viewed files are kept.
// *store.Reviews implements it.
type ReviewState interface {
	Draft(ctx context.Context, k store.ReviewKey) (store.Draft, error)
	SaveDraft(ctx context.Context, k store.ReviewKey, d *store.Draft, now time.Time) error
	Viewed(ctx context.Context, k store.ReviewKey) ([]string, error)
	SetViewed(ctx context.Context, k store.ReviewKey, path string, viewed bool, now time.Time) error
}

// UserTokens calls GitHub as a person. *tokens.Source implements it.
type UserTokens interface {
	Do(ctx context.Context, userID int64, fn func(context.Context, *user.Client) error) error
}

// ReviewOptions are what a Review needs.
type ReviewOptions struct {
	Reader ReviewReader
	State  ReviewState
	Tokens UserTokens
	// WebBase is the address of GitHub's web pages, https://github.com
	// when empty.
	WebBase string
	// Now is the clock, time.Now when nil.
	Now func() time.Time
	// Actions is what the Review needs to act on GitHub for a person.
	// The zero value is a Review that refuses every action.
	Actions ActionOptions
}

// Review answers what the review screen shows of a pull request, and
// keeps what the person reviewing leaves on it before they submit.
type Review struct {
	reader  ReviewReader
	state   ReviewState
	tokens  UserTokens
	webBase string
	now     func() time.Time
	diffs   *diffCache
	act     ActionOptions
}

// NewReview returns a Review.
func NewReview(opts *ReviewOptions) *Review {
	r := &Review{
		reader: opts.Reader, state: opts.State, tokens: opts.Tokens,
		webBase: strings.TrimRight(opts.WebBase, "/"), now: opts.Now, diffs: newDiffCache(), act: opts.Actions,
	}
	r.act.defaults()
	if r.webBase == "" {
		r.webBase = "https://github.com"
	}
	if r.now == nil {
		r.now = time.Now
	}
	return r
}

// Pull is a pull request as the review screen's header shows it to one
// person.
type Pull struct {
	store.PullRecord

	// IsAuthor reports whether the person asking opened it. GitHub does
	// not let an author approve their own pull request.
	IsAuthor bool
	// URL is the pull request on GitHub.
	URL string
	// CanPush reports whether GitHub said the person may push to the
	// repository, when lore last asked. GitHub counts an approval toward
	// a branch's requirements only from someone who can. The UI says so;
	// lore refuses no one for it.
	CanPush bool
	// CanAct reports whether actions are on: with them off the screen
	// offers none.
	CanAct bool
	// Mine is the person's own review as it stands, nil when they have
	// none. The screen shows it: GitHub's decision for the branch does not
	// say what one person did, and is empty where no review is required.
	Mine *store.ViewerReview
}

// find resolves ref for p: who they are and the pull request, which is
// store.ErrNotFound when it does not exist or they may not see it. Every
// function here starts with it, so none reaches GitHub, the cache or a
// person's own state for a pull request outside their repositories.
func (r *Review) find(ctx context.Context, p auth.Principal, ref PullRef) (int64, *Pull, error) {
	id, ok := p.UserID()
	if !ok {
		return 0, nil, ErrNotAPerson
	}
	set, err := p.AllowedRepos(ctx)
	if err != nil {
		return 0, nil, err
	}
	rec, err := r.reader.PullByName(ctx, set, ref.Owner, ref.Repo, ref.Number)
	if err != nil {
		return 0, nil, err
	}
	return id, &Pull{
		PullRecord: rec,
		IsAuthor:   rec.AuthorID != 0 && rec.AuthorID == id,
		URL:        fmt.Sprintf("%s/%s/%s/pull/%d", r.webBase, rec.Owner, rec.Repo, rec.Number),
	}, nil
}

// Pull returns the pull request's header.
func (r *Review) Pull(ctx context.Context, p auth.Principal, ref PullRef) (*Pull, error) {
	id, pull, err := r.find(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	set, err := p.AllowedRepos(ctx)
	if err != nil {
		return nil, err
	}
	if pull.CanPush, err = r.reader.CanPush(ctx, set, id, pull.RepoID); err != nil {
		return nil, err
	}
	if pull.Mine, err = r.reader.ViewerReview(ctx, set, id, pull.RepoID, pull.Number); err != nil {
		return nil, err
	}
	pull.CanAct = r.act.Enabled
	return pull, nil
}

// OmittedFile is a changed file a partial diff has no patch for.
type OmittedFile struct {
	Path string
	// Status is GitHub's: added, removed, modified, renamed and so on.
	Status    string
	Additions int
	Deletions int
}

// Diff is a pull request's changes as a unified diff.
type Diff struct {
	BaseSHA string
	HeadSHA string
	// Patch is the diff, one "diff --git" section per file.
	Patch string
	// Partial reports that GitHub refused the whole diff for its size
	// and Patch was put together from the files listing instead: it may
	// lack files, and it lacks the patches of the files in Omitted.
	Partial bool
	Omitted []OmittedFile
	// MoreFiles reports that the pull request changes more files than a
	// partial diff lists.
	MoreFiles bool
	// URL is the pull request's changes on GitHub.
	URL string
}

// Diff returns the pull request's diff, read from GitHub with the
// person's own token: GitHub checks their access on that request,
// whatever lore's cache of it says. A diff is kept in memory for
// DiffCacheTTL and served from there only after find has passed.
func (r *Review) Diff(ctx context.Context, p auth.Principal, ref PullRef) (*Diff, error) {
	id, pull, err := r.find(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	key := diffKey{repoID: pull.RepoID, baseSHA: pull.BaseSHA, headSHA: pull.HeadSHA}
	// Without both commits the key does not name one diff.
	keyed := pull.BaseSHA != "" && pull.HeadSHA != ""
	if keyed {
		if d, ok := r.diffs.get(key, r.now()); ok {
			return d.at(pull), nil
		}
	}
	d := &Diff{BaseSHA: pull.BaseSHA, HeadSHA: pull.HeadSHA}
	err = r.tokens.Do(ctx, id, func(ctx context.Context, gh *user.Client) error {
		return fetchDiff(ctx, gh, &pull.PullRecord, d)
	})
	switch {
	case errors.Is(err, github.ErrNotFound), errors.Is(err, github.ErrForbidden):
		// GitHub no longer shows the person the repository and lore has
		// not caught up. It answers as any pull request they cannot see.
		return nil, store.ErrNotFound
	case err != nil:
		return nil, err
	}
	if keyed {
		r.diffs.put(key, d, r.now())
	}
	return d.at(pull), nil
}

// at is the diff as an answer about one pull request. Two pull requests
// between the same commits share the cached text and not the link.
func (d *Diff) at(pull *Pull) *Diff {
	out := *d
	out.URL = pull.URL + "/files"
	return &out
}

// fetchDiff fills d from GitHub: the diff media type, and the files
// listing when GitHub refuses that for size. It can run twice, so it
// sets every field it touches.
func fetchDiff(ctx context.Context, gh *user.Client, pull *store.PullRecord, d *Diff) error {
	raw, err := gh.Diff(ctx, pull.Owner, pull.Repo, pull.Number)
	if err == nil {
		d.Patch, d.Partial, d.Omitted, d.MoreFiles = string(raw), false, nil, false
		return nil
	}
	if !errors.Is(err, user.ErrDiffTooLarge) {
		return err
	}
	files, more, err := gh.Files(ctx, pull.Owner, pull.Repo, pull.Number)
	if err != nil {
		return err
	}
	d.Patch, d.Omitted = assemble(files)
	d.Partial, d.MoreFiles = true, more
	return nil
}

// assemble writes the files listing as one unified diff, with the
// headers the diff media type gives each file, and returns the files
// that came with no patch.
func assemble(files []user.File) (string, []OmittedFile) {
	var (
		b       strings.Builder
		omitted []OmittedFile
	)
	for i := range files {
		f := &files[i]
		if f.Patch == "" {
			omitted = append(omitted, OmittedFile{Path: f.Path, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions})
			continue
		}
		from := f.PreviousPath
		if from == "" {
			from = f.Path
		}
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", from, f.Path)
		switch f.Status {
		case "added":
			fmt.Fprintf(&b, "new file mode 100644\n--- /dev/null\n+++ b/%s\n", f.Path)
		case "removed":
			fmt.Fprintf(&b, "deleted file mode 100644\n--- a/%s\n+++ /dev/null\n", from)
		default:
			fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", from, f.Path)
		}
		b.WriteString(strings.TrimSuffix(f.Patch, "\n"))
		b.WriteByte('\n')
	}
	return b.String(), omitted
}

// Comments returns the review comments already on the pull request,
// oldest first, each with where in the diff it was made.
func (r *Review) Comments(ctx context.Context, p auth.Principal, ref PullRef) ([]store.ReviewComment, error) {
	set, err := allowed(ctx, p)
	if err != nil {
		return nil, err
	}
	rec, err := r.reader.PullByName(ctx, set, ref.Owner, ref.Repo, ref.Number)
	if err != nil {
		return nil, err
	}
	return r.reader.ReviewComments(ctx, set, rec.RepoID, rec.Number)
}

func allowed(ctx context.Context, p auth.Principal) (store.RepoSet, error) {
	if _, ok := p.UserID(); !ok {
		return store.RepoSet{}, ErrNotAPerson
	}
	return p.AllowedRepos(ctx)
}

// Draft is what a person has left on one head commit of a pull request
// without sending it.
type Draft struct {
	store.Draft

	HeadSHA string
	// Viewed is the files they marked viewed, sorted.
	Viewed []string
}

// key resolves ref and headSHA to the person's review of that commit.
func (r *Review) key(ctx context.Context, p auth.Principal, ref PullRef, headSHA string) (store.ReviewKey, error) {
	if !shaRE.MatchString(headSHA) {
		return store.ReviewKey{}, fmt.Errorf("%w: head_sha is not a commit id", ErrInvalid)
	}
	id, pull, err := r.find(ctx, p, ref)
	if err != nil {
		return store.ReviewKey{}, err
	}
	return store.ReviewKey{UserID: id, RepoID: pull.RepoID, Number: pull.Number, HeadSHA: headSHA}, nil
}

// Draft returns the person's draft review of a head commit and the
// files they marked viewed at it. Someone with neither gets an empty
// Draft.
func (r *Review) Draft(ctx context.Context, p auth.Principal, ref PullRef, headSHA string) (*Draft, error) {
	k, err := r.key(ctx, p, ref, headSHA)
	if err != nil {
		return nil, err
	}
	return r.draft(ctx, k)
}

func (r *Review) draft(ctx context.Context, k store.ReviewKey) (*Draft, error) {
	d, err := r.state.Draft(ctx, k)
	if err != nil {
		return nil, err
	}
	viewed, err := r.state.Viewed(ctx, k)
	if err != nil {
		return nil, err
	}
	return &Draft{Draft: d, HeadSHA: k.HeadSHA, Viewed: viewed}, nil
}

// SaveDraft replaces the person's draft review of a head commit with
// body and comments. Saving nothing removes it. Nothing is sent to
// GitHub.
func (r *Review) SaveDraft(
	ctx context.Context, p auth.Principal, ref PullRef, headSHA, body string, comments []store.DraftComment,
) (*Draft, error) {
	if err := checkDraft(body, comments); err != nil {
		return nil, err
	}
	k, err := r.key(ctx, p, ref, headSHA)
	if err != nil {
		return nil, err
	}
	if err := r.state.SaveDraft(ctx, k, &store.Draft{Body: body, Comments: comments}, r.now()); err != nil {
		return nil, err
	}
	return r.draft(ctx, k)
}

func checkDraft(body string, comments []store.DraftComment) error {
	if utf8.RuneCountInString(body) > MaxBodyLen {
		return fmt.Errorf("%w: the review body is longer than %d characters", ErrInvalid, MaxBodyLen)
	}
	if len(comments) > MaxDraftComments {
		return fmt.Errorf("%w: a draft holds at most %d comments", ErrInvalid, MaxDraftComments)
	}
	seen := make(map[string]bool, len(comments))
	for i := range comments {
		c := &comments[i]
		if seen[c.ID] {
			return fmt.Errorf("%w: two comments have the id %q", ErrInvalid, c.ID)
		}
		if wrong := checkComment(c); wrong != "" {
			return fmt.Errorf("%w: comment %d %s", ErrInvalid, i, wrong)
		}
		seen[c.ID] = true
	}
	return nil
}

// checkComment says what is wrong with a draft comment, or "".
func checkComment(c *store.DraftComment) string {
	switch {
	case c.ID == "" || len(c.ID) > 64:
		return "needs an id of at most 64 characters"
	case !validPath(c.Path):
		return "names no file"
	case c.Side != SideLeft && c.Side != SideRight:
		return fmt.Sprintf("is on side %q, which is neither LEFT nor RIGHT", c.Side)
	case c.Line < 1:
		return "is on no line"
	case c.StartLine < 0 || (c.StartLine == 0) != (c.StartSide == ""):
		return "starts a range it does not finish"
	case c.StartSide != "" && c.StartSide != SideLeft && c.StartSide != SideRight:
		return fmt.Sprintf("starts on side %q", c.StartSide)
	case utf8.RuneCountInString(c.Body) > MaxBodyLen:
		return fmt.Sprintf("is longer than %d characters", MaxBodyLen)
	}
	return ""
}

func validPath(path string) bool {
	return path != "" && len(path) <= maxPathLen && utf8.ValidString(path) && !strings.ContainsRune(path, 0)
}

// SetViewed marks a file of a head commit viewed by the person, or not,
// and returns the files they have marked viewed at it, sorted.
func (r *Review) SetViewed(ctx context.Context, p auth.Principal, ref PullRef, headSHA, path string, viewed bool) ([]string, error) {
	if !validPath(path) {
		return nil, fmt.Errorf("%w: path names no file", ErrInvalid)
	}
	k, err := r.key(ctx, p, ref, headSHA)
	if err != nil {
		return nil, err
	}
	if err := r.state.SetViewed(ctx, k, path, viewed, r.now()); err != nil {
		return nil, err
	}
	return r.state.Viewed(ctx, k)
}
