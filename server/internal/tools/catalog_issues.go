package tools

import "strings"

var filterProps = props{
	"q":         text(200, "Literal text to find in the key, title, description, assignee or label."),
	"type":      list(1, 100, choice("", issueTypes...), "Issue types."),
	"priority":  list(1, 100, choice("", priorities...), "Priorities."),
	"status":    list(1, 100, text(36, ""), "Column IDs, or open or done."),
	"assignee":  list(1, 100, text(36, ""), "User IDs, or me or none."),
	"reporter":  list(1, 100, text(36, ""), "User IDs, or me."),
	"label":     list(1, 100, text(36, ""), "Label IDs, or none."),
	"release":   list(1, 100, text(36, ""), "Release IDs, or none."),
	"sprint":    list(1, 100, text(36, ""), "Sprint IDs, or active or none. Epics never match."),
	"flagged":   flag("Only flagged, or only unflagged, issues."),
	"sort":      choice("Default rank, the manual order.", "rank", "key", "title", "status", "priority", "assignee", "points", "dueDate", "updatedAt", "createdAt"),
	"direction": choice("Sort direction.", "asc", "desc"),
}

var filterNames = []string{"q", "type", "priority", "status", "assignee", "reporter", "label", "release", "sprint", "flagged", "sort", "direction"}

var issueFields = props{
	"changes": Schema{Type: "array", Min: 1, Max: 13, Description: "Fields to change. Use each field once.", Items: ptr(object(props{
		"field!":    choice("Field name.", "title", "type", "priority", "columnId", "assigneeId", "reporterId", "parentId", "startDate", "dueDate", "points", "releaseId", "flagged", "sprintId"),
		"expected!": Schema{Description: "Current value from get_issue, null if empty. The change is refused if it no longer matches."},
		"value!":    Schema{Description: "New value. null clears an optional field."},
	}))},
	"addLabelIds":    list(1, 100, id(""), "Labels to add. Others stay."),
	"removeLabelIds": list(1, 100, id(""), "Labels to remove."),
}

func ptr[T any](v T) *T { return &v }

var placement = props{
	"expectedPositionVersion!": version("positionVersion of the issue being moved."),
	"beforeId":                 id("Place it directly above this issue. Default: the end."),
	"beforePositionVersion":    version("positionVersion of the beforeId issue. Required with beforeId."),
}

const linkKinds = "How the first issue relates to the other one."

var linkKind = choice(linkKinds, "relates", "blocks", "blocked_by", "duplicates", "duplicated_by", "causes", "caused_by")

var issueTools = []Tool{
	{
		Name: "search", Title: "Search issues", Area: Issues, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Finds issues by literal text across every project this person can open, or in one project. It matches the key, title, description, assignee name and label. " +
			"An exact key comes first, then the most recently updated. Returns short references only. Use it when you know some words or a key. " +
			"To filter by status, assignee, sprint or dates, or to list everything matching, use query_issues. For pages use list_docs. There is no paging, so narrow the text if you get as many results as the limit. Any role.",
		Input: object(props{
			"q":       text(200, "Text to find. No wildcards or operators."),
			"project": describe(projectArg, "Search only this project."),
			"type":    list(1, 5, choice("", issueTypes...), "Only these issue types."),
			"ids":     list(1, 50, id(""), "Look up these issue IDs instead. Requires project."),
			"limit":   number(1, 50, "Most results to return. Default 20."),
		}),
		Operations: []string{"searchIssues"},
		run: func(c *call) (any, error) {
			if !c.has("q") && !c.has("ids") {
				return nil, badInput("Give q or ids.")
			}
			query := c.query("q", "project", "type", "limit")
			for _, issue := range c.query("ids")["ids"] {
				query.Add("id", issue)
			}
			return c.get("searchIssues", query)
		},
	},
	{
		Name: "query_issues", Title: "List and filter issues", Area: Issues, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Lists the issues of one project with filters, sorting and paging, plus totals for count, done and points. Use it for questions such as “what is still open for me” or “which bugs are in the active sprint”. " +
			"Filters combine with AND, and values inside one filter with OR. Rows have matches=false when an issue is shown only as the parent of a match. Read get_project first for the IDs of people, labels, releases, sprints and columns. " +
			"To look for words across projects use search. For columns and card order use get_board. For one issue's full description use get_issue. Set all to get every issue unfiltered in one answer, only for small projects. Any role with access to the project.",
		Input: object(merge(filterProps, props{
			"project!": projectArg,
			"group":    choice("Default parent, which pages by epic or parent tree.", "parent", "status", "priority", "assignee"),
			"page":     pageArg,
			"limit":    describe(limitArg, "Items per page. Default 50."),
			"all":      flag("Return every live issue without filters or pages."),
		})),
		Operations: []string{"getIssueView", "listIssues"},
		run: func(c *call) (any, error) {
			if c.flag("all") {
				if err := c.allow("all is true", "project", "all"); err != nil {
					return nil, err
				}
				return c.get("listIssues", nil, c.str("project"))
			}
			return c.get("getIssueView", c.query(append([]string{"group", "page", "limit"}, filterNames...)...), c.str("project"))
		},
	},
	{
		Name: "get_issue", Title: "Get an issue", Area: Issues, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns one issue: every field, its description as Markdown, its children, and the ID and versions (bodyVersion, positionVersion) needed to change it. Read it right before update_issue, move_issue or delete_issue. " +
			"Add links or watchers with include. For comments, history and logged time use get_issue_activity, and for files use list_attachments. If you only know some words of the title, use search first. Any role with access to the project.",
		Input: object(props{
			"issue!":   issueKey,
			"include":  list(1, 2, choice("", "links", "watchers"), "Also return linked issues and pages, or who watches it."),
			"linkPage": describe(pageArg, "Page of links, 50 at a time. Default 1."),
		}),
		Operations: []string{"getIssue", "getLinks", "getWatchers"},
		run: func(c *call) (any, error) {
			key, number, _ := strings.Cut(c.str("issue"), "-")
			issue, err := c.get("getIssue", nil, key, number)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"issue": issue}
			id, _ := stringAt(issue, "id")
			for _, extra := range c.query("include")["include"] {
				operation, query := "getWatchers", c.query()
				if extra == "links" {
					operation = "getLinks"
					if c.has("linkPage") {
						query.Set("page", c.query("linkPage").Get("linkPage"))
					}
				}
				if out[extra], err = c.get(operation, query, id); err != nil {
					return nil, err
				}
			}
			return out, nil
		},
	},
	{
		Name: "get_issue_activity", Title: "Get comments, history or time", Area: Issues, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns one page of an issue's activity. comments lists threads, with reply counts and the version needed to edit or delete each. replies lists the replies to one comment, oldest first. " +
			"history lists who changed what, when, and whether it came from the app, MCP or the assistant. worklogs lists logged time with the total and the estimate. " +
			"For the issue's current fields and description use get_issue. For comments on a page use get_doc. Any role with access to the project.",
		Input: object(props{
			"kind!":     choice("What to return.", "comments", "replies", "history", "worklogs"),
			"issue":     issueArg,
			"commentId": id("The comment whose replies to list. Only for replies."),
			"around":    id("Return the page containing this comment. Only for comments and replies."),
			"direction": choice("Order by time. Only for comments and history.", "asc", "desc"),
			"page":      pageArg,
			"limit":     describe(limitArg, "Items per page. Default 50."),
		}),
		Operations: []string{"getIssue", "getComments", "getReplies", "getHistory", "getWorklogs"},
		run: func(c *call) (any, error) {
			kind := c.str("kind")
			mode := "kind is " + kind
			if kind == "replies" {
				if err := c.only(mode, []string{"kind", "commentId"}, []string{"around", "page", "limit"}); err != nil {
					return nil, err
				}
				return c.get("getReplies", c.query("around", "page", "limit"), c.str("commentId"))
			}
			operation, optional := "getWorklogs", []string{"page", "limit"}
			switch kind {
			case "comments":
				operation, optional = "getComments", append(optional, "direction", "around")
			case "history":
				operation, optional = "getHistory", append(optional, "direction")
			}
			if err := c.only(mode, []string{"kind", "issue"}, optional); err != nil {
				return nil, err
			}
			id, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.get(operation, c.query(optional...), id)
		},
	},
	{
		Name: "get_issue_development", Title: "Get issue development", Area: Issues, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns the development activity linked to one issue: whether GitHub is connected, a suggested branch name, the repositories where a branch can be created, linked branches, and linked pull requests with their checks. " +
			"Open pull requests come first, then the newest. For the issue itself use get_issue. Read-only; creating a branch on GitHub is not offered to a model. Any role with access to the project.",
		Input:      object(props{"issue!": issueArg}),
		Operations: []string{"getIssueDevelopment", "getIssue"},
		run: func(c *call) (any, error) {
			id, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.get("getIssueDevelopment", nil, id)
		},
	},
	{
		Name: "create_issue", Title: "Create or copy an issue", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Creates one issue, or copies an existing one with duplicateOf. Read get_project first for column and other IDs, and use search to check that the issue does not exist already. " +
			"New issues default to type task, priority medium, and you as reporter. Only a story, task or bug can be in a sprint. Its parent, if any, must be an epic. A subtask always needs a story, task or bug as parent. " +
			"You start watching the issue. The assignee and anyone mentioned are notified. Files can only be placed in the description after the issue exists, with upload_attachment and then update_issue. " +
			"A copy gets “(copy)” in its title and keeps fields and labels but not children, comments or a completed sprint. If estimateMinutes fails to save, the issue still exists. Undo with delete_issue. " +
			"To change an existing issue use update_issue. For many issues from a file use preview_csv_import. Requires the Member role.",
		Input: object(props{
			"duplicateOf":     describe(issueArg, "Copy this issue. Give no other argument."),
			"project":         projectArg,
			"title":           name(255, "Short summary."),
			"columnId":        id("Starting column."),
			"type":            choice("Default task.", issueTypes...),
			"priority":        choice("Default medium.", priorities...),
			"description":     text(200_000, markdownIs+"Headings start at ##. No tables. At most 20,000 characters of text."),
			"assigneeId":      null(id("User ID. Leave out for unassigned.")),
			"reporterId":      id("User ID. Default: you."),
			"parentId":        null(id("Parent issue ID.")),
			"sprintId":        null(id("Planned or active sprint. Leave out for the backlog.")),
			"releaseId":       null(id("Release ID.")),
			"labelIds":        list(0, 100, id(""), "Label IDs."),
			"points":          null(number(0, 1_000_000, "Whole story points.")),
			"startDate":       null(date("Start date.")),
			"dueDate":         null(date("Due date, on or after the start date.")),
			"flagged":         flag("Mark as needing attention."),
			"estimateMinutes": number(0, 5_256_000, "Original time estimate in minutes."),
		}),
		Operations: []string{"createIssue", "setEstimate", "duplicateIssue", "getIssue"},
		run:        createIssue,
	},
	{
		Name: "update_issue", Title: "Edit an issue", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Changes one issue's fields, labels, description or time estimate. Call get_issue first and send the current value of each field as expected, so that someone else's edit is never overwritten. " +
			"description replaces the whole text: start from the Markdown you read, keep every {{…}} reference and still-json block, and send bodyVersion as expectedBodyVersion. " +
			"Watchers are notified, as are a new assignee and newly mentioned people. History records every change, but there is no undo button: save the old values to reverse it. " +
			"Fields and labels, description, and estimate are up to three separate saves in that order. If a later one fails, the earlier ones stay and the result says so. " +
			"To put a card at a certain position or into a sprint in order use move_issue. For the same edit on several issues use bulk_update_issues. To add a comment use save_comment. Requires the Member role.",
		Input: object(merge(issueFields, props{
			"issue!":                  issueArg,
			"description":             text(200_000, markdownIs+"Headings start at ##. No tables. At most 20,000 characters of text. Empty clears it."),
			"expectedBodyVersion":     version("bodyVersion from get_issue. Required with description."),
			"estimateMinutes":         null(number(0, 5_256_000, "Original estimate in minutes. null clears it.")),
			"expectedEstimateMinutes": null(number(0, 5_256_000, "Current estimate from get_issue_activity (worklogs), null if none. Required with estimateMinutes.")),
		})),
		Operations: []string{"editIssue", "saveBody", "setEstimate", "getIssue"},
		run:        updateIssue,
	},
	{
		Name: "move_issue", Title: "Move an issue", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Moves one story, task or bug to a place on the board (to=column) or into a sprint or the backlog (to=sprint). Use it when order matters. " +
			"Moving to a done column completes the issue, and moving it out reopens it. Changing sprint does not change the column. Moving work in or out of the active sprint shows as a scope change in the burndown. Watchers are notified. Reverse it by moving the issue back. " +
			"Read get_board or get_issue first for positionVersion. To change other fields use update_issue. For several issues use bulk_update_issues. To move a whole column use save_column. Requires the Member role.",
		Input: object(merge(placement, props{
			"issue!":               issueArg,
			"to!":                  choice("Kind of destination.", "column", "sprint"),
			"columnId":             id("Destination column. Required for column."),
			"boardId":              id("Board on which you chose the position. Only for column."),
			"expectedBoardVersion": version("version of that board. Required with boardId."),
			"lane": describe(object(props{
				"field!":    choice("Field that forms the board's rows.", "assigneeId", "parentId"),
				"expected!": null(id("Current value.")),
				"value!":    null(id("New value.")),
			}), "Also change the board row. Requires boardId."),
			"sprintId":         null(id("Destination sprint, planned or active. null is the backlog. Required for sprint.")),
			"expectedSprintId": null(id("Current sprintId of the issue. Required for sprint.")),
		})),
		Operations: []string{"moveIssue", "planIssue", "getIssue"},
		run: func(c *call) (any, error) {
			operation := "moveIssue"
			required, optional := []string{"columnId"}, []string{"boardId", "expectedBoardVersion", "lane"}
			if c.str("to") == "sprint" {
				operation, required, optional = "planIssue", []string{"sprintId", "expectedSprintId"}, nil
			}
			position := []string{"expectedPositionVersion", "beforeId", "beforePositionVersion"}
			if err := c.only("to is "+c.str("to"), append([]string{"issue", "to"}, required...), append(optional, position...)); err != nil {
				return nil, err
			}
			if c.has("beforeId") != c.has("beforePositionVersion") {
				return nil, badInput("Give beforeId and beforePositionVersion together.")
			}
			id, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.post(operation, c.pick(append(append(required, optional...), position...)...), id)
		},
	},
	{
		Name: "restore_issues", Title: "Restore deleted issues", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Undoes one deletion, bringing back every issue that delete_issue or bulk_update_issues removed together. It needs the batchId those tools returned. There is no way to list past deletions here, so without a batchId ask the user to restore from the app if the undo message is still open. " +
			"It works once per deletion. A deleted parent must be restored first. Issues do not return to a sprint that has since been completed. Watchers are notified. Requires the Member role.",
		Input:      object(props{"batchId!": id("batchId returned by the deletion.")}),
		Operations: []string{"restoreBatch"},
		run:        func(c *call) (any, error) { return c.post("restoreBatch", empty, c.str("batchId")) },
	},
	{
		Name: "manage_labels_releases", Title: "Create a label or release", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Adds a new label or release to a project's list so that issues can use it. Check get_project first: names must be unique within the project. Nobody is notified. " +
			"A label can be deleted later with delete_label while nothing uses it. A release cannot be renamed or deleted, so confirm its name. " +
			"To put a label or release on an issue use update_issue. Requires the Member role.",
		Input: object(props{
			"project!": projectArg,
			"kind!":    choice("What to create.", "label", "release"),
			"name!":    name(100, "Name. A label allows 60 characters, a release 100."),
			"color":    describe(color, "Label color as #RRGGBB. Default #465BC9. Not for releases."),
		}),
		Operations: []string{"createLabel", "createRelease"},
		run: func(c *call) (any, error) {
			if c.str("kind") == "release" {
				if err := c.allow("kind is release", "project", "kind", "name"); err != nil {
					return nil, err
				}
				return c.post("createRelease", c.pick("name"), c.str("project"))
			}
			return c.post("createLabel", c.pick("name", "color"), c.str("project"))
		},
	},
	{
		Name: "link_issues", Title: "Link issues or a page", Area: Issues, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Connects an issue to another issue in the same project, connects it to a page, or changes the kind of an existing link. " +
			"Watchers of the issues are notified of a new link, and so is the page's creator. Changing the kind only appears in history and can be reversed. " +
			"Read get_issue with include links first, both to avoid a duplicate and to get linkId and the current kind. Remove a link with unlink_issues. " +
			"To make an issue a child of another use update_issue with parentId. Requires the Member role.",
		Input: object(props{
			"action!":  choice("What to do.", "link_issue", "change_kind", "link_doc"),
			"issue!":   issueArg,
			"target":   describe(issueArg, "The other issue, as key or ID. Required for link_issue."),
			"kind":     linkKind,
			"linkId":   id("Required for change_kind."),
			"expected": describe(linkKind, "Current kind as seen from issue. Required for change_kind."),
			"docId":    describe(docArg, "Page to link. Required for link_doc."),
		}),
		Operations: []string{"linkIssue", "editLink", "linkDoc", "getIssue"},
		run: func(c *call) (any, error) {
			action := c.str("action")
			required := map[string][]string{"link_issue": {"target", "kind"}, "change_kind": {"linkId", "expected", "kind"}, "link_doc": {"docId"}}[action]
			if err := c.only("action is "+action, append([]string{"action", "issue"}, required...), nil); err != nil {
				return nil, err
			}
			issue, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			switch action {
			case "link_issue":
				target, err := c.issue("target")
				if err != nil {
					return nil, err
				}
				return c.post("linkIssue", map[string]any{"targetId": target, "kind": c.str("kind")}, issue)
			case "change_kind":
				return c.post("editLink", map[string]any{"issueId": issue, "expected": c.str("expected"), "kind": c.str("kind")}, c.str("linkId"))
			}
			return c.post("linkDoc", map[string]any{"docId": c.str("docId"), "linked": true}, issue)
		},
	},
	{
		Name: "bulk_update_issues", Title: "Edit or delete many issues", Area: Issues, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Edits or deletes 1–200 issues of one project in a single all-or-nothing save: if one item is out of date or invalid, nothing changes. List the exact issues to the user before calling it. " +
			"For edits, read the issues first and send each field's current value as expected. Watchers and new assignees of every issue are notified, so a large edit sends many notifications. There is no undo for edits. " +
			"Deleting also deletes every child issue, notifies nobody, and returns a batchId that restore_issues can use. For one issue use update_issue or delete_issue. Requires the Member role.",
		Input: object(props{
			"project!": projectArg,
			"action!":  choice("What to do with every item.", "edit", "delete"),
			"items!": Schema{Type: "array", Min: 1, Max: 200, Description: "The issues. For delete, give only id.",
				Items: ptr(object(merge(issueFields, props{"id!": id("Issue ID.")})))},
		}),
		Operations: []string{"bulkIssues"},
		run: func(c *call) (any, error) {
			given, _ := c.args["items"].([]any)
			items := make([]any, len(given))
			for i, value := range given {
				item, _ := value.(map[string]any)
				edit := map[string]any{}
				for key, value := range item {
					if key != "id" {
						edit[key] = value
					}
				}
				if (c.str("action") == "edit") != (len(edit) > 0) {
					return nil, badInput("items[%d] needs changes for edit, and only an id for delete.", i)
				}
				items[i] = map[string]any{"id": item["id"]}
				if len(edit) > 0 {
					items[i] = map[string]any{"id": item["id"], "edit": edit}
				}
			}
			return c.post("bulkIssues", map[string]any{"action": c.str("action"), "items": items}, c.str("project"))
		},
	},
	{
		Name: "unlink_issues", Title: "Remove a link", Area: Issues, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Removes the link between two issues, or between an issue and a page. The issues and the page themselves stay. Watchers are notified, and so is the page's creator. " +
			"There is no undo, but link_issues can create the link again. A page that mentions the issue in its text stays connected until that text is edited. " +
			"Read get_issue with include links first for the linkId. To change only the kind of link use link_issues. Requires the Member role.",
		Input: object(props{
			"linkId": id("Issue link to remove."),
			"issue":  describe(issueArg, "With docId: the issue to disconnect from the page."),
			"docId":  describe(docArg, "With issue: the page to disconnect."),
		}),
		Operations: []string{"unlinkIssue", "linkDoc", "getIssue"},
		run: func(c *call) (any, error) {
			if c.has("linkId") {
				if err := c.allow("linkId is given", "linkId"); err != nil {
					return nil, err
				}
				return c.post("unlinkIssue", empty, c.str("linkId"))
			}
			if err := c.need("linkId is not given", "issue", "docId"); err != nil {
				return nil, err
			}
			issue, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.post("linkDoc", map[string]any{"docId": c.str("docId"), "linked": false}, issue)
		},
	},
	{
		Name: "delete_label", Title: "Delete a label", Area: Issues, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Permanently deletes a label from a project. It is refused while any issue, including a deleted one, or any board still uses the label. Nobody is notified and it cannot be undone. " +
			"Call get_project first for the label ID and confirm the name with the user. To take a label off one issue use update_issue with removeLabelIds. Requires the Member role.",
		Input:      object(props{"project!": projectArg, "labelId!": id("Label ID.")}),
		Operations: []string{"deleteLabel"},
		run:        func(c *call) (any, error) { return c.post("deleteLabel", empty, c.str("project"), c.str("labelId")) },
	},
	{
		Name: "delete_issue", Title: "Delete an issue", Area: Issues, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Deletes one issue together with all its children and their children. Call get_issue first and tell the user the key, title and descendantCount. Nobody is notified. " +
			"The result has a batchId: keep it, because restore_issues needs it to undo the deletion. To mark work as finished use move_issue or update_issue instead, and for several issues use bulk_update_issues. Requires the Member role.",
		Input:      object(props{"issueId!": id("Issue ID from get_issue, not the key.")}),
		Operations: []string{"deleteIssue"},
		run:        func(c *call) (any, error) { return c.post("deleteIssue", empty, c.str("issueId")) },
	},
}

func createIssue(c *call) (any, error) {
	if c.has("duplicateOf") {
		if err := c.allow("duplicateOf is given", "duplicateOf"); err != nil {
			return nil, err
		}
		source, err := c.issue("duplicateOf")
		if err != nil {
			return nil, err
		}
		return c.post("duplicateIssue", empty, source)
	}
	if err := c.need("duplicateOf is not given", "project", "title", "columnId"); err != nil {
		return nil, err
	}
	fields := c.pick("title", "columnId", "type", "priority", "assigneeId", "reporterId", "parentId", "sprintId", "releaseId", "labelIds", "points", "startDate", "dueDate", "flagged")
	if _, ok := fields["assigneeId"]; !ok {
		fields["assigneeId"] = nil
	}
	if c.has("description") {
		body, err := markdown(c.str("description"), false)
		if err != nil {
			return nil, err
		}
		fields["body"] = body
	}
	var id string
	steps := []step{{"createIssue", func() (any, error) {
		issue, err := c.post("createIssue", fields, c.str("project"))
		id, _ = stringAt(issue, "id")
		return issue, err
	}}}
	if c.has("estimateMinutes") {
		steps = append(steps, step{"setEstimate", func() (any, error) {
			return c.post("setEstimate", map[string]any{"expected": nil, "minutes": c.args["estimateMinutes"]}, id)
		}})
	}
	out, err := c.steps(steps...)
	return out["createIssue"], err
}

func updateIssue(c *call) (any, error) {
	var steps []step
	var id string
	fields := c.pick("changes", "addLabelIds", "removeLabelIds")
	if len(fields) > 0 {
		steps = append(steps, step{"editIssue", func() (any, error) { return c.post("editIssue", fields, id) }})
	}
	if c.has("description") != c.has("expectedBodyVersion") {
		return nil, badInput("Give description and expectedBodyVersion together.")
	}
	if c.has("description") {
		body, err := markdown(c.str("description"), false)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step{"saveBody", func() (any, error) {
			return c.post("saveBody", map[string]any{"body": body, "expectedBodyVersion": c.args["expectedBodyVersion"]}, id)
		}})
	}
	if c.has("estimateMinutes") != c.has("expectedEstimateMinutes") {
		return nil, badInput("Give estimateMinutes and expectedEstimateMinutes together.")
	}
	if c.has("estimateMinutes") {
		steps = append(steps, step{"setEstimate", func() (any, error) {
			return c.post("setEstimate", map[string]any{"expected": c.args["expectedEstimateMinutes"], "minutes": c.args["estimateMinutes"]}, id)
		}})
	}
	if len(steps) == 0 {
		return nil, badInput("Give at least one field, label, description or estimate to change.")
	}
	var err error
	if id, err = c.issue("issue"); err != nil {
		return nil, err
	}
	out, err := c.steps(steps...)
	result := map[string]any{"saved": c.result.Completed}
	for _, operation := range []string{"editIssue", "saveBody"} {
		if issue, ok := out[operation]; ok {
			result["issue"] = issue
		}
	}
	if _, ok := out["setEstimate"]; ok {
		result["estimateMinutes"] = c.args["estimateMinutes"]
	}
	return result, err
}
