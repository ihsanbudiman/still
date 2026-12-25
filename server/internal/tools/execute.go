package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/richtext"
)

// Executor runs tools against the API handler, in this process.
type Executor struct {
	api http.Handler
	// MaxContent bounds the JSON returned to a model. A larger read fails with
	// result_too_large instead of being cut off without notice.
	MaxContent int
}

// New takes httpserver.Application.API, which sits inside the browser guards.
func New(api http.Handler) *Executor { return &Executor{api: api, MaxContent: 1 << 20} }

// Call is one request to run a tool.
type Call struct {
	Tool      string
	Arguments json.RawMessage
	// Principal says who is asking. Role, project access and the credential
	// itself are checked again inside every transaction.
	Principal auth.Principal
	// Scopes are the ones the credential grants. None means nothing runs.
	Scopes []Scope
	// Origin labels the change in history and the activity log.
	Origin change.Origin
	// Key identifies this attempt at a change. Reuse it to retry the same call
	// safely, including after a partial result. Never reuse it for another one.
	Key string
}

// Result reports what happened. Check Err first: when Partial is true, the
// changes in Completed were saved and stay saved.
type Result struct {
	Content json.RawMessage // Rich text appears as Markdown. A partial result describes what was saved.
	File    *File           // Bytes of an image, PDF or export, for clients that can show them.

	Completed []string // API operations that changed something, in order.
	NotRun    []string // Planned changes that were not attempted.
	Partial   bool
	Err       *Error
}

type File struct {
	Name, MediaType string
	Data            []byte
}

// Error carries the API's own code and message, or one of the codes below.
type Error struct {
	Status  int // HTTP status, or zero if no request was made.
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

const (
	CodeUnknownTool      = "unknown_tool"
	CodeScope            = "insufficient_scope"
	CodeArguments        = "invalid_arguments"
	CodeKey              = "missing_key"
	CodeResultTooLarge   = "result_too_large"
	CodeUnknownOutcome   = "unknown_outcome"
	maxArguments         = 36 << 20 // A 25 MiB file as base64, with its name.
	maxResponse          = 32 << 20
	unknownOutcomeAdvice = "The request was interrupted, so the change may or may not be saved. Retry with the same key, or read the current state."
)

type call struct {
	context.Context
	api    http.Handler
	tool   Tool
	key    string
	args   map[string]any
	result *Result
	used   map[string]int
}

// Run never panics and always describes the outcome in its result.
func (e *Executor) Run(ctx context.Context, in Call) (result Result) {
	defer func() {
		result.Partial = result.Err != nil && len(result.Completed) > 0
	}()
	fail := func(code, message string) Result {
		return Result{Err: &Error{Code: code, Message: message}}
	}
	tool, ok := Find(in.Tool)
	if !ok {
		return fail(CodeUnknownTool, "There is no tool with this name.")
	}
	if !tool.granted(in.Scopes) {
		return fail(CodeScope, "This connection does not have the "+string(tool.Scope)+" access that "+tool.Name+" needs.")
	}
	if len(in.Arguments) > maxArguments {
		return fail(CodeArguments, "The arguments are too large.")
	}
	args, err := decode(in.Arguments)
	if err == nil {
		err = tool.Input.check("", args)
	}
	if err != nil {
		return fail(CodeArguments, err.Error())
	}
	if tool.Writes() && strings.TrimSpace(in.Key) == "" {
		return fail(CodeKey, "A change needs a key so that it can be retried safely.")
	}
	ctx = change.WithOrigin(auth.WithPrincipal(ctx, in.Principal), in.Origin)
	c := &call{Context: ctx, api: e.api, tool: tool, key: in.Key, args: args, result: &result, used: map[string]int{}}
	value, err := tool.run(c)
	if err != nil {
		var known *Error
		var input inputError
		switch {
		case errors.As(err, &known):
			result.Err = known
		case errors.As(err, &input):
			result.Err = &Error{Code: CodeArguments, Message: input.message}
		default:
			result.Err = &Error{Code: "internal_error", Message: "Request failed."}
		}
		if len(result.Completed) > 0 {
			saved := *result.Err
			saved.Message = strings.TrimSpace(saved.Message) + " Already saved: " + strings.Join(result.Completed, ", ") + "."
			if len(result.NotRun) > 0 {
				saved.Message += " Not attempted: " + strings.Join(result.NotRun, ", ") + "."
			}
			result.Err = &saved
			result.File = nil
			result.Content = e.saved(value)
		}
		return result
	}
	if len(result.Completed) > 0 {
		result.Content = e.saved(value)
		return result
	}
	if result.Content, err = encode(value); err != nil {
		result.Err = &Error{Code: "internal_error", Message: "Request failed."}
	} else if len(result.Content) > e.MaxContent {
		result.Content, result.File = nil, nil
		result.Err = &Error{Code: CodeResultTooLarge, Message: "This result is too large. Ask for less: use filters, a smaller page or one item."}
	}
	return result
}

// saved describes a change that already happened, so it cannot fail.
func (e *Executor) saved(value any) json.RawMessage {
	content, err := encode(value)
	if err != nil || len(content) > e.MaxContent {
		return json.RawMessage(`{"saved":true,"note":"The change was saved. Its full result is not included; read it separately."}`)
	}
	return content
}

func encode(value any) (json.RawMessage, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(readable(value)); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

// readable replaces rich text documents with Markdown. ToMarkdown keeps
// everything or fails, and then the exact document is better than nothing.
func readable(value any) any {
	switch v := value.(type) {
	case []any:
		for i := range v {
			v[i] = readable(v[i])
		}
	case map[string]any:
		if body, ok := v["body"].(map[string]any); ok && body["type"] == "doc" {
			if markdown, err := richtext.ToMarkdown(api.RichText(body)); err == nil {
				v["body"] = markdown
				// The same text without its formatting.
				delete(v, "description")
			}
		}
		for key := range v {
			v[key] = readable(v[key])
		}
	}
	return value
}

var segment = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
var placeholder = regexp.MustCompile(`\{[a-z]+\}`)

type response struct {
	http.ResponseWriter
	header http.Header
	status int
	body   bytes.Buffer
	full   bool
}

func (r *response) Header() http.Header { return r.header }
func (r *response) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
func (r *response) Write(p []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if r.body.Len()+len(p) > maxResponse {
		r.full = true
		return 0, io.ErrShortWrite
	}
	return r.body.Write(p)
}

// send makes one API request. Path values fill the placeholders in order.
func (c *call) send(id string, path []string, query url.Values, contentType string, body []byte) (*response, error) {
	op, ok := operations[id]
	if !ok || !slices.Contains(c.tool.Operations, id) {
		return nil, fmt.Errorf("tool %s does not declare %s", c.tool.Name, id)
	}
	// The path guards belong to the browser handler, so accept only plain
	// segments here.
	for _, value := range path {
		if !segment.MatchString(value) {
			return nil, badInput("%q is not a valid ID or key.", value)
		}
	}
	next := 0
	target := placeholder.ReplaceAllStringFunc(op.path, func(string) string { next++; return path[next-1] })
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	r, err := http.NewRequestWithContext(c, op.method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.RequestURI = target
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	writes := op.writes(id)
	if writes {
		c.used[id]++
		r.Header.Set("Idempotency-Key", derivedKey(c.key, c.tool.Name, id, c.used[id]))
	}
	w := &response{header: http.Header{}}
	finished := c.serve(w, r)
	if !finished || w.status >= 400 || w.status == 0 {
		var problem api.APIError
		if !finished || json.Unmarshal(w.body.Bytes(), &problem) != nil || problem.Code == "" {
			problem = api.APIError{Code: "internal_error", Message: "Request failed."}
		}
		// A commit can succeed even though its confirmation was lost.
		if writes && problem.Code == "internal_error" {
			problem = api.APIError{Code: CodeUnknownOutcome, Message: unknownOutcomeAdvice}
		}
		return nil, &Error{Status: w.status, Code: problem.Code, Message: problem.Message}
	}
	if writes {
		c.result.Completed = append(c.result.Completed, id)
	} else if w.full {
		return nil, &Error{Code: CodeResultTooLarge, Message: "This result is too large. Ask for less: use filters, a smaller page or one item."}
	}
	return w, nil
}

// serve recovers a handler's panic. net/http would do that for a connection,
// but a tool may run on a goroutine that would take the server down.
func (c *call) serve(w http.ResponseWriter, r *http.Request) (finished bool) {
	defer func() {
		if recover() != nil {
			finished = false
		}
	}()
	c.api.ServeHTTP(w, r)
	return true
}

// derivedKey gives every step of a call its own key, the same on each retry.
// Arguments are left out on purpose: the API answers idempotency_conflict when
// a key comes back with a different request.
func derivedKey(base, tool, operation string, n int) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{base, tool, operation, strconv.Itoa(n)}, "\x00")))
	return "tool-" + hex.EncodeToString(sum[:])
}

func (c *call) json(id string, path []string, query url.Values, contentType string, body []byte) (any, error) {
	w, err := c.send(id, path, query, contentType, body)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(&w.body)
	d.UseNumber()
	var out any
	if err := d.Decode(&out); err != nil {
		if len(c.result.Completed) > 0 {
			return map[string]any{"saved": true}, nil // The change itself succeeded.
		}
		return nil, err
	}
	return out, nil
}

func (c *call) get(id string, query url.Values, path ...string) (any, error) {
	return c.json(id, path, query, "", nil)
}

func (c *call) post(id string, body any, path ...string) (any, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.json(id, path, nil, "application/json", data)
}

func (c *call) upload(id, filename string, data []byte, path ...string) (any, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": filename}))
	part, err := form.CreatePart(header)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	return c.json(id, path, nil, form.FormDataContentType(), body.Bytes())
}

func (c *call) has(name string) bool { _, ok := c.args[name]; return ok }

func (c *call) str(name string) string { value, _ := c.args[name].(string); return value }

func (c *call) flag(name string) bool { value, _ := c.args[name].(bool); return value }

func (c *call) int(name string, fallback int) int {
	if n, ok := c.args[name].(json.Number); ok {
		if value, err := n.Int64(); err == nil {
			return int(value)
		}
	}
	return fallback
}

// pick copies the named arguments that were given.
func (c *call) pick(names ...string) map[string]any {
	out := map[string]any{}
	for _, name := range names {
		if value, ok := c.args[name]; ok {
			out[name] = value
		}
	}
	return out
}

// allow rejects arguments that would otherwise be ignored in this mode.
func (c *call) allow(mode string, names ...string) error {
	for name := range c.args {
		if !slices.Contains(names, name) {
			return badInput("%s does not apply when %s.", name, mode)
		}
	}
	return nil
}

func (c *call) need(mode string, names ...string) error {
	for _, name := range names {
		if !c.has(name) {
			return badInput("%s is required when %s.", name, mode)
		}
	}
	return nil
}

// only is need and allow together, for modes with exact arguments.
func (c *call) only(mode string, required, optional []string) error {
	if err := c.need(mode, required...); err != nil {
		return err
	}
	return c.allow(mode, slices.Concat(required, optional)...)
}

func (c *call) query(names ...string) url.Values {
	out := url.Values{}
	for _, name := range names {
		switch value := c.args[name].(type) {
		case string:
			out.Set(name, value)
		case json.Number:
			out.Set(name, value.String())
		case bool:
			out.Set(name, strconv.FormatBool(value))
		case []any:
			for _, item := range value {
				if s, ok := item.(string); ok {
					out.Add(name, s)
				}
			}
		}
	}
	return out
}

func markdown(source string, page bool) (api.RichText, error) {
	body, err := richtext.FromMarkdown(source, page)
	if err != nil {
		return nil, badInput("The Markdown cannot be saved: %s.", err)
	}
	return body, nil
}

// issue resolves a key such as APP-12 to the ID that most routes need.
func (c *call) issue(name string) (string, error) {
	value := c.str(name)
	key, number, isKey := strings.Cut(value, "-")
	if !isKey || strings.Contains(number, "-") {
		return value, nil
	}
	found, err := c.get("getIssue", nil, key, number)
	if err != nil {
		return "", err
	}
	id, ok := stringAt(found, "id")
	if !ok {
		return "", errors.New("issue without an ID")
	}
	return id, nil
}

func stringAt(value any, name string) (string, bool) {
	object, _ := value.(map[string]any)
	out, ok := object[name].(string)
	return out, ok
}

// step is one write of a tool that saves in several places.
type step struct {
	operation string
	run       func() (any, error)
}

// steps stops at the first failure and records what was left out. Each write
// is saved on its own, so earlier ones remain and their results are returned
// with the error.
func (c *call) steps(steps ...step) (map[string]any, error) {
	out := map[string]any{}
	for i, s := range steps {
		value, err := s.run()
		if err != nil {
			for _, left := range steps[i+1:] {
				c.result.NotRun = append(c.result.NotRun, left.operation)
			}
			return out, err
		}
		out[s.operation] = value
	}
	return out, nil
}

func decodeBase64(s string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, badInput("base64 must be standard base64 with padding.")
	}
	return data, nil
}
