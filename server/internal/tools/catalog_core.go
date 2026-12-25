package tools

import "maps"

const markdownIs = "Markdown. Reference people, issues and uploaded files as {{mention:ID}}, {{issue:ID}}, {{image:ID}} and {{file:ID}}. "

// Shared arguments.
var (
	projectArg = Schema{Type: "string", Pattern: "^" + keyPattern + "$", Description: "Project key such as APP, from get_context."}
	issueArg   = Schema{Type: "string", Pattern: "^(?:" + uuidPattern + "|" + keyPattern + "-[1-9][0-9]{0,9})$", Description: "Issue key such as APP-12, or issue ID."}
	issueKey   = Schema{Type: "string", Pattern: "^" + keyPattern + "-[1-9][0-9]{0,9}$", Description: "Issue key such as APP-12."}
	docArg     = id("Page ID, from list_docs.")
	pageArg    = number(1, 1_000_000, "Page number. Default 1.")
	limitArg   = number(1, 100, "Items per page.")
	revision   = version("The project revision you last read. The change is refused if the project has changed since.")
	workflow   = version("workflowVersion from get_project or get_board.")
	issueTypes = []string{"epic", "story", "task", "bug", "subtask"}
	priorities = []string{"lowest", "low", "medium", "high", "highest"}
	color      = Schema{Type: "string", Pattern: "^#[0-9a-fA-F]{6}$", Description: "Color as #RRGGBB."}
)

func describe(s Schema, description string) Schema {
	s.Description = description
	return s
}

func merge(all ...props) props {
	out := props{}
	for _, p := range all {
		maps.Copy(out, p)
	}
	return out
}

// empty is the body of a request that needs no input.
var empty = map[string]any{}

var contextTools = []Tool{
	{
		Name: "get_context", Title: "Get your context", Area: Context, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns the signed-in person (name, ID, role, permissions), the workspace and its timezone, every project they can open, and their unread Inbox count. " +
			"Call it first in a conversation, or to turn “me” or a project name into an ID or key. It lists only projects this person can see, so a missing project may still exist. " +
			"For one project's columns, people, labels and sprints use get_project. Any role.",
		Input:      object(nil),
		Operations: []string{"getMe", "listProjects", "getInboxCount"},
		run: func(c *call) (any, error) {
			me, err := c.get("getMe", nil)
			if err != nil {
				return nil, err
			}
			projects, err := c.get("listProjects", nil)
			if err != nil {
				return nil, err
			}
			inbox, err := c.get("getInboxCount", nil)
			if err != nil {
				return nil, err
			}
			return map[string]any{"me": me, "projects": projects, "inbox": inbox}, nil
		},
	},
	{
		Name: "get_project", Title: "Get a project's setup", Area: Context, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns the IDs and versions other tools need for one project: revision, columns, people with access, labels, releases, boards, sprints and workflowVersion. " +
			"Read it before creating, moving or planning issues, and again after a change is refused as out of date. Set summaryOnly for just name, lead, visibility and revision. " +
			"It does not return issues: use query_issues, get_board or search. For access grants use get_project_settings. Any role with access to the project.",
		Input:      object(props{"project!": projectArg, "summaryOnly": flag("Return only the project itself.")}),
		Operations: []string{"getProject", "getIssueOptions"},
		run: func(c *call) (any, error) {
			if c.flag("summaryOnly") {
				return c.get("getProject", nil, c.str("project"))
			}
			return c.get("getIssueOptions", nil, c.str("project"))
		},
	},
	{
		Name: "get_project_settings", Title: "Get project settings and access", Area: Context, Scope: ScopeAdmin, Risk: RiskRead, Role: "admin",
		Description: "Returns a project's name, color, lead, visibility and revision, and every active member with their role and whether they have an explicit access grant. " +
			"Read it before update_project_settings or set_project_access. For columns, labels and sprints use get_project instead. Requires the Admin role and access to the project: being an admin does not open private projects.",
		Input:      object(props{"project!": projectArg}),
		Operations: []string{"getProjectSettings"},
		run:        func(c *call) (any, error) { return c.get("getProjectSettings", nil, c.str("project")) },
	},
	{
		Name: "create_project", Title: "Create a project", Area: Context, Scope: ScopeAdmin, Risk: RiskWrite, Role: "admin",
		Description: "Creates a project with a default board and four columns, and gives you and the lead access. Nobody is notified. " +
			"The key becomes part of every issue key and can never be changed, and there is no tool to delete a project, so confirm the key, lead and visibility with the user first. " +
			"Find the lead's ID with get_admin (view members). To change an existing project use update_project_settings. Requires the Admin role.",
		Input: object(props{
			"key!":        Schema{Type: "string", Pattern: "^" + keyPattern + "$", Description: "2–10 letters or digits, starting with a letter. Permanent."},
			"name!":       name(100, "Project name."),
			"leadId!":     id("User ID of the project lead."),
			"visibility!": choice("workspace lets every member open it. private needs a grant for each person.", "workspace", "private"),
		}),
		Operations: []string{"createProject"},
		run: func(c *call) (any, error) {
			return c.post("createProject", c.args)
		},
	},
	{
		Name: "update_project_settings", Title: "Update project settings", Area: Context, Scope: ScopeAdmin, Risk: RiskWrite, Role: "admin",
		Description: "Replaces a project's name, color, lead and visibility together. Call get_project_settings first and send every field, copying the ones that should stay the same. " +
			"Changing visibility to private immediately hides the project from everyone without a grant (you and the lead get one). Changing it to workspace opens it to everyone. " +
			"The lead must already have access. Nobody is notified. It is recorded in the activity log and can be reversed by saving the old values. " +
			"To give or remove one person's access use set_project_access. Requires the Admin role.",
		Input: object(props{
			"project!":          projectArg,
			"name!":             name(100, "Project name."),
			"color!":            color,
			"leadId!":           id("User ID of a lead who already has access."),
			"visibility!":       choice("Who can open the project.", "workspace", "private"),
			"expectedRevision!": revision,
		}),
		Operations: []string{"updateProjectSettings"},
		run: func(c *call) (any, error) {
			return c.post("updateProjectSettings", c.pick("name", "color", "leadId", "visibility", "expectedRevision"), c.str("project"))
		},
	},
	{
		Name: "set_project_access", Title: "Give or remove project access", Area: Context, Scope: ScopeAdmin, Risk: RiskWrite, Role: "admin",
		Description: "Gives one active member explicit access to a project, or removes it. Grants only matter while a project is private: in a workspace-visible project everyone has access anyway. " +
			"Removing access takes effect at once and hides the project from that person. You cannot remove yourself or the lead from a private project. " +
			"The person is not notified. It is recorded in the activity log and can be reversed with another call. Call get_project_settings first for the person's ID and the revision. " +
			"To open a project to everyone use update_project_settings. To block someone from the whole workspace use set_member_active. Requires the Admin role.",
		Input: object(props{
			"project!":          projectArg,
			"userId!":           id("User ID of an active member."),
			"granted!":          flag("true gives access. false removes it."),
			"expectedRevision!": revision,
		}),
		Operations: []string{"setProjectGrant"},
		run: func(c *call) (any, error) {
			return c.post("setProjectGrant", c.pick("userId", "granted", "expectedRevision"), c.str("project"))
		},
	},
}
