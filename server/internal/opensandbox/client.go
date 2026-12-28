// Package opensandbox is a small HTTP client for a self-hosted OpenSandbox
// server. It only knows the calls that Still needs, and it reaches the inside of
// a sandbox through the server, so Still needs one address only.
package opensandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	keyHeader = "OPEN-SANDBOX-API-KEY"
	// execd runs in every sandbox. It has the commands and the files.
	execdPort = "44772"

	maxBodyBytes = 16 << 20
	maxErrorBody = 64 << 10
	// Like InstaBox, a command returns at most 1 MiB. The rest is cut off.
	maxOutput = 1 << 20
	// One event holds one piece of the output, as JSON.
	maxEvent = 8 << 20
)

// Options configures a Client. A server may work without an API key.
type Options struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// Client talks to one OpenSandbox server.
type Client struct {
	baseURL, apiKey string
	http            *http.Client
}

// Error is a failed request. Message is the server's own text: it may contain
// anything, so never show or log it.
type Error struct {
	// Status is 0 if the server did not answer.
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return "OpenSandbox: " + e.Code }

// IsGone reports whether the server knows no sandbox with this ID. A plain 404
// may come from something else at the same address, and proves nothing.
func IsGone(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && strings.HasSuffix(e.Code, "SANDBOX_NOT_FOUND")
}

func New(o Options) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, errors.New("invalid OpenSandbox server URL")
	}
	client := http.Client{Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		// A create request answers once the image is there. Its context ends it.
		ResponseHeaderTimeout: 11 * time.Minute,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}}
	if o.HTTP != nil {
		client = *o.HTTP
	}
	// A redirect could take the API key to another host.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: base, apiKey: strings.TrimSpace(o.APIKey), http: &client}, nil
}

func (c *Client) do(ctx context.Context, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/v1"+path, body)
	if err != nil {
		return nil, err
	}
	if c.apiKey != "" {
		req.Header.Set(keyHeader, c.apiKey)
	}
	req.Header.Set("User-Agent", "Still")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Code: "unavailable"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, errorFrom(resp, data)
	}
	return resp, nil
}

func errorFrom(resp *http.Response, body []byte) *Error {
	out := &Error{Status: resp.StatusCode}
	var in struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &in) == nil {
		out.Code, out.Message = in.Code, in.Message
	}
	if out.Code == "" { // The egress sidecar answers in plain text.
		out.Code, out.Message = "http_error", string(body)
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
		out.RetryAfter = time.Duration(secs) * time.Second
	}
	return out
}

func read(ctx context.Context, body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBodyBytes+1))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, &Error{Code: "bad_response"}
	case len(data) > maxBodyBytes:
		return nil, &Error{Code: "too_large"}
	}
	return data, nil
}

func (c *Client) json(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(data), "application/json"
	}
	resp, err := c.do(ctx, method, path, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := read(ctx, resp.Body)
	if err != nil || out == nil {
		return err
	}
	if json.Unmarshal(data, out) != nil {
		return &Error{Status: resp.StatusCode, Code: "bad_response"}
	}
	return nil
}

func sandboxPath(id string) string { return "/sandboxes/" + url.PathEscape(id) }
func execdPath(id string) string   { return sandboxPath(id) + "/proxy/" + execdPort }

// Sandbox is the part of a sandbox that Still reads.
type Sandbox struct {
	ID     string `json:"id"`
	Status struct {
		State string `json:"state"`
	} `json:"status"`
	Metadata map[string]string `json:"metadata"`
}

type Image struct {
	URI string `json:"uri"`
}

// Rule allows or denies one host name.
type Rule struct {
	Action string `json:"action"`
	Target string `json:"target"`
}

type NetworkPolicy struct {
	DefaultAction string `json:"defaultAction"`
	Egress        []Rule `json:"egress"`
}

type CredentialProxy struct {
	Enabled bool `json:"enabled"`
}

// CreateRequest always has a network policy and the credential proxy. There is
// no way to leave them out on purpose.
type CreateRequest struct {
	Image      Image    `json:"image"`
	Entrypoint []string `json:"entrypoint"`
	// Timeout is in seconds.
	Timeout         int               `json:"timeout"`
	ResourceLimits  map[string]string `json:"resourceLimits"`
	Env             map[string]string `json:"env"`
	Metadata        map[string]string `json:"metadata"`
	NetworkPolicy   NetworkPolicy     `json:"networkPolicy"`
	CredentialProxy CredentialProxy   `json:"credentialProxy"`
}

func (c *Client) Create(ctx context.Context, in CreateRequest) (Sandbox, error) {
	var out Sandbox
	err := c.json(ctx, http.MethodPost, "/sandboxes", in, &out)
	if err == nil && out.ID == "" {
		err = &Error{Code: "bad_response"}
	}
	return out, err
}

func (c *Client) Get(ctx context.Context, id string) (Sandbox, error) {
	var out Sandbox
	err := c.json(ctx, http.MethodGet, sandboxPath(id), nil, &out)
	if err == nil && out.ID != id {
		err = &Error{Code: "bad_response"}
	}
	return out, err
}

type page struct {
	Items      []Sandbox `json:"items"`
	Pagination *struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pagination"`
}

func (c *Client) page(ctx context.Context, number, size int, metadata map[string]string) (page, error) {
	q := url.Values{"page": {strconv.Itoa(number)}, "pageSize": {strconv.Itoa(size)}}
	if len(metadata) > 0 {
		labels := url.Values{}
		for k, v := range metadata {
			labels.Set(k, v)
		}
		q.Set("metadata", labels.Encode())
	}
	var out page
	err := c.json(ctx, http.MethodGet, "/sandboxes?"+q.Encode(), nil, &out)
	if err == nil && out.Pagination == nil {
		err = &Error{Status: http.StatusNotFound, Code: "bad_response"} // Something else answered.
	}
	return out, err
}

// Ping checks the address and the API key.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.page(ctx, 1, 1, nil)
	return err
}

// List returns every sandbox with these labels.
func (c *Client) List(ctx context.Context, metadata map[string]string) ([]Sandbox, error) {
	var out []Sandbox
	for number := 1; number <= 100; number++ {
		p, err := c.page(ctx, number, 100, metadata)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Items...)
		if !p.Pagination.HasNextPage {
			return out, nil
		}
	}
	return nil, &Error{Code: "too_large"} // Half a list would hide machines.
}

func (c *Client) Resume(ctx context.Context, id string) error {
	return c.json(ctx, http.MethodPost, sandboxPath(id)+"/resume", nil, nil)
}

// Delete succeeds if the sandbox does not exist.
func (c *Client) Delete(ctx context.Context, id string) error {
	err := c.json(ctx, http.MethodDelete, sandboxPath(id), nil, nil)
	if IsGone(err) {
		return nil
	}
	return err
}

// Policy is what the sandbox's network really does.
type Policy struct {
	EnforcementMode string `json:"enforcementMode"`
	Policy          struct {
		DefaultAction string `json:"defaultAction"`
	} `json:"policy"`
}

func (c *Client) NetworkPolicy(ctx context.Context, id string) (Policy, error) {
	var out Policy
	err := c.json(ctx, http.MethodGet, sandboxPath(id)+"/networkpolicy", nil, &out)
	return out, err
}

type (
	Credential struct {
		Name   string           `json:"name"`
		Source CredentialSource `json:"source"`
	}
	CredentialSource struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	Binding struct {
		Name  string `json:"name"`
		Match Match  `json:"match"`
		Auth  Auth   `json:"auth"`
	}
	Match struct {
		Schemes []string `json:"schemes"`
		Hosts   []string `json:"hosts"`
	}
	Auth struct {
		Type    string   `json:"type"`
		Headers []Header `json:"headers"`
	}
	Header struct {
		Name       string `json:"name"`
		Credential string `json:"credential"`
	}
	// Vault holds secrets next to the sandbox, where nothing inside can read them.
	Vault struct {
		Credentials []Credential `json:"credentials"`
		Bindings    []Binding    `json:"bindings"`
	}
)

func (c *Client) CreateVault(ctx context.Context, id string, in Vault) error {
	return c.json(ctx, http.MethodPost, sandboxPath(id)+"/credential-vault", in, nil)
}

// Ready tells whether the sandbox takes commands. It says "Running" a little
// earlier than that.
func (c *Client) Ready(ctx context.Context, id string) error {
	return c.json(ctx, http.MethodGet, execdPath(id)+"/ping", nil, nil)
}

type ExecRequest struct {
	Argv    []string
	Env     map[string]string
	Timeout time.Duration
}

type ExecResult struct {
	Stdout              string
	ExitCode            int
	TimedOut, Truncated bool
}

// Exec runs a command and waits for its end. The answer is a stream of events,
// one JSON object a line.
func (c *Client) Exec(ctx context.Context, id string, in ExecRequest) (ExecResult, error) {
	data, err := json.Marshal(struct {
		Argv    []string          `json:"argv"`
		Env     map[string]string `json:"envs,omitempty"`
		Timeout int64             `json:"timeout"`
		Cancel  bool              `json:"cancel_on_disconnect"`
	}{in.Argv, in.Env, in.Timeout.Milliseconds(), true})
	if err != nil {
		return ExecResult{}, err
	}
	resp, err := c.do(ctx, http.MethodPost, execdPath(id)+"/command", "application/json", bytes.NewReader(data))
	if err != nil {
		return ExecResult{}, err
	}
	defer resp.Body.Close()
	var out ExecResult
	var stdout strings.Builder
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, maxEvent)
	for lines.Scan() {
		line := bytes.TrimSpace(bytes.TrimPrefix(lines.Bytes(), []byte("data:")))
		if len(line) == 0 {
			continue
		}
		var e struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ExitCode *int   `json:"exit_code"`
			Error    *struct {
				Name     string `json:"ename"`
				ExitCode *int   `json:"exit_code"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "stdout":
			room := maxOutput - stdout.Len()
			if len(e.Text) > room {
				e.Text, out.Truncated = e.Text[:room], true
			}
			stdout.WriteString(e.Text)
		case "error":
			out.Stdout, out.ExitCode = stdout.String(), -1
			if e.Error != nil {
				out.TimedOut = e.Error.Name == "CommandTimeout"
				if e.Error.ExitCode != nil && *e.Error.ExitCode != 0 {
					out.ExitCode = *e.Error.ExitCode
				}
			}
			return out, nil
		case "execution_complete":
			out.Stdout = stdout.String()
			if e.ExitCode != nil {
				out.ExitCode = *e.ExitCode
			}
			return out, nil
		}
	}
	if ctx.Err() != nil {
		return ExecResult{}, ctx.Err()
	}
	// The connection ended before the command did.
	return ExecResult{}, &Error{Code: "bad_response"}
}

// Upload writes a file that only its owner can read, and the folders above it.
func (c *Client) Upload(ctx context.Context, id, path string, data []byte) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part := func(name, contentType string, content []byte) {
		w, err := form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="` + name + `"; filename="` + name + `"`}, "Content-Type": {contentType}})
		if err == nil { // A buffer never fails.
			_, _ = w.Write(content)
		}
	}
	metadata, err := json.Marshal(map[string]any{"path": path, "mode": 600}) // Octal digits, written as a decimal.
	if err != nil {
		return err
	}
	part("metadata", "application/json", metadata)
	part("file", "application/octet-stream", data)
	if err := form.Close(); err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, execdPath(id)+"/files/upload", form.FormDataContentType(), &body)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (c *Client) Download(ctx context.Context, id, path string) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, execdPath(id)+"/files/download?"+url.Values{"path": {path}}.Encode(), "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return read(ctx, resp.Body)
}
