package llm

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxSSELineBytes  = 4 << 20
	maxResponseBytes = 16 << 20
	idleTimeout      = 90 * time.Second
)

func newHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// The API key must never reach another host through a redirect.
			return http.ErrUseLastResponse
		},
	}
}

type watchdog struct {
	mu       sync.Mutex
	timer    *time.Timer
	timedOut bool
	done     bool
	cancel   context.CancelFunc
}

func newWatchdog(cancel context.CancelFunc) *watchdog {
	w := &watchdog{cancel: cancel}
	w.timer = time.AfterFunc(idleTimeout, func() {
		w.mu.Lock()
		if w.done {
			w.mu.Unlock()
			return
		}
		w.timedOut = true
		w.mu.Unlock()
		w.cancel()
	})
	return w
}

func (w *watchdog) touch() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done {
		return
	}
	w.timer.Stop()
	w.timer.Reset(idleTimeout)
}

func (w *watchdog) close() {
	w.mu.Lock()
	if w.done {
		w.mu.Unlock()
		return
	}
	w.done = true
	w.timer.Stop()
	w.mu.Unlock()
	w.cancel()
}

func (w *watchdog) isTimedOut() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.timedOut
}

type activityReader struct {
	rc io.ReadCloser
	w  *watchdog
}

func (a *activityReader) Read(p []byte) (int, error) {
	n, err := a.rc.Read(p)
	if n > 0 {
		a.w.touch()
	}
	return n, err
}

func (a *activityReader) Close() error { return a.rc.Close() }

type sseStream struct {
	ctx    context.Context
	w      *watchdog
	resp   *http.Response
	body   *activityReader
	br     *bufio.Reader
	total  int64
	closed bool
}

func openStream(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, *sseStream, error) {
	rctx, cancel := context.WithCancel(ctx)
	req = req.WithContext(rctx)
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, newError(CodeUnavailable)
	}
	// The transport bounds the wait for headers. A slow model may use all of it.
	w := newWatchdog(cancel)
	body := &activityReader{rc: resp.Body, w: w}
	st := &sseStream{ctx: ctx, w: w, resp: resp, body: body, br: bufio.NewReaderSize(body, 32*1024)}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var detail string
		if resp.StatusCode == http.StatusBadRequest {
			b, _ := io.ReadAll(io.LimitReader(body, 64<<10))
			detail = string(b)
		}
		st.close()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if w.isTimedOut() {
			return nil, nil, newError(CodeUnavailable)
		}
		return nil, nil, mapHTTPStatus(resp.StatusCode, detail)
	}
	return resp, st, nil
}

func (s *sseStream) close() {
	if s.closed {
		return
	}
	s.closed = true
	s.w.close()
	_ = s.resp.Body.Close()
}

func (s *sseStream) mapReadError(err error) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	if s.w.isTimedOut() {
		return newError(CodeUnavailable)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return newError(CodeBadResponse)
	}
	return newError(CodeUnavailable)
}

func (s *sseStream) streamError(err error) error {
	if err == nil {
		return nil
	}
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	var le *Error
	if errors.As(err, &le) {
		return le
	}
	if errors.Is(err, io.EOF) {
		return newError(CodeBadResponse)
	}
	return s.mapReadError(err)
}

func (s *sseStream) readLine() (string, bool, error) {
	var buf []byte
	for {
		chunk, err := s.br.ReadSlice('\n')
		s.total += int64(len(chunk))
		if s.total > maxResponseBytes {
			return "", false, newError(CodeBadResponse)
		}
		if len(buf)+len(chunk) > maxSSELineBytes {
			return "", false, newError(CodeBadResponse)
		}
		buf = append(buf, chunk...)
		if err == nil {
			line := string(buf[:len(buf)-1])
			line = strings.TrimSuffix(line, "\r")
			return line, true, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) == 0 {
				return "", false, io.EOF
			}
			line := strings.TrimSuffix(string(buf), "\r")
			return line, true, nil
		}
		return "", false, s.mapReadError(err)
	}
}

type sseEvent struct {
	name string
	data string
}

func (s *sseStream) nextEvent() (sseEvent, error) {
	var ev sseEvent
	var dataLines []string
	have := false
	for {
		line, ok, err := s.readLine()
		if err != nil {
			return sseEvent{}, err
		}
		if !ok {
			return sseEvent{}, io.EOF
		}
		if line == "" {
			if !have {
				continue
			}
			ev.data = strings.Join(dataLines, "\n")
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			ev.name = value
			have = true
		case "data":
			dataLines = append(dataLines, value)
			have = true
		case "id", "retry":
		default:
		}
	}
}

func mapHTTPStatus(status int, detail string) *Error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return newError(CodeAuth)
	case status == http.StatusTooManyRequests:
		return newError(CodeRateLimited)
	case status >= 500:
		return newError(CodeUnavailable)
	case status == http.StatusBadRequest:
		if isContextLengthMessage(detail) {
			return newError(CodeContextTooLong)
		}
		return newError(CodeBadRequest)
	case status >= 400 && status < 500:
		return newError(CodeBadRequest)
	default:
		return newError(CodeBadResponse)
	}
}

func isContextLengthMessage(s string) bool {
	s = strings.ToLower(s)
	patterns := []string{
		"context length",
		"context_length",
		"context window",
		"context_window",
		"context limit",
		"context_limit",
		"maximum context",
		"max context",
		"exceeds context",
		"too many tokens",
		"prompt is too long",
		"prompt too long",
		"input is too long",
		"input too long",
		"reduce the length",
		"exceeds the maximum",
		"tokens in the messages",
	}
	for _, p := range patterns {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func mapWireError(kind, code, message string) *Error {
	combined := strings.ToLower(kind + " " + code)
	if isContextLengthMessage(message) || strings.Contains(combined, "context_length") ||
		strings.Contains(combined, "context length") || strings.Contains(combined, "context_window") {
		return newError(CodeContextTooLong)
	}
	switch {
	case strings.Contains(combined, "auth") || strings.Contains(combined, "permission") ||
		strings.Contains(combined, "api_key") || strings.Contains(combined, "api key"):
		return newError(CodeAuth)
	case strings.Contains(combined, "rate_limit") || strings.Contains(combined, "rate limit") ||
		strings.Contains(combined, "too_many_requests"):
		return newError(CodeRateLimited)
	case strings.Contains(combined, "overloaded") || strings.Contains(combined, "server_error") ||
		strings.Contains(combined, "api_error") || strings.Contains(combined, "timeout") ||
		strings.Contains(combined, "unavailable"):
		return newError(CodeUnavailable)
	case strings.Contains(combined, "invalid_request") || strings.Contains(combined, "invalid request") ||
		strings.Contains(combined, "bad_request") || strings.Contains(combined, "not_found") ||
		strings.Contains(combined, "not_found_error"):
		return newError(CodeBadRequest)
	default:
		return newError(CodeBadResponse)
	}
}

func mapStopReason(stop string, hasCalls bool) string {
	var mapped string
	switch stop {
	case "end_turn", "stop_sequence", "stop", "end", "":
		mapped = "end"
	case "tool_use", "tool_calls", "tools":
		mapped = "tools"
	case "max_tokens", "length":
		mapped = "length"
	case "refusal", "content_filter", "refused":
		mapped = "refused"
	default:
		mapped = "end"
	}
	if mapped == "end" && hasCalls {
		mapped = "tools"
	}
	return mapped
}
