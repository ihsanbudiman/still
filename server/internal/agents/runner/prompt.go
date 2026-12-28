package runner

import (
	"fmt"
	"strings"

	"still/internal/agents"
)

// The rules come first and last. They help an honest run. What the machine can
// reach is what limits a ticket that tries to misuse the agent.
func prompt(j *agents.Job) []byte {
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
	section("Additional instructions for this run", j.Settings.Prompt)

	where, result, workflows, summary := "Change the files in this directory. Everything you change goes into a draft pull request that a person reviews.",
		"", "", "what you changed and how you checked it"
	if several {
		where = "Change files only inside the repositories' directories. Files next to them are lost."
		result = "\n- Still opens one draft pull request for each repository that has changes, and a person reviews each of them. Leave the other repositories as they are."
		workflows = " in any repository"
		summary = "which repositories you changed, what you changed there and how you checked it"
	}
	b.WriteString("# How to finish\n\n- " + where + result + `
- You have no access to GitHub. Do not push, and do not change files in .github/workflows or .github/actions` + workflows + `.
- Nobody can answer questions while you work. If something is unclear, choose the smallest reasonable change and say what you assumed.
- Run the project's tests when you can. Leave out build output, dependencies and temporary files.
- End with a short summary of ` + summary + `.
`)
	return []byte(b.String())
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
