package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
	"still/internal/richtext"
	"still/internal/store"
)

const (
	handoffHeading         = "## Agent handoff"
	handoffDescriptionCap  = 20000
	handoffSummaryMaxRunes = 4000
)

// HandoffBranch describes one repository's branch and optional PR from a session.
type HandoffBranch struct {
	Repository string
	Branch     string
	PullURL    string
	Pushed     bool
}

// HandoffInput carries the context needed for Still's runner-side handoff safety
// net when a session reaches its time or cost limit.
type HandoffInput struct {
	LimitReason       string
	LimitMessage      string
	BeforeBodyVersion int64
	Branches          []HandoffBranch
	AgentSummary      string
	ChangedFiles      map[string][]string
}

// IssueBodyVersion reads the current body_version of a live issue.
func (s *Service) IssueBodyVersion(ctx context.Context, projectID, issueID string) (int64, error) {
	var version int64
	err := s.pool.QueryRow(ctx, `SELECT body_version FROM issues WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL`,
		projectID, issueID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

// EnsureHandoffDescription ensures the ticket description contains the handoff
// details (branch names, PR URLs, what's done, what's left) after a limit hit
// without clobbering existing ticket text or an agent's own MCP update.
// Returns true if the description already has an agent update or was updated by
// this safety net.
func (s *Service) EnsureHandoffDescription(ctx context.Context, sessionID string, in HandoffInput) (bool, error) {
	var hasHandoff bool
	err := s.asAgent(ctx, sessionID, func(ctx context.Context, tx *change.Tx) (bool, error) {
		var issueID string
		err := tx.DB().QueryRow(ctx, `SELECT issue_id FROM agent_sessions WHERE project_id=$1 AND id=$2`,
			tx.ProjectID, sessionID).Scan(&issueID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issueID})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		var previous api.RichText
		if err := json.Unmarshal(before.Body, &previous); err != nil {
			return false, err
		}
		currentMD, err := richtext.ToMarkdown(previous)
		if err != nil {
			currentMD = before.Description
		}
		agentUpdated := in.BeforeBodyVersion > 0 && before.BodyVersion > in.BeforeBodyVersion
		required := requiredHandoffBranches(in.Branches)
		if agentUpdated {
			hasHandoff = true
			missing := missingBranches(currentMD, required)
			if len(missing) == 0 {
				return false, nil
			}
			// Preserve the agent's handoff verbatim and only append missing branch lines.
			addition := formatBranchAppendix(missing)
			newMD := appendWithinLimit(currentMD, addition, handoffDescriptionCap)
			if err := saveHandoffBody(ctx, tx, before, previous, newMD); err != nil {
				return false, err
			}
			return true, nil
		}

		block := buildHandoffBlock(in, true)
		newMD := upsertHandoffSection(currentMD, block)
		newMD = fitHandoffMarkdown(currentMD, block, in, newMD)
		if err := saveHandoffBody(ctx, tx, before, previous, newMD); err != nil {
			// Retry with a strictly plain-text-escaped summary so untrusted markdown
			// from the coding tool can never prevent the safety net from saving.
			fallbackBlock := buildHandoffBlock(in, false)
			fallbackMD := upsertHandoffSection(currentMD, fallbackBlock)
			fallbackMD = fitHandoffMarkdown(currentMD, fallbackBlock, in, fallbackMD)
			if err2 := saveHandoffBody(ctx, tx, before, previous, fallbackMD); err2 != nil {
				return false, err2
			}
		}
		hasHandoff = true
		return true, nil
	})
	return hasHandoff, err
}

func saveHandoffBody(ctx context.Context, tx *change.Tx, before store.Issue, previous api.RichText, markdown string) error {
	richBody, err := richtext.FromMarkdown(markdown, false)
	if err != nil {
		return err
	}
	content, err := collab.Validate(ctx, tx, richBody, handoffDescriptionCap, collab.Target{IssueID: before.ID, Previous: previous})
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(richBody)
	if err != nil {
		return err
	}
	after, err := tx.Q.UpdateBody(ctx, store.UpdateBodyParams{
		ProjectID:   tx.ProjectID,
		ID:          before.ID,
		Description: content.Text,
		Body:        encoded,
	})
	if err != nil {
		return err
	}
	if err := collab.BindImages(ctx, tx, content.Attachments(), collab.Binding{IssueID: before.ID}); err != nil {
		return err
	}
	return tx.Record(ctx, "api", "body", change.Transition{
		Before:   &before,
		After:    after,
		Mentions: collab.NewMentions(previous, content.Mentions),
	})
}

func requiredHandoffBranches(branches []HandoffBranch) []HandoffBranch {
	var pushed []HandoffBranch
	for _, b := range branches {
		if b.Branch != "" && b.Pushed {
			pushed = append(pushed, b)
		}
	}
	if len(pushed) > 0 {
		return pushed
	}
	var all []HandoffBranch
	for _, b := range branches {
		if b.Branch != "" {
			all = append(all, b)
		}
	}
	return all
}

func missingBranches(markdown string, branches []HandoffBranch) []HandoffBranch {
	var missing []HandoffBranch
	for _, b := range branches {
		if b.Branch != "" && !strings.Contains(markdown, b.Branch) {
			missing = append(missing, b)
		}
	}
	return missing
}

func formatBranchAppendix(branches []HandoffBranch) string {
	var b strings.Builder
	b.WriteString("### Branches\n")
	for _, br := range branches {
		writeBranchBullet(&b, br)
	}
	return strings.TrimSpace(b.String())
}

func writeBranchBullet(b *strings.Builder, br HandoffBranch) {
	if br.Repository != "" {
		fmt.Fprintf(b, "- %s: `%s`", br.Repository, br.Branch)
	} else {
		fmt.Fprintf(b, "- `%s`", br.Branch)
	}
	if br.PullURL != "" {
		fmt.Fprintf(b, " (%s)", br.PullURL)
	} else if !br.Pushed {
		b.WriteString(" (no file changes pushed)")
	}
	b.WriteByte('\n')
}

func buildHandoffBlock(in HandoffInput, allowSummaryMarkdown bool) string {
	var b strings.Builder
	b.WriteString(handoffHeading + "\n\n")
	if msg := strings.TrimSpace(in.LimitMessage); msg != "" {
		fmt.Fprintf(&b, "Session paused after hitting the %s.\n\n", msg)
	} else {
		b.WriteString("Session paused after hitting its execution limit.\n\n")
	}

	var branches []HandoffBranch
	for _, br := range in.Branches {
		if br.Branch != "" {
			branches = append(branches, br)
		}
	}
	if len(branches) > 0 {
		b.WriteString("### Branches\n")
		for _, br := range branches {
			writeBranchBullet(&b, br)
		}
		b.WriteByte('\n')
	}

	b.WriteString("### What's done\n")
	summary := sanitizeHandoffSummary(in.AgentSummary, allowSummaryMarkdown)
	fileSummary := formatChangedFiles(in.ChangedFiles)
	switch {
	case summary != "" && fileSummary != "":
		b.WriteString(summary + "\n\n" + fileSummary + "\n\n")
	case summary != "":
		b.WriteString(summary + "\n\n")
	case fileSummary != "":
		b.WriteString(fileSummary + "\n\n")
	default:
		b.WriteString("- No file changes were pushed in this session.\n\n")
	}

	b.WriteString("### What's left\n")
	if summary != "" && strings.Contains(strings.ToLower(summary), "what's left") {
		b.WriteString("- Continue from the remaining items listed above on the branch(es) listed in this handoff.\n")
	} else {
		b.WriteString("- Review the current progress on the branch(es) above, complete any remaining ticket requirements, and run tests.\n")
	}
	return strings.TrimSpace(b.String())
}

func formatChangedFiles(changed map[string][]string) string {
	if len(changed) == 0 {
		return ""
	}
	repos := make([]string, 0, len(changed))
	for repo := range changed {
		repos = append(repos, repo)
	}
	sort.Strings(repos)
	var b strings.Builder
	for _, repo := range repos {
		files := append([]string(nil), changed[repo]...)
		sort.Strings(files)
		if len(files) == 0 {
			continue
		}
		limit := min(len(files), 25)
		shown := make([]string, limit)
		for i := range limit {
			shown[i] = "`" + strings.ReplaceAll(files[i], "`", "'") + "`"
		}
		line := strings.Join(shown, ", ")
		if len(files) > limit {
			line += fmt.Sprintf(" (+%d more)", len(files)-limit)
		}
		if len(repos) == 1 {
			fmt.Fprintf(&b, "- Updated files: %s\n", line)
		} else {
			fmt.Fprintf(&b, "- %s updated files: %s\n", repo, line)
		}
	}
	return strings.TrimSpace(b.String())
}

func sanitizeHandoffSummary(raw string, allowMarkdown bool) string {
	raw = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(raw, ""), "\x00", ""))
	if raw == "" {
		return ""
	}
	if utf8.RuneCountInString(raw) > handoffSummaryMaxRunes {
		raw = strings.TrimSpace(string([]rune(raw)[:handoffSummaryMaxRunes-1])) + "…"
	}
	if !allowMarkdown {
		// Collapse to plain safe bullet lines without markdown metacharacters.
		var lines []string
		for line := range strings.Lines(raw) {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			lines = append(lines, "- "+escapeMarkdownText(line))
		}
		return strings.Join(lines, "\n")
	}
	// Issue descriptions disallow level-1 headings (# ) and tables.
	var out []string
	for line := range strings.Lines(raw) {
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, "# ") {
			trimmed = "### " + strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
		} else if strings.HasPrefix(trimmed, "## ") {
			// Avoid accidentally creating a sibling ## heading inside the handoff block.
			trimmed = "### " + strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
		}
		out = append(out, trimmed)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func escapeMarkdownText(s string) string {
	replacer := strings.NewReplacer(
		"\\", "\\\\",
		"`", "'",
		"*", "\\*",
		"_", "\\_",
		"[", "\\[",
		"]", "\\]",
		"<", "&lt;",
		">", "&gt;",
		"#", "\\#",
		"|", "\\|",
	)
	return replacer.Replace(s)
}

// upsertHandoffSection replaces an existing "## Agent handoff" section (up to
// the next level-2 heading or end of document) or appends it at the bottom.
func upsertHandoffSection(existingMD, handoffBlock string) string {
	existing := strings.TrimSpace(existingMD)
	handoffBlock = strings.TrimSpace(handoffBlock)
	if existing == "" {
		return handoffBlock
	}
	lines := strings.Split(existing, "\n")
	start := -1
	for i, line := range lines {
		if strings.EqualFold(strings.TrimSpace(line), handoffHeading) {
			start = i
			break
		}
	}
	if start < 0 {
		return existing + "\n\n" + handoffBlock
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "## ") && !strings.HasPrefix(trimmed, "###") {
			end = i
			break
		}
	}
	before := strings.TrimRight(strings.Join(lines[:start], "\n"), "\n ")
	after := strings.TrimLeft(strings.Join(lines[end:], "\n"), "\n ")
	parts := make([]string, 0, 3)
	if before != "" {
		parts = append(parts, before)
	}
	parts = append(parts, handoffBlock)
	if after != "" {
		parts = append(parts, after)
	}
	return strings.Join(parts, "\n\n")
}

func appendWithinLimit(existingMD, addition string, limit int) string {
	existing := strings.TrimSpace(existingMD)
	addition = strings.TrimSpace(addition)
	if existing == "" {
		return addition
	}
	combined := existing + "\n\n" + addition
	if utf8.RuneCountInString(combined) <= limit-200 {
		return combined
	}
	// Preserve as much existing content as possible while ensuring branch info fits.
	budget := limit - 250 - utf8.RuneCountInString(addition)
	if budget < 0 {
		return addition
	}
	runes := []rune(existing)
	if len(runes) > budget {
		existing = strings.TrimSpace(string(runes[:budget])) + "…"
	}
	return existing + "\n\n" + addition
}

func fitHandoffMarkdown(existingMD, block string, in HandoffInput, combined string) string {
	if utf8.RuneCountInString(combined) <= handoffDescriptionCap-200 {
		return combined
	}
	// Try without the long agent summary first so the existing ticket description
	// stays intact.
	compactIn := in
	compactIn.AgentSummary = ""
	compactBlock := buildHandoffBlock(compactIn, false)
	candidate := upsertHandoffSection(existingMD, compactBlock)
	if utf8.RuneCountInString(candidate) <= handoffDescriptionCap-200 {
		return candidate
	}
	return appendWithinLimit(existingMD, compactBlock, handoffDescriptionCap)
}

var (
	repoBranchPattern = regexp.MustCompile(`([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)\s*(?:->|:)\s*` + "`?" + `([A-Za-z0-9._/-]+)` + "`?")
	bareBranchPattern = regexp.MustCompile(`(?i)\bbranch(?:es)?\b[^A-Za-z0-9._/` + "`" + `-]{0,6}` + "`?" + `([A-Za-z0-9._/-]+)` + "`?")
	validBranchRef    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,254}$`)
)

// ParseHandoffBranches extracts candidate continuation branch names from the
// "## Agent handoff" section of a ticket description. Keys are lowercased
// "owner/repo" strings, plus "" when a single bare branch name is present.
func ParseHandoffBranches(markdown string) map[string]string {
	out := map[string]string{}
	section := extractHandoffSection(markdown)
	if section == "" {
		return out
	}
	for line := range strings.Lines(section) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		for _, match := range repoBranchPattern.FindAllStringSubmatch(trimmed, -1) {
			repo := strings.ToLower(strings.TrimSpace(match[1]))
			br := cleanCandidateBranch(match[2])
			if br != "" {
				out[repo] = br
			}
		}
		if len(out) == 0 {
			if match := bareBranchPattern.FindStringSubmatch(trimmed); len(match) == 2 {
				if br := cleanCandidateBranch(match[1]); br != "" {
					out[""] = br
				}
			}
		}
	}
	return out
}

func extractHandoffSection(markdown string) string {
	lines := strings.Split(strings.TrimSpace(markdown), "\n")
	start := -1
	for i, line := range lines {
		if strings.EqualFold(strings.TrimSpace(line), handoffHeading) {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "## ") && !strings.HasPrefix(trimmed, "###") {
			end = i
			break
		}
	}
	return strings.Join(lines[start+1:end], "\n")
}

func cleanCandidateBranch(raw string) string {
	s := strings.Trim(strings.TrimSpace(raw), "`.,;:()[]{}\"'")
	if !validBranchRef.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".lock") {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || lower == "none" || lower == "n/a" || lower == "branch" || lower == "branches" {
		return ""
	}
	return s
}
