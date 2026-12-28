package github

import (
	"context"
	"encoding/json"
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

// MergePull marks a draft pull request ready for review (if needed) and merges
// it on GitHub. Already-merged pull requests succeed idempotently.
func (c *Client) MergePull(ctx context.Context, r Repo, number int64, commitTitle string) error {
	if number <= 0 {
		return &Error{Code: "not_found"}
	}
	var pr struct {
		State  string `json:"state"`
		Merged bool   `json:"merged"`
		Draft  bool   `json:"draft"`
		NodeID string `json:"node_id"`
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
	if pr.Draft && pr.NodeID != "" {
		if err := c.markPullReadyForReview(ctx, r, pr.NodeID); err != nil {
			return err
		}
	}
	payload := map[string]any{}
	if title := strings.TrimSpace(commitTitle); title != "" {
		payload["commit_title"] = title
	}
	err := c.repoWrite(ctx, r, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", number), payload, nil)
	if err == nil {
		return nil
	}
	// If the repository disallows merge commits, try squash merge once.
	var ge *Error
	if isRejected(err) || (errorsAs(err, &ge) && ge.Code == "rejected") {
		payload["merge_method"] = "squash"
		return c.repoWrite(ctx, r, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", number), payload, nil)
	}
	return err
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

func errorsAs(err error, target **Error) bool {
	if e, ok := err.(*Error); ok {
		*target = e
		return true
	}
	return false
}
