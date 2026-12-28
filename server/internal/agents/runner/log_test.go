package runner

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"still/internal/agents"
	"still/internal/github"
	"still/internal/instabox"
)

// logged collects what the package logs, for tests that run side by side.
var logged logBuffer

type logBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

// about returns the log lines that mention id.
func (b *logBuffer) about(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out strings.Builder
	for line := range strings.Lines(b.data.String()) {
		if strings.Contains(line, id) {
			out.WriteString(line)
		}
	}
	return out.String()
}

func TestErrorOutputIsRedacted(t *testing.T) {
	const secret = "s3cr3tvalue"
	for _, line := range []string{
		"ANTHROPIC_API_KEY=" + secret,
		"Authorization: Bearer " + secret + " " + secret,
		`{"apiKey": "` + secret + `", "x": 1}`,
		"password: " + secret,
		"--header 'x-api-key: " + secret + "'",
		"sent bearer " + secret,
		"cloning https://user:" + secret + "@example.test/x.git",
		"GET https://example.test/?access_token=" + secret,
		"sk-ant-api03-" + secret, "ghp_" + secret + "0000", "ibsec_" + secret + "_KEY", "ibk_" + secret,
		"still_agt_" + secret + "0000", "still_pat_" + secret + "0000",
		"eyJhbGciOiJIUzI1NiJ9." + secret + "." + secret,
		"value " + secret + strings.Repeat("Z9", 20),
		"-----BEGIN RSA PRIVATE KEY-----\n" + secret + "\nabc/def\n-----END RSA PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\n" + secret,
		secret + "/tail\n-----END PRIVATE KEY-----",
	} {
		got := safeTail("before\n"+line+"\n", false)
		if strings.Contains(got, secret) || !strings.Contains(got, "[hidden]") {
			t.Errorf("%q became %q", line, got)
		}
	}
	plain := "Error: connect ECONNREFUSED 127.0.0.1:443\n    at run (/data/home/agent/x/node_modules/tool/lib/cli.js:10:5)"
	if got := safeTail(plain, false); got != plain {
		t.Errorf("useful text was changed: %q", got)
	}
}

func TestErrorOutputIsBounded(t *testing.T) {
	if got := safeTail(strings.Repeat("word ", 5000)+"\nlast line", false); len([]rune(got)) != stderrText || !strings.HasSuffix(got, "last line") {
		t.Fatalf("%d %q", len([]rune(got)), got[max(0, len(got)-20):])
	}
	// A cut can fall inside a secret, so the first line goes.
	if got := safeTail("cr3tvalue\nnext\xff", true); got != "next�" {
		t.Fatalf("%q", got)
	}
	if got := safeTail("one line that began earlier", true); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestErrorOutputDoesNotQuoteTheTicket(t *testing.T) {
	title, body := "Refund bug", "Customers of Acme lose money.\n\nSteps:\n1. Buy two shirts and return one"
	for line, hidden := range map[string]bool{
		"failed on: refund BUG!":                        true,
		"prompt was \"customers of acme lose money\"":   true,
		"… two shirts and return one …":                 true,
		"Error: bug in the parser":                      false,
		"Error: the tool could not reach its provider.": false,
	} {
		got := safeTail(line, false, title, body, "Always add a test.")
		if (got == "[ticket text]") != hidden || !hidden && got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

func TestPromptCarriesTheInstructionsForThisRun(t *testing.T) {
	j := &agents.Job{IssueKey: "WR-1", Title: "Refund bug", Settings: agents.Settings{Instructions: "Always add a test."}}
	if got := string(prompt(j)); strings.Contains(got, "Additional instructions") {
		t.Fatal(got)
	}
	j.Settings.Prompt = "  Only touch the API.\n"
	parts := []string{"Always add a test.", "# Ticket WR-1: Refund bug", "# Additional instructions for this run\n\nOnly touch the API.\n\n", "# How to finish"}
	got, last := string(prompt(j)), -1
	for _, part := range parts {
		at := strings.Index(got, part)
		if at <= last {
			t.Fatalf("%q is missing or out of order in:\n%s", part, got)
		}
		last = at
	}
}

func TestLoggedErrorsAreSafe(t *testing.T) {
	for want, err := range map[string]error{
		"InstaBox code=missing_scope status=403 request=req_1 operation=-": fmt.Errorf("x: %w",
			instaBoxError(&instabox.Error{Status: 403, Code: "missing_scope", Message: "upstream", RequestID: "req_1"})),
		"InstaBox code=no answer status=500 request=(invalid) operation=-": instaBoxError(&instabox.Error{Status: 500, Code: "Bad\ncode", RequestID: "a\nb"}),
		"GitHub code=rejected":                         &github.Error{Code: "rejected"},
		"The agent finished without changing any.":     failure("The agent finished without changing any.\n\nI looked at the secret ticket."),
		"setup failed on the machine with exit code 2": commandError{"setup", 2, false},
		"*errors.errorString":                          errors.New("unknown detail"),
		"the machine is gone":                          ErrLost,
	} {
		if got := describe(err); got != want {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}
