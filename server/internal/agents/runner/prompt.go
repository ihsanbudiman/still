package runner

import (
	"fmt"
	"strings"

	"still/internal/agents"
)

// The rules come first and last. They help an honest run. What the machine can
// reach is what limits a ticket that tries to misuse the agent.
func prompt(j *agents.Job) []byte {
	return promptWithOptions(j, false)
}

func promptWithOptions(j *agents.Job, mcpEnabled bool) []byte {
	var b strings.Builder
	section := func(title, text string) {
		if text = strings.TrimSpace(text); text != "" {
			b.WriteString("# " + title + "\n\n" + text + "\n\n")
		}
	}
	several := len(j.Sources) > 1
	if several {
		b.WriteString("You are working alone on one ticket, in copies of the project's repositories below the current directory.\n\n")
	} else {
		b.WriteString("You are working alone on one ticket, in a copy of the repository in the current directory.\n\n")
	}
	section("Instructions from the administrator", j.Settings.Instructions)
	section("Project instructions", j.Settings.ProjectInstructions)
	section("Repositories", repositories(j.Sources))
	description := strings.TrimSpace(j.Description)
	if description == "" {
		description = "The ticket has no description."
	}
	section("Ticket "+j.IssueKey+": "+j.Title, description)
	if feedback := strings.TrimSpace(j.ReviewFeedback); feedback != "" {
		section("Review feedback to address", "Your previous pull request was reviewed and changes were requested. Address every issue below on this branch, verify with tests, and summarize what you fixed:\n\n"+feedback)
	}
	section("Linked documents", linkedDocuments(j.LinkedDocs))
	section("Upstream dependencies", dependencies(j.Blockers))
	section("Other issues in this project", projectIssues(j.ProjectIssues, j.MoreProjectIssues, mcpEnabled))
	section("Additional instructions for this run", j.Settings.Prompt)
	hasPrereqCheck := strings.TrimSpace(j.ReviewFeedback) == "" && (len(j.ProjectIssues) > 0 || mcpEnabled)
	if hasPrereqCheck {
		section("Prerequisite check (do this first)", prerequisiteCheck(j, mcpEnabled))
	}

	where, result, workflows, summary := "Change the files in this directory. Everything you change goes into a draft pull request that a person reviews.",
		"", "", "what you changed and how you checked it"
	if several {
		where = "Change files only inside the repositories' directories. Files next to them are lost."
		result = "\n- Still opens one draft pull request for each repository that has changes, and a person reviews each of them. Leave the other repositories as they are."
		workflows = " in any repository"
		summary = "which repositories you changed, what you changed there and how you checked it"
	}
	unclearRule := "Nobody can answer questions while you work. If something is unclear, choose the smallest reasonable change and say what you assumed."
	if hasPrereqCheck {
		unclearRule = "Nobody can answer questions while you work. If a direct prerequisite ticket is missing from the repository, follow `# Prerequisite check (do this first)` above and stop with `BLOCKED:`. Otherwise, if a minor detail is unclear, choose the smallest reasonable change and say what you assumed."
	}
	b.WriteString("# How to finish\n\n- " + where + result + `
- You have no access to GitHub. Do not push, and do not change files in .github/workflows or .github/actions` + workflows + `.
- ` + unclearRule + `
- Run the project's tests when you can. Leave out build output, dependencies and temporary files.
- End with a short summary of ` + summary + ".\n")

	if branchInfo := branchInstructions(j.Sources); branchInfo != "" {
		b.WriteString(branchInfo)
	}
	if mcpEnabled {
		b.WriteString("- You are connected to the `still` MCP server: you can read project context (`get_context`, `get_project`, `query_issues`, `get_issue`, `get_issue_activity`, `get_issue_development`, `search`, `list_docs`, `get_doc`, `list_attachments`, `read_attachment`) and write only to this ticket (`" + j.IssueKey + "` via `update_issue` and `save_comment`). Still handles GitHub pushes and draft pull requests automatically.\n")
	}
	return []byte(b.String())
}

func branchInstructions(sources []agents.Source) string {
	var b strings.Builder
	var continued []agents.Source
	var fresh []agents.Source
	for _, s := range sources {
		if s.Branch == "" {
			continue
		}
		if s.Continued {
			continued = append(continued, s)
		} else {
			fresh = append(fresh, s)
		}
	}
	if len(continued) > 0 {
		if len(continued) == 1 {
			s := continued[0]
			fmt.Fprintf(&b, "- You are continuing previous work on branch `%s` for %s (targeting `%s`). Review the `## Agent handoff` section in the ticket description and continue from where the previous session left off without redoing finished work.\n", s.Branch, s.FullName, s.Base)
		} else {
			var parts []string
			for _, s := range continued {
				parts = append(parts, fmt.Sprintf("%s -> `%s`", s.FullName, s.Branch))
			}
			fmt.Fprintf(&b, "- You are continuing previous work on existing branches (%s). Review the `## Agent handoff` section in the ticket description and continue from where the previous session left off without redoing finished work.\n", strings.Join(parts, ", "))
		}
	}
	if len(fresh) > 0 {
		if len(fresh) == 1 {
			s := fresh[0]
			fmt.Fprintf(&b, "- Still will publish your changes on branch `%s` for %s (targeting `%s`).\n", s.Branch, s.FullName, s.Base)
		} else {
			var parts []string
			for _, s := range fresh {
				parts = append(parts, fmt.Sprintf("%s -> `%s`", s.FullName, s.Branch))
			}
			fmt.Fprintf(&b, "- Still will publish your changes on branches (%s).\n", strings.Join(parts, ", "))
		}
	}
	for _, s := range sources {
		if s.StackedOnKey != "" && !s.Continued {
			fmt.Fprintf(&b, "- Your copy of %s starts from the branch `%s` of %s, which is not merged yet. That work is already there: build on it, and do not redo or undo it. Your pull request goes on top of it.\n", s.FullName, s.Base, s.StackedOnKey)
		}
		if len(s.MultipleUnmergedBlockers) > 0 {
			fmt.Fprintf(&b, "- WARNING: several tickets that block this one have unmerged work in %s: %s. Your copy starts from `%s` and contains none of it. Do not rebuild that work. Do what is possible without it, and name in your summary what still depends on it.\n", s.FullName, strings.Join(s.MultipleUnmergedBlockers, ", "), s.Base)
		}
	}
	return b.String()
}

func linkedDocuments(docs []agents.LinkedDoc) string {
	if len(docs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("These pages are linked to the ticket. They give the context, such as the requirements it is a part of. Do only what the ticket asks for.\n\n")
	for _, d := range docs {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", d.Title, d.Text)
	}
	return b.String()
}

func dependencies(blockers []agents.BlockerContext) string {
	if len(blockers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("This ticket builds on these tickets:\n\n")
	for _, blocker := range blockers {
		fmt.Fprintf(&b, "- %s: %s (%s)", blocker.Key, blocker.Title, blocker.Column)
		for _, r := range blocker.Branches {
			fmt.Fprintf(&b, "\n  - %s branch `%s`, pull request %s", r.FullName, r.Branch, r.PullURL)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func projectIssues(issues []agents.SiblingIssue, more, mcpEnabled bool) string {
	if len(issues) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Other tickets in the same project and their current board status (even if not formally linked as blockers):\n\n")
	for _, item := range issues {
		title := strings.TrimSpace(item.Title)
		if runes := []rune(title); len(runes) > 120 {
			title = strings.TrimSpace(string(runes[:119])) + "…"
		}
		fmt.Fprintf(&b, "- %s: %s [%s]\n", item.Key, title, item.Column)
	}
	if more && mcpEnabled {
		b.WriteString("\nMore issues exist in this project; use `still` MCP (`query_issues`, `get_issue`) to inspect others if needed.\n")
	}
	return b.String()
}

func prerequisiteCheck(j *agents.Job, mcpEnabled bool) string {
	var b strings.Builder
	b.WriteString("Before modifying any files, verify whether this ticket can be implemented right now:\n")
	b.WriteString("1. Inspect the repository to see what schema, APIs, services, and UI actually exist today.\n")
	b.WriteString("2. Review `# Upstream dependencies`, `# Other issues in this project`, and any linked documents — even when no formal blocker link is attached.\n")
	if mcpEnabled {
		b.WriteString("3. Use the `still` MCP server (`query_issues`, `get_issue`, `get_issue_activity`, `list_docs`, `get_doc`) to inspect any earlier or related unfinished tickets and project docs that this ticket may depend on.\n")
	}
	b.WriteString(`
- If an earlier unfinished ticket (not in Done, or whose work is missing from the repository) is a direct prerequisite — meaning this ticket directly extends, modifies, or depends on schema, models, endpoints, or UI that the prerequisite ticket introduces and those foundations do not exist in the repository yet:
  - Stop before writing code. Do NOT modify repository files, do NOT implement the prerequisite ticket's scope inside this ticket, and do NOT stub or mock around missing prerequisites.
  - End your final response with a standalone line in this exact format:
    BLOCKED: <concise reason naming the prerequisite ticket key(s), e.g. "HH-5 must be finished first">
    followed by a short explanation of what is missing and which ticket(s) should be completed before continuing.
  - Still automatically posts your blocked explanation as a comment on ` + j.IssueKey + ` based on your ` + "`BLOCKED:`" + ` line — you do not need to call ` + "`save_comment`" + ` separately.
- Only report ` + "`BLOCKED:`" + ` for genuine missing prerequisites that this ticket directly depends on. Do NOT block merely because unrelated or later tickets on the board are still open, or for minor details you can decide reasonably on your own.`)
	return b.String()
}

// repositories says what is where, and what the project uses it for.
func repositories(sources []agents.Source) string {
	if len(sources) == 0 {
		return ""
	}
	var b strings.Builder
	if len(sources) == 1 {
		s := sources[0]
		fmt.Fprintf(&b, "The current directory is %s, branch %s.", s.FullName, s.Base)
		if s.Notes != "" {
			b.WriteString(" What it is for: " + s.Notes)
		}
		return b.String()
	}
	b.WriteString("The current directory is not a repository itself. Each repository of the project has its own directory in it:\n\n")
	for _, s := range sources {
		fmt.Fprintf(&b, "- ./%s is %s, branch %s.", s.Dir, s.FullName, s.Base)
		if s.Notes != "" {
			b.WriteString(" What it is for: " + s.Notes)
		}
		b.WriteString("\n")
	}
	b.WriteString("\nYou may read all of them for context. Change only the ones that the ticket needs. Run Git commands and tests inside a repository's directory, and follow the instructions for agents that it contains, such as AGENTS.md or CLAUDE.md.")
	return b.String()
}

func reviewPrompt(j *agents.Job, mcpEnabled bool, diffPaths map[string]string) []byte {
	var b strings.Builder
	section := func(title, text string) {
		if text = strings.TrimSpace(text); text != "" {
			b.WriteString("# " + title + "\n\n" + text + "\n\n")
		}
	}
	several := len(j.Sources) > 1
	if several {
		b.WriteString("You are reviewing pull requests for one ticket, in copies of the project's repositories below the current directory checked out at the pull request branch(es).\n\n")
	} else {
		b.WriteString("You are reviewing a pull request for one ticket, in a copy of the repository in the current directory checked out at the pull request branch.\n\n")
	}
	section("Instructions from the administrator", j.Settings.Instructions)
	section("Project instructions", j.Settings.ProjectInstructions)
	section("Pull requests to review", reviewRepositories(j.Sources, diffPaths))
	description := strings.TrimSpace(j.Description)
	if description == "" {
		description = "The ticket has no description."
	}
	section("Ticket "+j.IssueKey+": "+j.Title, description)
	section("Linked documents", linkedDocuments(j.LinkedDocs))
	section("Worker summary", j.WorkerSummary)
	section("Additional instructions for this run", j.Settings.Prompt)

	b.WriteString(`# How to review

- You are a code reviewer, not an implementer. Do NOT modify repository files or try to push code.
- Inspect the unified diff file(s) listed above and read the surrounding files in the workspace.
- Run the project's tests, build, or linters when possible to verify the implementation actually works and passes.
- Verify the changes satisfy every requirement in the ticket and linked documents, and check for bugs, edge cases, regressions, security issues, and stray temporary files.
- Approve if the implementation is solid and meets the requirements (do not reject over trivial style nitpicks).
- Request changes if there are bugs, missing requirements, broken tests/builds, or blocking issues, and list the exact file paths and concrete fixes required so the worker agent can fix them immediately.
- End your final response with a verdict line on its own line, using ONE of these exact markers:
  VERDICT: APPROVE
  VERDICT: REQUEST_CHANGES
`)
	if mcpEnabled {
		b.WriteString("- You have read access to the `still` MCP server (`get_issue`, `get_issue_activity`, `list_docs`, `get_doc`, etc.). Still automatically posts your review comment and moves the ticket based on your VERDICT line.\n")
	}
	return []byte(b.String())
}

func reviewRepositories(sources []agents.Source, diffPaths map[string]string) string {
	if len(sources) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range sources {
		where := "Current directory"
		if len(sources) > 1 {
			where = "./" + s.Dir
		}
		if s.PullURL != "" {
			fmt.Fprintf(&b, "- %s is %s, PR branch `%s` targeting `%s` (%s).", where, s.FullName, s.Branch, s.Base, s.PullURL)
			if path := diffPaths[s.FullName]; path != "" {
				fmt.Fprintf(&b, " Unified diff: `%s`.", path)
			}
		} else {
			fmt.Fprintf(&b, "- %s is %s, base branch `%s` (no changes in this repository).", where, s.FullName, s.Base)
		}
		if s.Notes != "" {
			b.WriteString(" What it is for: " + s.Notes)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
