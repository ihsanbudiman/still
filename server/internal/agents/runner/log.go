package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"

	"still/internal/agents"
	"still/internal/github"
)

// The server's log must help with a failed session without giving away what the
// session worked on. It names sessions, machines and error codes. It never
// contains upstream messages, keys, ticket text or the agent's own words.

const (
	repeatLog   = 10 * time.Minute
	stderrBytes = 4096
	stderrText  = 1000
)

func (w *Worker) log(j *agents.Job, format string, args ...any) {
	log.Printf("agent session=%s attempt=%d machine=%s: %s", j.SessionID, j.Attempt, name(j.MachineID), fmt.Sprintf(format, args...))
}

// logOnce is for what is tried again and again: the same line comes back only
// after a while.
func (w *Worker) logOnce(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	w.mu.Lock()
	last, seen := w.logged[line]
	repeat := seen && time.Since(last) < repeatLog
	if !repeat {
		if len(w.logged) >= 1000 {
			clear(w.logged)
		}
		w.logged[line] = time.Now()
	}
	w.mu.Unlock()
	if !repeat {
		log.Print(line)
	}
}

var (
	codePattern = regexp.MustCompile(`^[a-z_]{1,40}$`)
	namePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,100}$`)
)

// name lets only an identifier through, so an answer cannot write its own lines.
func name(s string) string {
	if s == "" {
		return "-"
	}
	if !namePattern.MatchString(s) {
		return "(invalid)"
	}
	return s
}

// describe names an error without upstream text.
func describe(err error) string {
	var known failure
	var command commandError
	var box *Error
	var hub *github.Error
	var sql *pgconn.PgError
	switch {
	case errors.As(err, &known):
		// What the agent said may follow on later lines.
		line, _, _ := strings.Cut(string(known), "\n")
		return clip(line, 200)
	case errors.As(err, &command):
		return command.Error()
	case errors.As(err, &box):
		return fmt.Sprintf("%s code=%s status=%d request=%s operation=%s", label(box.Provider), why(box), box.Status, name(box.RequestID), name(box.OperationID))
	case errors.As(err, &hub):
		return "GitHub code=" + name(hub.Code)
	case errors.As(err, &sql):
		return "database SQLSTATE=" + name(sql.Code)
	}
	for _, plain := range []error{ErrLost, errClaim, agents.ErrNotActive, agents.ErrNoConnection, agents.ErrKeyUnavailable, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, plain) {
			return plain.Error()
		}
	}
	return fmt.Sprintf("%T", err)
}

// why is the short reason that administrators see when a machine stays.
func why(err error) string {
	var box *Error
	var known failure
	switch {
	case errors.As(err, &box) && codePattern.MatchString(box.Code):
		return box.Code
	case errors.As(err, &known):
		return "no usable connection"
	}
	return "no answer"
}

// logStderr shows the end of the tool's error output while its machine still
// exists. It is best effort and must not change how the session ends.
func (w *Worker) logStderr(ctx context.Context, j *agents.Job, m machine) {
	text, err := m.run(ctx, "stderr", stderrScript, 20*time.Second, map[string]string{"TAIL_LIMIT": strconv.Itoa(stderrBytes)})
	if err != nil {
		w.log(j, "the error output could not be read: %s", describe(err))
		return
	}
	size, encoded, _ := strings.Cut(text, "\n")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(raw) > stderrBytes {
		return
	}
	total, _ := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	if tail := safeTail(string(raw), total > int64(len(raw)), privateText(j)...); tail != "" {
		w.log(j, "error output ends with %q", tail)
	}
}

var secretPatterns = []struct {
	pattern *regexp.Regexp
	with    string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [^-\n]*PRIVATE KEY.*?(-----END [^-\n]*-----|$)`), "[hidden]"},
	// A private key of which only the end is there.
	{regexp.MustCompile(`(?s)^.*-----END [^-\n]*PRIVATE KEY-----`), "[hidden]"},
	{regexp.MustCompile(`(?m)^[A-Za-z0-9+/=]{40,}$`), "[hidden]"},
	// The rest of a line after something that names a secret.
	{regexp.MustCompile(`(?im)([\w-]*(?:key|token|secret|passw|passphrase|authorization|cookie|credential)[\w-]*["']?\s*[:=]\s*)\S.*$`), "${1}[hidden]"},
	{regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+\S+`), "${1} [hidden]"},
	{regexp.MustCompile(`://[^/\s@]+@`), "://[hidden]@"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_.-]+`), "[hidden]"},
	{keyPattern, "[hidden]"},
	// Anything else that is long and has no spaces or slashes.
	{regexp.MustCompile(`[A-Za-z0-9+_=-]{32,}`), "[hidden]"},
}

// privateText is what a session was told. It stays out of the log.
func privateText(j *agents.Job) []string {
	out := []string{j.Title, j.Description, j.Settings.Instructions, j.Settings.ProjectInstructions, j.Settings.Prompt}
	for _, source := range j.Sources {
		out = append(out, source.Notes)
	}
	for _, d := range j.LinkedDocs {
		out = append(out, d.Title, d.Text)
	}
	for _, b := range j.Blockers {
		out = append(out, b.Title)
	}
	for _, p := range j.ProjectIssues {
		out = append(out, p.Title)
	}
	return out
}

// safeTail prepares the end of a program's error output for the log. cut means
// that more came before it. private is text that must not appear.
func safeTail(text string, cut bool, private ...string) string {
	text = strings.ToValidUTF8(text, "�")
	if cut {
		// The first line may start inside a secret, where no pattern finds it.
		_, text, _ = strings.Cut(text, "\n")
	}
	for _, s := range secretPatterns {
		text = s.pattern.ReplaceAllString(text, s.with)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	hidden := phrases(private)
	for i, line := range lines {
		if repeats(line, hidden) {
			lines[i] = "[ticket text]"
		}
	}
	runes := []rune(strings.TrimSpace(strings.Join(lines, "\n")))
	if len(runes) > stderrText {
		return "…" + string(runes[len(runes)-stderrText+1:])
	}
	return string(runes)
}

// phraseWords is how many words in a row count as a quotation.
const phraseWords = 4

func words(line string) []string {
	return strings.FieldsFunc(strings.ToLower(line), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// phrases lists every run of four words, and shorter lines as a whole. A single
// word is no quotation.
func phrases(texts []string) map[string]bool {
	out := map[string]bool{}
	for _, text := range texts {
		for line := range strings.Lines(text) {
			w := words(line)
			if len(w) > 1 && len(w) < phraseWords {
				out[strings.Join(w, " ")] = true
			}
		}
		w := words(text)
		for i := 0; i+phraseWords <= len(w); i++ {
			out[strings.Join(w[i:i+phraseWords], " ")] = true
		}
	}
	return out
}

func repeats(line string, hidden map[string]bool) bool {
	w := words(line)
	for size := 2; size <= phraseWords; size++ {
		for i := 0; i+size <= len(w); i++ {
			if hidden[strings.Join(w[i:i+size], " ")] {
				return true
			}
		}
	}
	return false
}
