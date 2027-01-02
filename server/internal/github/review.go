package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const maxPullDiffBytes = 512 << 10

var pullURLNumberPattern = regexp.MustCompile(`/pull/(\d+)(?:$|[/?#])`)

// PullNumberFromURL extracts the pull request number from a GitHub pull URL.
func PullNumberFromURL(raw string) (int64, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Path == "" {
		return 0, false
	}
	match := pullURLNumberPattern.FindStringSubmatch(u.Path)
	if len(match) != 2 {
		return 0, false
	}
	n, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// PullDiff returns the unified diff of a pull request, truncated safely when
// larger than maxPullDiffBytes.
func (c *Client) PullDiff(ctx context.Context, r Repo, number int64) (string, error) {
	if number <= 0 {
		return "", &Error{Code: "not_found"}
	}
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return "", &Error{Code: "not_found"}
	}
	perm := map[string]string{"contents": "read", "pull_requests": "read", "metadata": "read"}
	resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, perm, http.MethodGet,
		fmt.Sprintf("%s/pulls/%d", repoPrefix(owner, repoName), number),
		nil, map[string]string{"Accept": "application/vnd.github.v3.diff"})
	if err != nil {
		return "", err
	}
	if resp.status < 200 || resp.status >= 300 {
		return "", errorFor(resp)
	}
	data := resp.body
	if len(data) > maxPullDiffBytes {
		return string(data[:maxPullDiffBytes]) + "\n\n[Diff truncated after 512 KiB.]\n", nil
	}
	return string(data), nil
}

// CommentOnPull posts a review comment on a pull request.
func (c *Client) CommentOnPull(ctx context.Context, r Repo, number int64, body string) error {
	if number <= 0 || strings.TrimSpace(body) == "" {
		return nil
	}
	return c.repoWrite(ctx, r, http.MethodPost, fmt.Sprintf("/issues/%d/comments", number), map[string]any{
		"body": body,
	}, nil)
}

// HasPullCommentContaining reports whether a pull request has a comment whose
// body contains marker. It reads every page of issue comments.
func (c *Client) HasPullCommentContaining(ctx context.Context, r Repo, number int64, marker string) (bool, error) {
	if number <= 0 || strings.TrimSpace(marker) == "" {
		return false, nil
	}
	for page := 1; page <= 30; page++ {
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}.Encode()
		var comments []struct {
			Body string `json:"body"`
		}
		if _, _, err := c.repoPullsRead(ctx, r, fmt.Sprintf("/issues/%d/comments?%s", number, query), &comments); err != nil {
			return false, err
		}
		for _, comment := range comments {
			if strings.Contains(comment.Body, marker) {
				return true, nil
			}
		}
		if len(comments) < 100 {
			return false, nil
		}
	}
	return false, nil
}

// MergePull marks a draft pull request ready for review (if needed) and merges
// it on GitHub. Already-merged pull requests succeed idempotently.
func (c *Client) MergePull(ctx context.Context, r Repo, number int64, commitTitle, expectedSHA string) error {
	if number <= 0 {
		return &Error{Code: "not_found"}
	}
	var pr struct {
		State          string `json:"state"`
		Merged         bool   `json:"merged"`
		Draft          bool   `json:"draft"`
		NodeID         string `json:"node_id"`
		Mergeable      *bool  `json:"mergeable"`
		MergeableState string `json:"mergeable_state"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if _, _, err := c.repoPullsRead(ctx, r, fmt.Sprintf("/pulls/%d", number), &pr); err != nil {
		return err
	}
	if pr.Merged {
		return nil
	}
	if pr.State != "open" {
		return &Error{Code: "rejected"}
	}
	expected := strings.TrimSpace(expectedSHA)
	if expected != "" && pr.Head.SHA != "" && !strings.EqualFold(pr.Head.SHA, expected) {
		return &Error{Code: "head_changed", Status: http.StatusConflict}
	}
	if pr.Draft && pr.NodeID != "" {
		if err := c.markPullReadyForReview(ctx, r, pr.NodeID); err != nil {
			return err
		}
	}
	payload := map[string]any{}
	if title := strings.TrimSpace(commitTitle); title != "" {
		payload["commit_title"] = title
	}
	if expected != "" {
		payload["sha"] = expected
	}
	merge := func() error {
		return c.repoWrite(ctx, r, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", number), payload, nil)
	}
	err := merge()
	if err == nil {
		return nil
	}
	// If the repository disallows merge commits (422 or 405), try squash merge once.
	var ge *Error
	if isRejected(err) || (errors.As(err, &ge) && ge.Status == http.StatusMethodNotAllowed) {
		payload["merge_method"] = "squash"
		if squashErr := merge(); squashErr == nil {
			return nil
		} else {
			err = squashErr
		}
	}
	// Preserve non-merge errors (auth, rate_limited, unavailable, context cancellation).
	var mergeErr *Error
	if !errors.As(err, &mergeErr) {
		return err
	}
	switch mergeErr.Status {
	case http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity:
	default:
		return err
	}
	// Someone may have merged it between our read and write. GitHub then
	// answers 405, 409 or 422; trust the pull request's current state and
	// distinguish head changes, merge conflicts, and checks or branch protection.
	var again struct {
		Merged         bool   `json:"merged"`
		Mergeable      *bool  `json:"mergeable"`
		MergeableState string `json:"mergeable_state"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	state, mergeable := pr.MergeableState, pr.Mergeable
	headSHA := pr.Head.SHA
	if _, _, readErr := c.repoPullsRead(ctx, r, fmt.Sprintf("/pulls/%d", number), &again); readErr == nil {
		if again.Merged {
			return nil
		}
		state, mergeable = again.MergeableState, again.Mergeable
		headSHA = again.Head.SHA
	}
	status := mergeErr.Status
	if expected != "" && headSHA != "" && !strings.EqualFold(headSHA, expected) {
		return &Error{Code: "head_changed", Status: status}
	}
	code := "rejected"
	switch {
	case state == "dirty" || (mergeable != nil && !*mergeable):
		code = "conflict"
	case state == "blocked" || state == "unstable" || state == "behind" || state == "draft":
		code = "checks_pending"
	}
	return &Error{Code: code, Status: status}
}

// PullMerged reports whether a pull request has already been merged.
func (c *Client) PullMerged(ctx context.Context, r Repo, number int64) (bool, error) {
	if number <= 0 {
		return false, &Error{Code: "not_found"}
	}
	var pr struct {
		Merged bool `json:"merged"`
	}
	if _, _, err := c.repoPullsRead(ctx, r, fmt.Sprintf("/pulls/%d", number), &pr); err != nil {
		return false, err
	}
	return pr.Merged, nil
}

func (c *Client) markPullReadyForReview(ctx context.Context, r Repo, nodeID string) error {
	const mutation = `mutation($id: ID!) { markPullRequestReadyForReview(input: { pullRequestId: $id }) { pullRequest { isDraft } } }`
	resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, PullRequestPermissions(),
		http.MethodPost, "/graphql", map[string]any{
			"query":     mutation,
			"variables": map[string]any{"id": nodeID},
		}, nil)
	if err != nil {
		return err
	}
	if resp.status < 200 || resp.status >= 300 {
		return errorFor(resp)
	}
	var out struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if len(resp.body) > 0 && json.Unmarshal(resp.body, &out) == nil && len(out.Errors) > 0 {
		return &Error{Code: "rejected"}
	}
	return nil
}

// MergePullURLs merges every pull request URL in a project using the workspace
// GitHub connection. It is used by server-owned actions such as Retry merge.
func (s *Service) MergePullURLs(ctx context.Context, workspaceID, projectID, issueKey, title string, fullNames, pullURLs, expectedSHAs []string) error {
	if len(pullURLs) == 0 {
		return &Error{Code: "no_pull_request"}
	}
	linked, err := s.LinkedRepositories(ctx, workspaceID, projectID)
	if err != nil {
		return err
	}
	byName := make(map[string]LinkedRepo, len(linked))
	for _, repo := range linked {
		byName[strings.ToLower(repo.FullName)] = repo
	}
	hub, err := s.Client(ctx, s.Pool, workspaceID)
	if err != nil {
		return err
	}
	for i, rawURL := range pullURLs {
		num, ok := PullNumberFromURL(rawURL)
		if !ok {
			return &Error{Code: "no_pull_request"}
		}
		fullName := ""
		if i < len(fullNames) {
			fullName = fullNames[i]
		}
		repo, ok := byName[strings.ToLower(fullName)]
		if !ok {
			return &Error{Code: "not_found"}
		}
		expected := ""
		if i < len(expectedSHAs) {
			expected = expectedSHAs[i]
		}
		if err := hub.MergePull(ctx, repo.Repo, num, title, expected); err != nil {
			return err
		}
	}
	return nil
}
