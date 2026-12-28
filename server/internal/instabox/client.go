// Package instabox is a small HTTP client for the InstaBox machine API.
// It only knows the lifecycle, exec, file and usage calls Still needs.
package instabox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.instabox.sh"
	maxBodyBytes   = 16 << 20
)

// Options configures a Client. APIKey is required.
type Options struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// Client talks to one InstaBox workspace with an API key.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// Error is a safe InstaBox API error. Upstream messages are kept only when
// they are the API's short error envelope, never arbitrary response bodies.
type Error struct {
	Status      int
	Code        string
	Message     string
	Retryable   bool
	RetryAfter  time.Duration
	OperationID string
	RequestID   string
	// Refused is set by CreateMachine when the answer proves that no machine
	// exists. Without it, one may exist or still turn up.
	Refused bool
}

func (e *Error) Error() string {
	if e.Code == "" {
		return "InstaBox request failed"
	}
	return "InstaBox: " + e.Code
}

// IsCode reports whether err is an InstaBox API error with the given code.
func IsCode(err error, code string) bool {
	var target *Error
	return errors.As(err, &target) && target.Code == code
}

// Retryable reports whether the API marked err retryable or it is a transport error.
func Retryable(err error) bool {
	var target *Error
	if errors.As(err, &target) {
		return target.Retryable || target.Status == http.StatusTooManyRequests || target.Status >= 500
	}
	return err != nil
}

// New returns a client. A nil HTTP client uses a conservative transport with
// no whole-client timeout because exec can run for up to ten minutes.
func New(o Options) (*Client, error) {
	key := strings.TrimSpace(o.APIKey)
	if key == "" {
		return nil, errors.New("InstaBox API key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, errors.New("invalid InstaBox API URL")
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 11 * time.Minute,
			ExpectContinueTimeout: time.Second,
			ForceAttemptHTTP2:     true,
		}}
	} else {
		clone := *hc
		hc = &clone
	}
	return &Client{baseURL: base, apiKey: key, http: hc}, nil
}

type envelope struct {
	Error *struct {
		Code              string `json:"code"`
		Message           string `json:"message"`
		Retryable         bool   `json:"retryable"`
		RetryAfterSeconds int    `json:"retryAfterSeconds"`
		OperationID       string `json:"operationId"`
		RequestID         string `json:"requestId"`
	} `json:"error"`
}

func errorFrom(status int, header http.Header, body []byte) *Error {
	out := &Error{Status: status, Code: "request_failed"}
	var env envelope
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		out.Code = env.Error.Code
		out.Message = env.Error.Message
		out.Retryable = env.Error.Retryable
		out.OperationID = env.Error.OperationID
		out.RequestID = env.Error.RequestID
		if env.Error.RetryAfterSeconds > 0 {
			out.RetryAfter = time.Duration(env.Error.RetryAfterSeconds) * time.Second
		}
	}
	if out.RetryAfter == 0 {
		if raw := header.Get("Retry-After"); raw != "" {
			if secs, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && secs > 0 {
				out.RetryAfter = time.Duration(secs) * time.Second
			}
		}
	}
	if out.Code == "request_failed" {
		switch status {
		case http.StatusUnauthorized:
			out.Code = "unauthorized"
		case http.StatusForbidden:
			out.Code = "forbidden"
		case http.StatusNotFound:
			out.Code = "not_found"
		case http.StatusConflict:
			out.Code = "conflict"
		case http.StatusTooManyRequests:
			out.Code = "rate_limited"
		case http.StatusServiceUnavailable:
			out.Code = "unavailable"
		}
	}
	return out
}

func (c *Client) do(ctx context.Context, method, path string, payload any, headers map[string]string, body io.Reader) (*http.Response, error) {
	var reader io.Reader = body
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Still")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Code: "unavailable", Retryable: true}
	}
	return resp, nil
}

func (c *Client) json(ctx context.Context, method, path string, payload any, headers map[string]string, out any) (int, http.Header, error) {
	resp, err := c.do(ctx, method, path, payload, headers, nil)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return 0, nil, &Error{Code: "bad_response"}
	}
	if len(data) > maxBodyBytes {
		return 0, nil, &Error{Code: "bad_response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, resp.Header, errorFrom(resp.StatusCode, resp.Header, data)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, resp.Header, &Error{Code: "bad_response"}
		}
	}
	return resp.StatusCode, resp.Header, nil
}

func idempotencyKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Machine is the subset of an InstaBox machine Still stores.
type Machine struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	State     string            `json:"state"`
	Metadata  map[string]string `json:"metadata"`
	CreatedAt string            `json:"createdAt"`
	DeleteAt  *string           `json:"deleteAt"`
	Spec      struct {
		VCPUs  int `json:"vcpus"`
		MemMiB int `json:"memMiB"`
	} `json:"spec"`
}

// CreateMachineRequest is the create body Still needs.
type CreateMachineRequest struct {
	Name                    string            `json:"name,omitempty"`
	TemplateID              string            `json:"templateId,omitempty"`
	VCPUs                   int               `json:"vcpus,omitempty"`
	MemMiB                  int               `json:"memMiB,omitempty"`
	Metadata                map[string]string `json:"metadata,omitempty"`
	DeleteAfterSeconds      int               `json:"deleteAfterSeconds,omitempty"`
	AutoSuspendAfterSeconds int               `json:"autoSuspendAfterSeconds,omitempty"`
	// Vault set to false keeps the key owner's personal Vault off the machine.
	// Left out, InstaBox delivers it.
	Vault         *bool             `json:"vault,omitempty"`
	Secrets       any               `json:"secrets,omitempty"`
	NetworkPolicy any               `json:"networkPolicy,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
}

// NetworkPolicy lists the only names a machine may connect to.
type NetworkPolicy struct {
	Outbound     string   `json:"outbound"` // "restricted"
	AllowDomains []string `json:"allowDomains"`
}

// Operation is the async InstaBox operation envelope.
type Operation struct {
	ID        string `json:"id"`
	MachineID string `json:"machineId"`
	State     string `json:"state"`
	Type      string `json:"type"`
	Phase     string `json:"phase"`
	Error     *struct {
		Code              string `json:"code"`
		Message           string `json:"message"`
		Retryable         bool   `json:"retryable"`
		RetryAfterSeconds int    `json:"retryAfterSeconds"`
		OperationID       string `json:"operationId"`
		RequestID         string `json:"requestId"`
	} `json:"error"`
	Machine *Machine `json:"machine"`
}

func operationError(op Operation) *Error {
	e := &Error{Code: "operation_failed", OperationID: op.ID}
	if op.Error != nil {
		e.Code = op.Error.Code
		e.Message = op.Error.Message
		e.Retryable = op.Error.Retryable
		e.OperationID = op.Error.OperationID
		e.RequestID = op.Error.RequestID
		if e.OperationID == "" {
			e.OperationID = op.ID
		}
		if op.Error.RetryAfterSeconds > 0 {
			e.RetryAfter = time.Duration(op.Error.RetryAfterSeconds) * time.Second
		}
	}
	return e
}

// WaitOperation long-polls until the operation succeeds or fails.
func (c *Client) WaitOperation(ctx context.Context, id string) (Operation, error) {
	if id == "" {
		return Operation{}, errors.New("InstaBox operation ID is required")
	}
	for {
		var op Operation
		_, _, err := c.json(ctx, http.MethodGet, "/v1/operations/"+url.PathEscape(id)+"?wait=25s", nil, nil, &op)
		if err != nil {
			return Operation{}, err
		}
		switch op.State {
		case "succeeded":
			return op, nil
		case "failed":
			return op, operationError(op)
		case "queued", "running":
			continue
		default:
			if op.State == "" {
				return op, &Error{Code: "bad_response"}
			}
			return op, &Error{Code: "bad_response"}
		}
	}
}

// noMachine marks errors that prove a create request made no machine.
func noMachine(err error, refused func(*Error) bool) error {
	var e *Error
	if errors.As(err, &e) && refused(e) {
		e.Refused = true
	}
	return err
}

// CreateMachine creates a machine and waits for its create operation.
func (c *Client) CreateMachine(ctx context.Context, in CreateMachineRequest) (Machine, error) {
	var op Operation
	headers := map[string]string{"Idempotency-Key": idempotencyKey()}
	status, _, err := c.json(ctx, http.MethodPost, "/v1/machines", in, headers, &op)
	if err != nil {
		// A timeout or a key conflict says nothing about the first request.
		return Machine{}, noMachine(err, func(e *Error) bool {
			return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusRequestTimeout && e.Code != "idempotency_conflict" ||
				e.Status == http.StatusServiceUnavailable && e.Code == "no_capacity"
		})
	}
	if status != http.StatusAccepted && status != http.StatusOK && status != http.StatusCreated {
		return Machine{}, &Error{Status: status, Code: "bad_response"}
	}
	if op.State == "succeeded" && op.Machine != nil {
		return *op.Machine, nil
	}
	if op.ID != "" {
		op, err = c.WaitOperation(ctx, op.ID)
		if err != nil {
			// InstaBox deletes a machine that found no host. Any other failure may
			// leave one, and a failed look at the operation says nothing.
			return Machine{}, noMachine(err, func(e *Error) bool { return op.State == "failed" && e.Code == "no_capacity" })
		}
		if op.Machine != nil {
			return *op.Machine, nil
		}
	}
	if op.MachineID == "" {
		return Machine{}, &Error{Code: "bad_response"}
	}
	return c.GetMachine(ctx, op.MachineID)
}

// GetMachine reads one machine.
func (c *Client) GetMachine(ctx context.Context, id string) (Machine, error) {
	var m Machine
	_, _, err := c.json(ctx, http.MethodGet, "/v1/machines/"+url.PathEscape(id), nil, nil, &m)
	return m, err
}

// ListMachines lists all pages matching the metadata labels.
func (c *Client) ListMachines(ctx context.Context, metadata map[string]string) ([]Machine, error) {
	out := []Machine{}
	cursor := ""
	for page := 0; page < 100; page++ {
		q := url.Values{}
		q.Set("limit", "100")
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		for k, v := range metadata {
			q.Add("metadata", k+":"+v)
		}
		var list struct {
			Machines   []Machine `json:"machines"`
			NextCursor *string   `json:"nextCursor"`
		}
		_, _, err := c.json(ctx, http.MethodGet, "/v1/machines?"+q.Encode(), nil, nil, &list)
		if err != nil {
			return nil, err
		}
		out = append(out, list.Machines...)
		if list.NextCursor == nil || *list.NextCursor == "" {
			return out, nil
		}
		cursor = *list.NextCursor
	}
	return out, nil
}

// ExecRequest runs one command. Set either Cmd or Argv.
type ExecRequest struct {
	Cmd            string            `json:"cmd,omitempty"`
	Argv           []string          `json:"argv,omitempty"`
	Cwd            string            `json:"cwd,omitempty"`
	Envs           map[string]string `json:"envs,omitempty"`
	Stdin          string            `json:"stdin,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

// ExecResult is the command outcome. A non-zero exit code is not an error.
type ExecResult struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exitCode"`
	TimedOut  bool   `json:"timedOut"`
	Truncated bool   `json:"truncated"`
	Signal    string `json:"signal"`
}

// Exec runs a command and returns its output and exit code.
func (c *Client) Exec(ctx context.Context, id string, in ExecRequest) (ExecResult, error) {
	var out ExecResult
	_, _, err := c.json(ctx, http.MethodPost, "/v1/machines/"+url.PathEscape(id)+"/exec", in, nil, &out)
	return out, err
}

// UploadFile writes bytes to a path inside a running machine.
func (c *Client) UploadFile(ctx context.Context, id, path string, data []byte) error {
	q := url.Values{"path": {path}, "parents": {"true"}}
	resp, err := c.do(ctx, http.MethodPut, "/v1/machines/"+url.PathEscape(id)+"/files?"+q.Encode(), nil,
		map[string]string{"Content-Type": "application/octet-stream"}, bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errorFrom(resp.StatusCode, resp.Header, body)
	}
	return nil
}

// DownloadFile reads a file from a running machine.
func (c *Client) DownloadFile(ctx context.Context, id, path string) ([]byte, error) {
	q := url.Values{"path": {path}}
	resp, err := c.do(ctx, http.MethodGet, "/v1/machines/"+url.PathEscape(id)+"/files/content?"+q.Encode(), nil, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, &Error{Code: "bad_response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFrom(resp.StatusCode, resp.Header, data)
	}
	if len(data) > maxBodyBytes {
		return nil, &Error{Code: "too_large"}
	}
	return data, nil
}

func (c *Client) lifecycle(ctx context.Context, method, path string, headers map[string]string) error {
	if headers == nil {
		headers = map[string]string{}
	}
	if headers["Idempotency-Key"] == "" {
		headers["Idempotency-Key"] = idempotencyKey()
	}
	var op Operation
	_, _, err := c.json(ctx, method, path, nil, headers, &op)
	if err != nil {
		return err
	}
	if op.ID == "" {
		if op.State == "succeeded" {
			return nil
		}
		return &Error{Code: "bad_response"}
	}
	_, err = c.WaitOperation(ctx, op.ID)
	return err
}

// Pause suspends a machine, keeping its memory and files.
func (c *Client) Pause(ctx context.Context, id string) error {
	return c.lifecycle(ctx, http.MethodPost, "/v1/machines/"+url.PathEscape(id)+"/suspend", nil)
}

// Resume resumes a paused machine.
func (c *Client) Resume(ctx context.Context, id string) error {
	return c.lifecycle(ctx, http.MethodPost, "/v1/machines/"+url.PathEscape(id)+"/resume", nil)
}

// Delete deletes a machine and its disks. A missing machine is already deleted.
func (c *Client) Delete(ctx context.Context, id string) error {
	headers := map[string]string{
		"Idempotency-Key":  idempotencyKey(),
		"X-Confirm-Delete": id,
	}
	var op Operation
	status, _, err := c.json(ctx, http.MethodDelete, "/v1/machines/"+url.PathEscape(id), nil, headers, &op)
	if err != nil {
		if IsCode(err, "not_found") || status == http.StatusNotFound {
			return nil
		}
		return err
	}
	if op.ID == "" {
		return nil
	}
	_, err = c.WaitOperation(ctx, op.ID)
	if IsCode(err, "not_found") {
		return nil
	}
	return err
}

// MachineUsage is the billed usage for one machine window.
type MachineUsage struct {
	From           string  `json:"from"`
	To             string  `json:"to"`
	RunningSeconds int64   `json:"runningSeconds"`
	VCPUSeconds    int64   `json:"vcpuSeconds"`
	MemGiBSeconds  float64 `json:"memGiBSeconds"`
	DiskGiBSeconds int64   `json:"diskGiBSeconds"`
	EgressBytes    int64   `json:"egressBytes"`
}

// Usage reads a machine's usage for a time window. Zero times use the API default.
func (c *Client) Usage(ctx context.Context, id string, from, to time.Time) (MachineUsage, error) {
	q := url.Values{}
	if !from.IsZero() {
		q.Set("from", from.UTC().Format(time.RFC3339))
	}
	if !to.IsZero() {
		q.Set("to", to.UTC().Format(time.RFC3339))
	}
	path := "/v1/machines/" + url.PathEscape(id) + "/usage"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out MachineUsage
	_, _, err := c.json(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// String is useful in logs and tests without exposing the API key.
func (c *Client) String() string {
	if c == nil {
		return "instabox.Client(nil)"
	}
	return fmt.Sprintf("instabox.Client(%s)", c.baseURL)
}
