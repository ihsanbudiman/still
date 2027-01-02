package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxPublishFiles    = 300
	maxPublishFileSize = 8 << 20
	// MaxTarballBytes is how large one repository archive may be.
	MaxTarballBytes = 128 << 20
	// GitHub limits how often content is created. Small text files go into the
	// tree request itself, so that most changes need no request per file.
	maxInlineFile = 100 << 10
	maxInlineAll  = 1 << 20
)

// Change is one file to write or delete in a delegated branch.
type Change struct {
	Path    string
	Content []byte
	Delete  bool
	Mode    string // 100644 or 100755; empty means 100644
}

// DraftPull is the pull request Still opens for an agent session.
type DraftPull struct {
	Number int64
	URL    string
	Title  string
	Branch string
	Base   string
}

// DownloadTarball fetches a repository archive at a branch or commit.
func (c *Client) DownloadTarball(ctx context.Context, r Repo, ref string) ([]byte, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return nil, &Error{Code: "not_found"}
	}
	if ref == "" {
		ref = r.DefaultBranch
	}
	if ref == "" {
		ref = "main"
	}
	readPerm := map[string]string{"contents": "read", "metadata": "read"}
	token, key, err := c.installationToken(ctx, r.InstallationID, r.ExternalID, readPerm)
	if err != nil {
		return nil, err
	}
	path := repoPrefix(owner, repoName) + "/tarball/" + escapeBranch(ref)
	target := c.baseURL + path
	downloads := *c.http
	downloads.Timeout = downloadTimeout
	renewed := false
	for redirects := 0; redirects < 4; redirects++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, &Error{Code: "bad_response"}
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "Still")
		if redirects == 0 {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := downloads.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &Error{Code: "unavailable"}
		}
		if resp.StatusCode == http.StatusUnauthorized && redirects == 0 && !renewed {
			renewed = true
			resp.Body.Close()
			c.evictToken(key)
			token, _, err = c.installationToken(ctx, r.InstallationID, r.ExternalID, readPerm)
			if err != nil {
				return nil, err
			}
			redirects--
			continue
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			location := resp.Header.Get("Location")
			resp.Body.Close()
			if location == "" {
				return nil, &Error{Code: "bad_response"}
			}
			next, err := url.Parse(location)
			if err != nil {
				return nil, &Error{Code: "bad_response"}
			}
			target = next.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
			return nil, errorFor(response{status: resp.StatusCode, header: resp.Header, body: body})
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, MaxTarballBytes+1))
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &Error{Code: "bad_response"}
		}
		if len(data) == 0 {
			return nil, &Error{Code: "bad_response"}
		}
		if len(data) > MaxTarballBytes {
			return nil, &Error{Code: "too_large"}
		}
		return data, nil
	}
	return nil, &Error{Code: "bad_response"}
}

func (c *Client) repoWrite(ctx context.Context, r Repo, method, suffix string, payload any, out any) error {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return &Error{Code: "not_found"}
	}
	writePerm := map[string]string{"contents": "write", "pull_requests": "write", "metadata": "read"}
	resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, writePerm, method,
		repoPrefix(owner, repoName)+suffix, payload, nil)
	if err != nil {
		return err
	}
	if resp.status < 200 || resp.status >= 300 {
		return errorFor(resp)
	}
	if out != nil && len(resp.body) > 0 {
		if err := json.Unmarshal(resp.body, out); err != nil {
			return &Error{Code: "bad_response"}
		}
	}
	return nil
}

func (c *Client) repoRead(ctx context.Context, r Repo, suffix string, out any) (int, []byte, error) {
	return c.repoReadWithPerm(ctx, r, map[string]string{"contents": "read", "metadata": "read"}, suffix, out)
}

func (c *Client) repoPullsRead(ctx context.Context, r Repo, suffix string, out any) (int, []byte, error) {
	return c.repoReadWithPerm(ctx, r, map[string]string{"contents": "read", "pull_requests": "read", "metadata": "read"}, suffix, out)
}

func (c *Client) repoReadWithPerm(ctx context.Context, r Repo, perm map[string]string, suffix string, out any) (int, []byte, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return 0, nil, &Error{Code: "not_found"}
	}
	resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, perm, http.MethodGet,
		repoPrefix(owner, repoName)+suffix, nil, nil)
	if err != nil {
		return 0, nil, err
	}
	if resp.status < 200 || resp.status >= 300 {
		return resp.status, resp.body, errorFor(resp)
	}
	if out != nil {
		if err := json.Unmarshal(resp.body, out); err != nil {
			return resp.status, resp.body, &Error{Code: "bad_response"}
		}
	}
	return resp.status, resp.body, nil
}

type branchRef struct {
	Object struct {
		SHA string `json:"sha"`
	} `json:"object"`
}

var errEmptyRepo = errors.New("github repository is empty")

func isEmptyRepoBody(body []byte) bool {
	return strings.Contains(strings.ToLower(string(body)), "empty")
}

func (c *Client) branchRef(ctx context.Context, r Repo, branch string) (string, bool, error) {
	var ref branchRef
	status, body, err := c.repoRead(ctx, r, "/git/ref/heads/"+escapeBranch(branch), &ref)
	if err != nil {
		if status == http.StatusNotFound {
			return "", false, nil
		}
		if status == http.StatusConflict && isEmptyRepoBody(body) {
			return "", false, errEmptyRepo
		}
		return "", false, err
	}
	if ref.Object.SHA == "" {
		return "", false, &Error{Code: "bad_response"}
	}
	return ref.Object.SHA, true, nil
}

// initEmptyRepo bootstraps a brand-new empty GitHub repository via the
// Contents API so agents can start from scratch and open pull requests against
// branch. GitHub's low-level Git Data endpoints refuse 0-commit repositories
// with HTTP 409 until an initial commit exists.
func (c *Client) initEmptyRepo(ctx context.Context, r Repo, branch string) (string, error) {
	if branch == "" {
		branch = r.DefaultBranch
	}
	if branch == "" {
		branch = "main"
	}
	_, repoName, ok := splitRepo(r)
	if !ok {
		return "", &Error{Code: "not_found"}
	}
	content := fmt.Sprintf("# %s\n", repoName)
	var created struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	err := c.repoWrite(ctx, r, http.MethodPut, "/contents/README.md", map[string]any{
		"message": "Initialize repository",
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
		"branch":  branch,
	}, &created)
	if err != nil {
		// Another worker or person may have just pushed the initial commit.
		if sha, found, refErr := c.branchRef(ctx, r, branch); refErr == nil && found && sha != "" {
			return sha, nil
		}
		return "", err
	}
	if created.Commit.SHA != "" {
		return created.Commit.SHA, nil
	}
	sha, found, err := c.branchRef(ctx, r, branch)
	if err != nil {
		return "", err
	}
	if !found {
		return "", &Error{Code: "bad_response"}
	}
	return sha, nil
}

// treeEntry names a file by its blob or carries its content. A deletion has
// neither and must say so with an explicit null.
type treeEntry map[string]any

func (c *Client) treeEntries(ctx context.Context, r Repo, changes []Change) ([]treeEntry, error) {
	entries := make([]treeEntry, 0, len(changes))
	sorted := append([]Change(nil), changes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	inline := maxInlineAll
	for _, change := range sorted {
		mode := change.Mode
		if mode != "100755" {
			mode = "100644"
		}
		entry := treeEntry{"path": strings.TrimPrefix(change.Path, "/"), "mode": mode, "type": "blob"}
		entries = append(entries, entry)
		size := len(change.Content)
		switch {
		case change.Delete:
			entry["sha"] = nil
			continue
		case size > 0 && size <= maxInlineFile && size <= inline && utf8.Valid(change.Content) && bytes.IndexByte(change.Content, 0) < 0:
			entry["content"] = string(change.Content)
			inline -= size
			continue
		}
		var blob struct {
			SHA string `json:"sha"`
		}
		err := c.repoWrite(ctx, r, http.MethodPost, "/git/blobs", map[string]any{
			"content": base64.StdEncoding.EncodeToString(change.Content), "encoding": "base64",
		}, &blob)
		if err != nil {
			return nil, err
		}
		if blob.SHA == "" {
			return nil, &Error{Code: "bad_response"}
		}
		entry["sha"] = blob.SHA
	}
	return entries, nil
}

func (c *Client) commitTree(ctx context.Context, r Repo, commit string) (string, error) {
	var out struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if _, _, err := c.repoRead(ctx, r, "/git/commits/"+url.PathEscape(commit), &out); err != nil {
		return "", err
	}
	if out.Tree.SHA == "" {
		return "", &Error{Code: "bad_response"}
	}
	return out.Tree.SHA, nil
}

// createTree puts entries on top of a commit's files. The same files always
// give the same tree.
func (c *Client) createTree(ctx context.Context, r Repo, commit string, entries []treeEntry) (string, error) {
	base, err := c.commitTree(ctx, r, commit)
	if err != nil {
		return "", err
	}
	var tree struct {
		SHA string `json:"sha"`
	}
	if err := c.repoWrite(ctx, r, http.MethodPost, "/git/trees", map[string]any{"base_tree": base, "tree": entries}, &tree); err != nil {
		return "", err
	}
	if tree.SHA == "" {
		return "", &Error{Code: "bad_response"}
	}
	return tree.SHA, nil
}

// PublishDraftPull creates a commit from base plus changes, puts it on branch,
// and opens (or returns) a draft pull request. It never checks out or runs code.
func (c *Client) PublishDraftPull(ctx context.Context, r Repo, base, branch, title, body string, changes []Change) (DraftPull, error) {
	return c.PublishDraftPullFrom(ctx, r, base, "", branch, title, body, changes)
}

// PublishDraftPullFrom is PublishDraftPull for changes made on an earlier
// commit of base. Changes replace whole files, so putting them on a newer
// commit would silently undo what others did since. Empty means the latest.
func (c *Client) PublishDraftPullFrom(ctx context.Context, r Repo, base, commit, branch, title, body string, changes []Change) (DraftPull, error) {
	if base == "" {
		base = r.DefaultBranch
	}
	if base == "" {
		base = "main"
	}
	if !routeValidGitRef(branch) || branch == base {
		return DraftPull{}, errors.New("invalid branch name")
	}
	if len(changes) == 0 || len(changes) > maxPublishFiles {
		return DraftPull{}, errors.New("invalid change set")
	}
	seen := map[string]bool{}
	for _, change := range changes {
		path := strings.TrimPrefix(change.Path, "/")
		if path == "" || strings.HasPrefix(path, "../") || strings.Contains(path, "/../") || strings.ContainsRune(path, 0) || seen[path] {
			return DraftPull{}, errors.New("invalid change path")
		}
		if !change.Delete && len(change.Content) > maxPublishFileSize {
			return DraftPull{}, errors.New("changed file is too large")
		}
		seen[path] = true
	}
	owner, _, ok := splitRepo(r)
	if !ok {
		return DraftPull{}, &Error{Code: "not_found"}
	}

	var err error
	baseSHA := commit
	if baseSHA == "" {
		baseSHA, _, err = c.branchRef(ctx, r, base)
		if errors.Is(err, errEmptyRepo) {
			baseSHA, err = c.initEmptyRepo(ctx, r, base)
		}
		if err != nil {
			return DraftPull{}, err
		}
	}
	if baseSHA == "" {
		return DraftPull{}, &Error{Code: "not_found"}
	}
	branchSHA, branchExists, err := c.branchRef(ctx, r, branch)
	if err != nil {
		return DraftPull{}, err
	}
	entries, err := c.treeEntries(ctx, r, changes)
	if err != nil {
		return DraftPull{}, err
	}
	tree, err := c.createTree(ctx, r, baseSHA, entries)
	if err != nil {
		return DraftPull{}, err
	}
	parentSHA := baseSHA
	if branchExists {
		parentSHA = branchSHA
		// An earlier try may have stopped after it pushed this commit, or an open
		// draft PR may already have these exact changes. Only create a new commit
		// when the resulting tree differs from the branch tip.
		published, err := c.commitTree(ctx, r, branchSHA)
		if err != nil {
			return DraftPull{}, err
		}
		if published == tree {
			parentSHA = ""
		} else if branchSHA != baseSHA {
			if tree, err = c.createTree(ctx, r, branchSHA, entries); err != nil {
				return DraftPull{}, err
			}
			if published == tree {
				parentSHA = ""
			}
		}
	}
	if parentSHA != "" {
		message := title
		if strings.TrimSpace(message) == "" {
			message = "Changes from Still agent"
		}
		var created struct {
			SHA string `json:"sha"`
		}
		if err := c.repoWrite(ctx, r, http.MethodPost, "/git/commits", map[string]any{
			"message": message, "tree": tree, "parents": []string{parentSHA},
		}, &created); err != nil {
			return DraftPull{}, err
		}
		if created.SHA == "" {
			return DraftPull{}, &Error{Code: "bad_response"}
		}
		if branchExists {
			err = c.repoWrite(ctx, r, http.MethodPatch, "/git/refs/heads/"+escapeBranch(branch), map[string]any{
				"sha": created.SHA, "force": false,
			}, nil)
		} else {
			err = c.repoWrite(ctx, r, http.MethodPost, "/git/refs", map[string]any{
				"ref": "refs/heads/" + branch, "sha": created.SHA,
			}, nil)
			if isRejected(err) {
				// The branch may be there after all, from a try whose answer was
				// lost. The next try then continues with it.
				if _, exists, readErr := c.branchRef(ctx, r, branch); exists || readErr != nil {
					return DraftPull{}, &Error{Code: "unavailable"}
				}
			}
		}
		if err != nil {
			return DraftPull{}, err
		}
	}

	// Return an existing open PR for this branch (now updated with any new commit),
	// or open a new draft pull request.
	head := owner + ":" + branch
	var existing []struct {
		Number  int64  `json:"number"`
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		Draft   bool   `json:"draft"`
	}
	query := url.Values{"state": {"open"}, "head": {head}, "base": {base}, "per_page": {"10"}}
	_, _, err = c.repoPullsRead(ctx, r, "/pulls?"+query.Encode(), &existing)
	if err != nil {
		return DraftPull{}, err
	}
	for _, pull := range existing {
		if pull.Number > 0 && pull.HTMLURL != "" {
			return DraftPull{Number: pull.Number, URL: pull.HTMLURL, Title: pull.Title, Branch: branch, Base: base}, nil
		}
	}

	var pull struct {
		Number  int64  `json:"number"`
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
	}
	err = c.repoWrite(ctx, r, http.MethodPost, "/pulls", map[string]any{
		"title": title, "head": branch, "base": base, "body": body, "draft": true,
	}, &pull)
	if err != nil {
		// If a parallel worker opened it first, return the existing draft.
		var again []struct {
			Number  int64  `json:"number"`
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
		}
		_, _, readErr := c.repoPullsRead(ctx, r, "/pulls?"+query.Encode(), &again)
		if readErr != nil && isRejected(err) {
			return DraftPull{}, readErr
		}
		for _, item := range again {
			if item.Number > 0 && item.HTMLURL != "" {
				return DraftPull{Number: item.Number, URL: item.HTMLURL, Title: item.Title, Branch: branch, Base: base}, nil
			}
		}
		return DraftPull{}, err
	}
	if pull.Number <= 0 || pull.HTMLURL == "" {
		return DraftPull{}, &Error{Code: "bad_response"}
	}
	if pull.Title == "" {
		pull.Title = title
	}
	return DraftPull{Number: pull.Number, URL: pull.HTMLURL, Title: pull.Title, Branch: branch, Base: base}, nil
}

func isRejected(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "rejected"
}

// PullRequestPermissions is the GitHub App permission set M17 needs.
func PullRequestPermissions() map[string]string {
	return map[string]string{"contents": "write", "pull_requests": "write", "metadata": "read"}
}
