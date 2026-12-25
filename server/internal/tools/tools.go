// Package tools describes what a model may do in Still, and runs it.
//
// The registry is data: MCP and the in-app assistant list the same tools, with
// the same schemas and warnings. The executor sends every call through the
// existing API handlers, which keep deciding what the caller is allowed to do.
package tools

import "slices"

// Area groups tools so that a client can load only what a conversation needs.
type Area string

const (
	Context        Area = "context"
	Issues         Area = "issues"
	Boards         Area = "boards"
	Sprints        Area = "sprints"
	Docs           Area = "docs"
	Collaboration  Area = "collaboration"
	Files          Area = "files"
	Administration Area = "administration"
)

// Areas lists every area in display order, with a line for choosing one.
var Areas = []struct {
	Area        Area
	Title, When string
}{
	{Context, "Context and projects", "Who is asking, which projects they see, and project setup."},
	{Issues, "Issues", "Find, read, create, edit, move, link and delete issues."},
	{Boards, "Boards", "Read a board, and set up boards and workflow columns."},
	{Sprints, "Sprints and reports", "Plan, start and complete sprints. Read burndown and timeline."},
	{Docs, "Docs", "Find, read, write and delete pages."},
	{Collaboration, "Collaboration and Inbox", "Comments, reactions, watching, time and notifications."},
	{Files, "Files and CSV", "Attachments, CSV import and export."},
	{Administration, "Administration", "People, roles, access and workspace settings."},
}

// Scope is what a credential must grant before a tool is visible or runs.
type Scope string

const (
	ScopeRead  Scope = "read"
	ScopeWrite Scope = "write"
	ScopeAdmin Scope = "admin"
)

// Risk decides how a change is confirmed. It never replaces a permission.
type Risk string

const (
	RiskRead  Risk = "read"  // Changes nothing.
	RiskWrite Risk = "write" // Needs approval.
	RiskHigh  Risk = "high"  // Confirmed one by one: destructive, broad or hard to undo.
)

// Tool is one entry of the registry. Treat it as read-only.
type Tool struct {
	Name        string
	Title       string
	Area        Area
	Core        bool // Always loaded, whatever the conversation is about.
	Scope       Scope
	Risk        Risk
	Role        string // Lowest workspace role that can use it: viewer, member or admin.
	Description string
	Input       Schema
	Operations  []string // Every API operation it may call.

	run func(*call) (any, error)
}

// Admin tools are hidden from everyone else.
func (t Tool) Admin() bool { return t.Role == "admin" }

// Writes reports whether the tool can change anything, and so needs a key.
func (t Tool) Writes() bool { return t.Risk != RiskRead }

func (t Tool) granted(scopes []Scope) bool {
	return slices.Contains(scopes, t.Scope) && (!t.Admin() || !t.Writes() || slices.Contains(scopes, ScopeWrite))
}

var registry = slices.Concat(contextTools, issueTools, boardTools, sprintTools, docTools, collaborationTools, fileTools, adminTools)

// All returns the whole registry in a stable order.
func All() []Tool { return slices.Clone(registry) }

func Find(name string) (Tool, bool) {
	i := slices.IndexFunc(registry, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return Tool{}, false
	}
	return registry[i], true
}

// Visible returns the tools to offer a caller with this role and these scopes.
// An admin tool needs the Admin role and the admin scope, and one that writes
// needs the write scope too. This only shapes the list: the executor checks
// scopes again, and the API checks the caller's current role and projects.
func Visible(role string, scopes ...Scope) []Tool {
	rank := map[string]int{"viewer": 1, "member": 2, "admin": 3}
	return slices.DeleteFunc(All(), func(t Tool) bool {
		return rank[role] < rank[t.Role] || !t.granted(scopes)
	})
}

// operation is one API route, spelled as in api/openapi.yaml.
type operation struct{ method, path string }

// Preview and export requests are POSTs that change nothing and take no key.
func (o operation) writes(id string) bool {
	return o.method != "GET" && id != "previewCsv" && id != "previewCsvExport" && id != "exportCsv"
}
