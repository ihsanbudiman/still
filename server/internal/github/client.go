package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBaseURL = "https://api.github.com"
	maxBodyBytes   = 8 << 20
	requestTimeout = 30 * time.Second
	// A repository archive can be 128 MB, so its body gets longer than a request.
	downloadTimeout = 10 * time.Minute
)

var (
	ErrBadKey = errors.New("invalid GitHub App private key")
	ErrExists = &Error{Code: "exists"}
)

type Client struct {
	appID   int64
	key     *rsa.PrivateKey
	baseURL string
	http    *http.Client

	mu     sync.Mutex
	tokens map[tokenKey]cachedToken
}

type Options struct {
	BaseURL string
	HTTP    *http.Client
}

type App struct {
	ID   int64
	Name string
	URL  string
}

type Repo struct {
	ExternalID     int64
	InstallationID int64
	FullName       string
	URL            string
	DefaultBranch  string
}

type Branch struct {
	Name string
	URL  string
	SHA  string
}

type Error struct {
	Code    string
	Status  int
	RetryAt time.Time
}

func (e *Error) Error() string     { return Message(e.Code) }
func (e *Error) ErrorCode() string { return e.Code }

// Message returns a fixed, user-safe sentence for a GitHub error code. Upstream
// response text is never exposed.
func Message(code string) string {
	switch code {
	case "auth":
		return "GitHub rejected the connection. Check the App credentials and permissions."
	case "not_found":
		return "GitHub could not find that item."
	case "rate_limited":
		return "GitHub is rate limiting requests. Try again later."
	case "exists":
		return "That branch already exists on GitHub."
	case "unavailable":
		return "GitHub is unavailable. Try again later."
	case "bad_response":
		return "GitHub returned an unexpected response."
	case "rejected":
		return "GitHub did not accept the request."
	case "conflict":
		return "The pull request has merge conflicts with the base branch."
	case "checks_pending":
		return "Required checks or branch protection are still pending."
	case "head_changed":
		return "New commits were pushed after the review. Run a new review before merging."
	case "no_pull_request":
		return "No pull request was found to merge."
	default:
		return "GitHub request failed."
	}
}

func NewClient(appID int64, privateKeyPEM []byte, o Options) (*Client, error) {
	if appID <= 0 {
		return nil, ErrBadKey
	}
	key, err := parsePrivateKey(privateKeyPEM)
	if err != nil {
		return nil, ErrBadKey
	}
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = defaultBaseURL
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Transport: safeTransport()}
	} else {
		clone := *hc
		hc = &clone
		if hc.Transport == nil {
			hc.Transport = safeTransport()
		}
	}
	hc.Timeout = requestTimeout
	hc.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		appID: appID, key: key, baseURL: base, http: hc,
		tokens: map[tokenKey]cachedToken{},
	}, nil
}

func safeTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: requestTimeout,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
	}
}

func parsePrivateKey(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, ErrBadKey
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		if err := key.Validate(); err != nil {
			return nil, ErrBadKey
		}
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrBadKey
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, ErrBadKey
	}
	if err := key.Validate(); err != nil {
		return nil, ErrBadKey
	}
	return key, nil
}

type tokenKey struct {
	installation int64
	repository   int64
	permissions  string
}

type cachedToken struct {
	token   string
	expires time.Time
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (c *Client) jwt() (string, error) {
	now := time.Now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iss": c.appID,
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
	})
	if err != nil {
		return "", &Error{Code: "bad_response"}
	}
	input := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", &Error{Code: "unavailable"}
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func permissionKey(permissions map[string]string) string {
	keys := make([]string, 0, len(permissions))
	for k := range permissions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(permissions[k])
		b.WriteByte(';')
	}
	return b.String()
}

func (c *Client) installationToken(ctx context.Context, installationID, repositoryID int64, permissions map[string]string) (string, tokenKey, error) {
	key := tokenKey{installation: installationID, repository: repositoryID, permissions: permissionKey(permissions)}
	c.mu.Lock()
	entry, ok := c.tokens[key]
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expires) {
		return entry.token, key, nil
	}
	jwt, err := c.jwt()
	if err != nil {
		return "", key, err
	}
	payload := map[string]any{}
	if repositoryID > 0 {
		payload["repository_ids"] = []int64{repositoryID}
	}
	if len(permissions) > 0 {
		payload["permissions"] = permissions
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	resp, err := c.send(ctx, http.MethodPost, path, jwt, payload, nil)
	if err != nil {
		return "", key, err
	}
	if resp.status == http.StatusUnprocessableEntity {
		// GitHub refuses a permission or repository the App was not granted.
		return "", key, &Error{Code: "auth"}
	}
	if resp.status != http.StatusCreated {
		return "", key, errorFor(resp)
	}
	var data struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(resp.body, &data); err != nil || data.Token == "" || data.ExpiresAt == "" {
		return "", key, &Error{Code: "bad_response"}
	}
	expires, err := time.Parse(time.RFC3339, data.ExpiresAt)
	if err != nil {
		return "", key, &Error{Code: "bad_response"}
	}
	c.mu.Lock()
	if time.Now().Before(expires.Add(-5 * time.Minute)) {
		c.tokens[key] = cachedToken{token: data.Token, expires: expires.Add(-5 * time.Minute)}
	} else {
		delete(c.tokens, key)
	}
	c.mu.Unlock()
	return data.Token, key, nil
}

func (c *Client) evictToken(key tokenKey) {
	c.mu.Lock()
	delete(c.tokens, key)
	c.mu.Unlock()
}

func (c *Client) send(ctx context.Context, method, path, token string, payload any, headers map[string]string) (response, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return response{}, &Error{Code: "bad_response"}
		}
		body = bytes.NewReader(data)
	}
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, c.baseURL+path, body)
	if err != nil {
		return response{}, &Error{Code: "bad_response"}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Still")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, &Error{Code: "unavailable"}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, &Error{Code: "bad_response"}
	}
	if len(data) > maxBodyBytes {
		return response{}, &Error{Code: "bad_response"}
	}
	return response{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

func errorFor(resp response) error {
	status := resp.status
	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		var retryAt time.Time
		limited := status == http.StatusTooManyRequests
		if raw := resp.header.Get("Retry-After"); raw != "" {
			if secs, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && secs >= 0 {
				retryAt = time.Now().Add(time.Duration(secs) * time.Second)
				limited = true
			} else if when, err := http.ParseTime(raw); err == nil {
				retryAt = when
				limited = true
			}
		}
		if resp.header.Get("X-RateLimit-Remaining") == "0" {
			if reset, err := strconv.ParseInt(strings.TrimSpace(resp.header.Get("X-RateLimit-Reset")), 10, 64); err == nil && reset > 0 {
				retryAt = time.Unix(reset, 0)
				limited = true
			}
		}
		if limited {
			if retryAt.IsZero() {
				retryAt = time.Now().Add(time.Minute)
			}
			return &Error{Code: "rate_limited", Status: status, RetryAt: retryAt}
		}
		if status == http.StatusForbidden {
			return &Error{Code: "auth", Status: status}
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return &Error{Code: "auth", Status: status}
	case status == http.StatusNotFound:
		return &Error{Code: "not_found", Status: status}
	case status == http.StatusUnprocessableEntity:
		// The same request would be refused again, so callers must not retry it.
		return &Error{Code: "rejected", Status: status}
	case status >= 500:
		return &Error{Code: "unavailable", Status: status}
	case status >= 300 && status < 400:
		return &Error{Code: "bad_response", Status: status}
	default:
		return &Error{Code: "bad_response", Status: status}
	}
}

func (c *Client) installationRequest(ctx context.Context, installationID, repositoryID int64, permissions map[string]string, method, path string, payload any, headers map[string]string) (response, error) {
	token, key, err := c.installationToken(ctx, installationID, repositoryID, permissions)
	if err != nil {
		return response{}, err
	}
	resp, err := c.send(ctx, method, path, token, payload, headers)
	if err != nil {
		return response{}, err
	}
	if resp.status == http.StatusUnauthorized {
		// A server-side expiry can happen between the cache check and the call.
		// Refresh once rather than surfacing an auth error for a valid App.
		c.evictToken(key)
		token, _, err = c.installationToken(ctx, installationID, repositoryID, permissions)
		if err != nil {
			return response{}, err
		}
		return c.send(ctx, method, path, token, payload, headers)
	}
	return resp, nil
}

func splitRepo(r Repo) (string, string, bool) {
	owner, name, ok := strings.Cut(r.FullName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", false
	}
	return owner, name, true
}

func escapeSegment(s string) string { return url.PathEscape(s) }

func escapeBranch(s string) string {
	parts := strings.Split(s, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func repoPrefix(owner, name string) string {
	return "/repos/" + escapeSegment(owner) + "/" + escapeSegment(name)
}

func (c *Client) App(ctx context.Context) (App, error) {
	jwt, err := c.jwt()
	if err != nil {
		return App{}, err
	}
	resp, err := c.send(ctx, http.MethodGet, "/app", jwt, nil, nil)
	if err != nil {
		return App{}, err
	}
	if resp.status != http.StatusOK {
		return App{}, errorFor(resp)
	}
	var data struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(resp.body, &data); err != nil || data.ID <= 0 {
		return App{}, &Error{Code: "bad_response"}
	}
	return App{ID: data.ID, Name: data.Name, URL: data.HTMLURL}, nil
}

func (c *Client) Repositories(ctx context.Context) ([]Repo, error) {
	jwt, err := c.jwt()
	if err != nil {
		return nil, err
	}
	type installationItem struct {
		ID          int64   `json:"id"`
		SuspendedAt *string `json:"suspended_at"`
	}
	installations := []installationItem{}
	for page := 1; page <= 10; page++ {
		resp, err := c.send(ctx, http.MethodGet, "/app/installations?per_page=100&page="+strconv.Itoa(page), jwt, nil, nil)
		if err != nil {
			return nil, err
		}
		if resp.status != http.StatusOK {
			return nil, errorFor(resp)
		}
		var data []installationItem
		if err := json.Unmarshal(resp.body, &data); err != nil {
			return nil, &Error{Code: "bad_response"}
		}
		installations = append(installations, data...)
		if len(data) < 100 {
			break
		}
	}
	out := []Repo{}
	permissions := map[string]string{"metadata": "read"}
	for _, installation := range installations {
		if installation.SuspendedAt != nil {
			continue
		}
		installationCount := 0
		for page := 1; len(out) < 1000; page++ {
			query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}.Encode()
			r, err := c.installationRequest(ctx, installation.ID, 0, permissions, http.MethodGet, "/installation/repositories?"+query, nil, nil)
			if err != nil {
				return nil, err
			}
			if r.status != http.StatusOK {
				return nil, errorFor(r)
			}
			var data struct {
				TotalCount   int `json:"total_count"`
				Repositories []struct {
					ID            int64  `json:"id"`
					FullName      string `json:"full_name"`
					HTMLURL       string `json:"html_url"`
					DefaultBranch string `json:"default_branch"`
				} `json:"repositories"`
			}
			if err := json.Unmarshal(r.body, &data); err != nil {
				return nil, &Error{Code: "bad_response"}
			}
			for _, repo := range data.Repositories {
				if len(out) >= 1000 {
					break
				}
				out = append(out, Repo{
					ExternalID: repo.ID, InstallationID: installation.ID,
					FullName: repo.FullName, URL: repo.HTMLURL, DefaultBranch: repo.DefaultBranch,
				})
				installationCount++
			}
			if len(data.Repositories) < 100 || installationCount >= data.TotalCount || len(data.Repositories) == 0 {
				break
			}
		}
	}
	return out, nil
}

func (c *Client) CreateBranch(ctx context.Context, r Repo, base, name string) (Branch, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return Branch{}, &Error{Code: "not_found"}
	}
	prefix := repoPrefix(owner, repoName)
	readPerm := map[string]string{"contents": "read", "metadata": "read"}
	writePerm := map[string]string{"contents": "write", "metadata": "read"}
	refResp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, readPerm, http.MethodGet,
		prefix+"/git/ref/heads/"+escapeBranch(base), nil, nil)
	if err != nil {
		return Branch{}, err
	}
	if refResp.status != http.StatusOK {
		return Branch{}, errorFor(refResp)
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(refResp.body, &ref); err != nil || ref.Object.SHA == "" {
		return Branch{}, &Error{Code: "bad_response"}
	}
	createResp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, writePerm, http.MethodPost,
		prefix+"/git/refs", map[string]any{"ref": "refs/heads/" + name, "sha": ref.Object.SHA}, nil)
	if err != nil {
		return Branch{}, err
	}
	if createResp.status == http.StatusUnprocessableEntity {
		if strings.Contains(strings.ToLower(string(createResp.body)), "already exists") {
			return Branch{}, ErrExists
		}
		return Branch{}, errorFor(createResp)
	}
	if createResp.status != http.StatusCreated {
		return Branch{}, errorFor(createResp)
	}
	var created struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(createResp.body, &created); err != nil {
		return Branch{}, &Error{Code: "bad_response"}
	}
	sha := created.Object.SHA
	if sha == "" {
		sha = ref.Object.SHA
	}
	branchURL := strings.TrimRight(r.URL, "/")
	if branchURL == "" {
		branchURL = "https://github.com/" + r.FullName
	}
	return Branch{Name: name, URL: branchURL + "/tree/" + escapeBranch(name), SHA: sha}, nil
}

// Branches lists every branch of a repository. ETags are only returned when
// the complete list fit on one page.
func (c *Client) Branches(ctx context.Context, r Repo, etag string) ([]Branch, string, bool, bool, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return nil, "", false, false, &Error{Code: "not_found"}
	}
	prefix := repoPrefix(owner, repoName)
	permissions := map[string]string{"contents": "read", "metadata": "read"}
	branches := []Branch{}
	var pageETag string
	for page := 1; page <= 30; page++ {
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}.Encode()
		headers := map[string]string{}
		if page == 1 && etag != "" {
			headers["If-None-Match"] = etag
		}
		resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, permissions, http.MethodGet,
			prefix+"/branches?"+query, nil, headers)
		if err != nil {
			return nil, "", false, false, err
		}
		if page == 1 && resp.status == http.StatusNotModified {
			return nil, "", false, true, nil
		}
		if resp.status != http.StatusOK {
			return nil, "", false, false, errorFor(resp)
		}
		if page == 1 {
			pageETag = resp.header.Get("ETag")
		}
		var data []struct {
			Name   string `json:"name"`
			Commit struct {
				SHA string `json:"sha"`
			} `json:"commit"`
			Links struct {
				HTML string `json:"html"`
			} `json:"_links"`
		}
		if err := json.Unmarshal(resp.body, &data); err != nil {
			return nil, "", false, false, &Error{Code: "bad_response"}
		}
		for _, b := range data {
			u := b.Links.HTML
			if u == "" {
				base := strings.TrimRight(r.URL, "/")
				if base == "" {
					base = "https://github.com/" + r.FullName
				}
				u = base + "/tree/" + escapeBranch(b.Name)
			}
			branches = append(branches, Branch{Name: b.Name, URL: u, SHA: b.Commit.SHA})
		}
		if len(data) < 100 {
			nextETag := ""
			if page == 1 {
				nextETag = pageETag
			}
			return branches, nextETag, true, false, nil
		}
	}
	return branches, "", false, false, nil
}

type pull struct {
	Number     int64
	Title      string
	URL        string
	HeadBranch string
	BaseBranch string
	HeadSHA    string
	State      string
	Draft      bool
	Fork       bool
	UpdatedAt  time.Time
}

func parseGitHubTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, raw)
}

// Pulls lists pull requests, newest updated first. It continues onto older
// pages only while the last item is newer than the previous sync.
func (c *Client) Pulls(ctx context.Context, r Repo, etag string, previousSyncedAt *time.Time, baseline bool) ([]pull, string, bool, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return nil, "", false, &Error{Code: "not_found"}
	}
	prefix := repoPrefix(owner, repoName)
	permissions := map[string]string{"pull_requests": "read", "metadata": "read"}
	maxPages := 10
	if baseline {
		maxPages = 3
	}
	pulls := []pull{}
	var pageETag string
	for page := 1; page <= maxPages; page++ {
		query := url.Values{
			"state": {"all"}, "sort": {"updated"}, "direction": {"desc"},
			"per_page": {"100"}, "page": {strconv.Itoa(page)},
		}.Encode()
		headers := map[string]string{}
		if page == 1 && etag != "" {
			headers["If-None-Match"] = etag
		}
		resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, permissions, http.MethodGet,
			prefix+"/pulls?"+query, nil, headers)
		if err != nil {
			return nil, "", false, err
		}
		if page == 1 && resp.status == http.StatusNotModified {
			return nil, "", true, nil
		}
		if resp.status != http.StatusOK {
			return nil, "", false, errorFor(resp)
		}
		if page == 1 {
			pageETag = resp.header.Get("ETag")
		}
		var data []struct {
			Number   int64   `json:"number"`
			Title    string  `json:"title"`
			HTMLURL  string  `json:"html_url"`
			State    string  `json:"state"`
			Draft    bool    `json:"draft"`
			MergedAt *string `json:"merged_at"`
			Updated  string  `json:"updated_at"`
			Head     struct {
				Ref  string `json:"ref"`
				SHA  string `json:"sha"`
				Repo *struct {
					FullName string `json:"full_name"`
				} `json:"repo"`
			} `json:"head"`
			Base struct {
				Ref string `json:"ref"`
			} `json:"base"`
		}
		if err := json.Unmarshal(resp.body, &data); err != nil {
			return nil, "", false, &Error{Code: "bad_response"}
		}
		for _, item := range data {
			updated, err := parseGitHubTime(item.Updated)
			if err != nil {
				return nil, "", false, &Error{Code: "bad_response"}
			}
			state := "open"
			if item.MergedAt != nil && *item.MergedAt != "" {
				state = "merged"
			} else if item.State == "closed" {
				state = "closed"
			} else if item.State != "open" {
				return nil, "", false, &Error{Code: "bad_response"}
			}
			fork := item.Head.Repo == nil || !strings.EqualFold(item.Head.Repo.FullName, r.FullName)
			pulls = append(pulls, pull{
				Number: item.Number, Title: item.Title, URL: item.HTMLURL,
				HeadBranch: item.Head.Ref, BaseBranch: item.Base.Ref, HeadSHA: item.Head.SHA,
				State: state, Draft: item.Draft, Fork: fork, UpdatedAt: updated,
			})
		}
		if len(data) < 100 || page == maxPages {
			break
		}
		if baseline {
			continue
		}
		last := pulls[len(pulls)-1]
		if previousSyncedAt != nil && !last.UpdatedAt.After(*previousSyncedAt) {
			break
		}
		if previousSyncedAt == nil && !last.UpdatedAt.After(time.Time{}) {
			break
		}
	}
	return pulls, pageETag, false, nil
}

// Checks combines check runs and the combined commit status into one display
// state: failed, running, passed or none.
func (c *Client) Checks(ctx context.Context, r Repo, sha string) (string, error) {
	owner, repoName, ok := splitRepo(r)
	if !ok {
		return "", &Error{Code: "not_found"}
	}
	prefix := repoPrefix(owner, repoName)
	failed, running, hasResult := false, false, false
	checkPerm := map[string]string{"checks": "read", "metadata": "read"}
	for page := 1; page <= 10; page++ {
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}.Encode()
		resp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, checkPerm, http.MethodGet,
			prefix+"/commits/"+escapeSegment(sha)+"/check-runs?"+query, nil, nil)
		if err != nil {
			return "", err
		}
		if resp.status != http.StatusOK {
			return "", errorFor(resp)
		}
		var data struct {
			TotalCount int `json:"total_count"`
			CheckRuns  []struct {
				Status     string  `json:"status"`
				Conclusion *string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if err := json.Unmarshal(resp.body, &data); err != nil {
			return "", &Error{Code: "bad_response"}
		}
		for _, run := range data.CheckRuns {
			hasResult = true
			if run.Status != "completed" {
				running = true
			}
			if run.Conclusion != nil {
				switch *run.Conclusion {
				case "failure", "timed_out", "cancelled", "action_required":
					failed = true
				}
			}
		}
		if len(data.CheckRuns) < 100 || len(data.CheckRuns) >= data.TotalCount || len(data.CheckRuns) == 0 {
			break
		}
	}
	statusPerm := map[string]string{"statuses": "read", "metadata": "read"}
	statusResp, err := c.installationRequest(ctx, r.InstallationID, r.ExternalID, statusPerm, http.MethodGet,
		prefix+"/commits/"+escapeSegment(sha)+"/status", nil, nil)
	if err != nil {
		return "", err
	}
	if statusResp.status != http.StatusOK {
		return "", errorFor(statusResp)
	}
	var status struct {
		State      string `json:"state"`
		TotalCount int    `json:"total_count"`
	}
	if err := json.Unmarshal(statusResp.body, &status); err != nil {
		return "", &Error{Code: "bad_response"}
	}
	if status.TotalCount > 0 {
		hasResult = true
		switch status.State {
		case "failure", "error":
			failed = true
		case "pending":
			running = true
		}
	}
	switch {
	case failed:
		return "failed", nil
	case running:
		return "running", nil
	case hasResult:
		return "passed", nil
	default:
		return "none", nil
	}
}
