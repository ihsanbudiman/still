package tools

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

var memberArg = id("User ID: the id of the person in get_admin, view people.")
var memberVersion = version("version of the person, from get_admin, view people.")

var adminTools = []Tool{
	{
		Name: "get_admin", Title: "Get administration data", Area: Administration, Scope: ScopeAdmin, Risk: RiskRead, Role: "admin",
		Description: "Reads one part of the workspace's administration. people searches members, invitations and access requests with email, role and version. members is a short list of active people and their IDs. workspace is the name, timezone, week start and sign-in policy. " +
			"roles is what each role may do. projects lists the projects you can open with issue counts. activity is the log of administrative changes. operations is server health. " +
			"Read people before change_member_role, set_member_active or revoke_access, and workspace before update_workspace. It contains email addresses, so share only what the user asked for. " +
			"For one project's access use get_project_settings. For an issue's history use get_issue_activity. Requires the Admin role.",
		Input: object(props{
			"view!":    choice("What to read.", "people", "members", "workspace", "roles", "projects", "activity", "operations"),
			"q":        text(500, "Name or email to find. Only for people."),
			"state":    choice("Default all. Only for people.", "all", "active", "inactive", "invited", "requests", "resets"),
			"page":     describe(pageArg, "Page number. Default 1. Only for people."),
			"category": choice("Default all. Only for activity.", "all", "workspace", "people", "security", "project", "transfer"),
			"before":   text(200, "nextBefore from the previous answer. Only for activity."),
			"limit":    describe(limitArg, "Items per page. Default 25. Only for people and activity."),
		}),
		Operations: []string{"getPeople", "listMembers", "getWorkspaceSettings", "getRoleMatrix", "getAdminProjects", "getAuditLog", "getOperations"},
		run: func(c *call) (any, error) {
			view := c.str("view")
			var optional []string
			switch view {
			case "people":
				optional = []string{"q", "state", "page", "limit"}
			case "activity":
				optional = []string{"category", "before", "limit"}
			}
			if err := c.only("view is "+view, []string{"view"}, optional); err != nil {
				return nil, err
			}
			operation := map[string]string{
				"people": "getPeople", "members": "listMembers", "workspace": "getWorkspaceSettings", "roles": "getRoleMatrix",
				"projects": "getAdminProjects", "activity": "getAuditLog", "operations": "getOperations",
			}[view]
			return c.get(operation, c.query(optional...))
		},
	},
	{
		Name: "update_workspace", Title: "Update workspace settings", Area: Administration, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Replaces the workspace's name, timezone and first day of the week together, for everyone. Call get_admin with view workspace first and send all three, copying the ones that stay the same. " +
			"Nobody is notified. It is recorded in the activity log and can be reversed by saving the old values. It does not change the timezone of existing sprints: use save_sprint for a planned one. " +
			"The sign-in policy can only be changed in the app. For one project's settings use update_project_settings. Requires the Admin role.",
		Input: object(props{
			"name!":            name(100, "Workspace name."),
			"timezone!":        name(80, "IANA timezone such as Asia/Jakarta."),
			"weekStart!":       choice("First day of the week.", "monday", "sunday"),
			"expectedVersion!": version("version from get_admin, view workspace."),
		}),
		Operations: []string{"updateWorkspaceSettings"},
		run:        func(c *call) (any, error) { return c.post("updateWorkspaceSettings", c.args) },
	},
	{
		Name: "change_member_role", Title: "Change a person's role", Area: Administration, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Makes a person an admin, member or viewer. Viewers read, comment and react. Members also create and edit. Admins also manage projects, people and settings, and can give themselves access. " +
			"It signs the person out everywhere at once and cancels their open reset links. They are not notified. It is recorded in the activity log and can be reversed with another call. " +
			"The last admin, or the last admin of a private project, cannot lose the role. Read get_admin with view people first, and confirm the person and new role with the user. " +
			"To block someone completely use set_member_active. For access to one private project use set_project_access. Requires the Admin role.",
		Input:      object(props{"userId!": memberArg, "role!": choice("New role.", "admin", "member", "viewer"), "expectedVersion!": memberVersion}),
		Operations: []string{"updateMember", "getPeople"},
		run: func(c *call) (any, error) {
			person, err := c.person(c.str("userId"))
			if err != nil {
				return nil, err
			}
			return c.post("updateMember", map[string]any{"active": person["active"], "role": c.str("role"), "expectedVersion": c.args["expectedVersion"]}, c.str("userId"))
		},
	},
	{
		Name: "set_member_active", Title: "Deactivate or reactivate a person", Area: Administration, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Blocks a person from the whole workspace, or lets them back in with their previous role. Deactivating signs them out everywhere at once, cancels their open links and removes their access to every private project. " +
			"Reactivating does not give that private access back. Their issues, comments and history stay. They are not notified. It is recorded in the activity log and can be undone except for the private access. " +
			"It is refused while they lead a project (change the lead with update_project_settings first) and for the last admin. Read get_admin with view people first and confirm the person with the user. " +
			"To reduce what someone may do use change_member_role. To remove them from one project use set_project_access. Requires the Admin role.",
		Input:      object(props{"userId!": memberArg, "active!": flag("false blocks the person. true lets them back in."), "expectedVersion!": memberVersion}),
		Operations: []string{"updateMember", "getPeople"},
		run: func(c *call) (any, error) {
			person, err := c.person(c.str("userId"))
			if err != nil {
				return nil, err
			}
			return c.post("updateMember", map[string]any{"active": c.flag("active"), "role": person["role"], "expectedVersion": c.args["expectedVersion"]}, c.str("userId"))
		},
	},
	{
		Name: "revoke_access", Title: "Cancel an invitation or request", Area: Administration, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Cancels an unused invitation or password reset link so that it stops working, or removes a pending request to join or to reset a password. The person is not notified. It is recorded in the activity log. " +
			"It cannot be undone: an admin would have to create a new link in the app, and the person would have to ask again. " +
			"Read get_admin with view people and state invited, resets or requests first, and confirm the email with the user. This does not affect someone who already has an account: use set_member_active for that. Requires the Admin role.",
		Input: object(props{
			"kind!": choice("link for an invitation or reset link, request for a pending request.", "link", "request"),
			"id!":   id("id of the entry, from get_admin."),
		}),
		Operations: []string{"revokeHandoff", "dismissAccessRequest"},
		run: func(c *call) (any, error) {
			if c.str("kind") == "link" {
				return c.post("revokeHandoff", empty, c.str("id"))
			}
			return c.post("dismissAccessRequest", empty, c.str("id"))
		},
	},
}

// person reads the half of a membership that a tool must leave alone. The API
// saves role and active together, and checks expectedVersion under its lock.
func (c *call) person(userID string) (map[string]any, error) {
	for page := 1; ; page++ {
		found, err := c.get("getPeople", url.Values{"page": {strconv.Itoa(page)}, "limit": {"100"}})
		if err != nil {
			return nil, err
		}
		people, _ := found.(map[string]any)
		items, _ := people["items"].([]any)
		for _, item := range items {
			person, _ := item.(map[string]any)
			if id, _ := stringAt(person, "id"); person["kind"] == "member" && strings.EqualFold(id, userID) {
				return person, nil
			}
		}
		count, _ := people["pageCount"].(json.Number)
		if last, _ := count.Int64(); int64(page) >= last {
			return nil, &Error{Status: 404, Code: "not_found", Message: "No member has this ID."}
		}
	}
}
