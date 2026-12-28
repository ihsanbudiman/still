package runner

import (
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

func TestIsRateLimitMessage(t *testing.T) {
	yes := []string{
		`429: {"message":"Your subscription allows 1 request at a time on this key (background responses included). Retry when it finishes.","type":"rate_limit_error","param":null,"code":"concurrency_limit"}`,
		"HTTP 429 Too Many Requests",
		"529 overloaded_error: server busy",
		"rate limit exceeded, try again in 20 seconds",
		"concurrent request limit reached",
	}
	for _, msg := range yes {
		if !isRateLimitMessage(msg) {
			t.Errorf("expected rate limit match for %q", msg)
		}
	}
	no := []string{
		"",
		"401 Unauthorized: invalid_api_key",
		"429 insufficient_quota: check your billing details",
		"429: your credit balance is too low",
		"500 internal server error",
	}
	for _, msg := range no {
		if isRateLimitMessage(msg) {
			t.Errorf("unexpected rate limit match for %q", msg)
		}
	}
}

func TestParseRetryAfterHint(t *testing.T) {
	cases := map[string]time.Duration{
		"Retry-After: 30":               30 * time.Second,
		`{"retry_after": 45}`:           45 * time.Second,
		"Please try again in 2 minutes": 2 * time.Minute,
		"try again in 2 seconds":        5 * time.Second, // clamped min
		"retry-after: 999":              5 * time.Minute, // clamped max
		"no hint here":                  0,
	}
	for msg, want := range cases {
		if got := parseRetryAfterHint(msg); got != want {
			t.Errorf("%q: got %s, want %s", msg, got, want)
		}
	}
}

func TestPiRetriesOn429AndSucceedsOnSameMachine(t *testing.T) {
	script := `count_file="$STILL_DIR/pi-calls"
n=0
[ -f "$count_file" ] && n=$(cat "$count_file")
n=$((n + 1))
echo "$n" >"$count_file"
if [ "$n" -le 2 ]; then
  echo '{"type":"message_end","message":{"role":"assistant","content":[],"usage":{"input":0,"output":0,"cost":{"total":0}},"stopReason":"error","errorMessage":"429: {\"message\":\"Your subscription allows 1 request at a time on this key.\",\"type\":\"rate_limit_error\",\"code\":\"concurrency_limit\"}"}}'
  echo '{"type":"agent_settled","aborted":false}'
  exit 0
fi
` + piWorks + fix + piDone
	s := setupPi(t, script)
	id := s.delegate()
	s.start()

	s.reaches(id, api.AgentSessionDone)
	detail := s.session(id)
	if detail.Session.PullUrl == nil || *detail.Session.PullUrl == "" {
		t.Fatalf("expected pull request URL on completed session, got %+v", detail.Session)
	}
	if attempt := s.value(`SELECT attempt::text FROM agent_sessions WHERE id=$1`, id); attempt != "1" {
		t.Fatalf("expected warm retry on attempt 1, got attempt %s", attempt)
	}
	rateNotes, startNotes := 0, 0
	for _, a := range detail.Activities {
		if strings.Contains(a.Text, "HTTP 429") {
			rateNotes++
		}
		if strings.HasPrefix(a.Text, "Started a clean machine") {
			startNotes++
		}
	}
	if rateNotes != 1 || startNotes != 1 {
		t.Fatalf("expected 1 rate-limit note and 1 machine start, got rate=%d start=%d: %+v", rateNotes, startNotes, detail.Activities)
	}
}

func TestClaudeRetriesOn429AndExhaustsCleanly(t *testing.T) {
	always429 := `echo '{"type":"result","subtype":"error","is_error":true,"result":"429 rate_limit_error: Too Many Requests","total_cost_usd":0.01,"usage":{"input_tokens":10,"output_tokens":0}}'
`
	s := setup(t, always429)
	s.maxRateLimitRetries = 2
	id := s.delegate()
	s.start()

	s.reaches(id, api.AgentSessionFailed)
	last := s.last(id)
	if !strings.Contains(last.Text, "HTTP 429") {
		t.Fatalf("expected clear 429 failure message, got %q", last.Text)
	}
	if attempt := s.value(`SELECT attempt::text FROM agent_sessions WHERE id=$1`, id); attempt != "1" {
		t.Fatalf("expected warm retries on attempt 1, got attempt %s", attempt)
	}
}
