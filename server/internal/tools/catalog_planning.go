package tools

var boardScope = describe(object(props{
	"kind!":      choice("Which cards the board shows. Give the one matching value below, or none for all.", "all", "type", "epic", "assignee", "label"),
	"type":       choice("For kind type.", "story", "task", "bug"),
	"epicId":     id("For kind epic."),
	"assigneeId": id("For kind assignee."),
	"labelId":    id("For kind label."),
}), "Cards to show.")

var sprintProps = props{
	"name":           name(100, "Sprint name, unique in the project."),
	"goal":           text(2000, "Sprint goal. Empty for none."),
	"startDate":      null(date("First day. Set both dates or neither.")),
	"endDate":        null(date("Last day.")),
	"timezone":       name(100, "IANA timezone such as Asia/Jakarta."),
	"nonWorkingDays": Schema{Type: "array", Max: 7, Items: ptr(number(1, 7, "")), Description: "Days off, 1 for Monday to 7 for Sunday. [6,7] is a normal weekend."},
}

var sprintNames = []string{"name", "goal", "startDate", "endDate", "timezone", "nonWorkingDays"}

func required(p props) props {
	out := props{}
	for name, s := range p {
		out[name+"!"] = s
	}
	return out
}

var sprintArg = id("Sprint ID, from get_project.")
var sprintVersion = version("version of the sprint, from get_project.")

var boardTools = []Tool{
	{
		Name: "get_board", Title: "Get a board", Area: Boards, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns one board: its columns with WIP limits, its cards in order with positionVersion, and its version and workflowVersion. It holds stories, tasks and bugs, never epics or subtasks. For a sprint board the app shows only the active sprint, but this returns cards from every sprint and the backlog, so check sprintId. " +
			"Read it before move_issue when position matters. Get board IDs from get_project, which also names each project's default board. The whole board is returned at once, so for a filtered or paged list use query_issues. Any role with access to the project.",
		Input:      object(props{"boardId!": id("Board ID.")}),
		Operations: []string{"getBoard"},
		run:        func(c *call) (any, error) { return c.get("getBoard", nil, c.str("boardId")) },
	},
	{
		Name: "get_column_impact", Title: "Check a column's impact", Area: Boards, Scope: ScopeAdmin, Risk: RiskRead, Role: "admin",
		Description: "Counts the live and deleted issues in a column, and returns the workflowVersion and project revision that delete_column and a category change in save_column need. It changes nothing. " +
			"Call it right before either of those and show the user the counts. To see the cards themselves use get_board. Requires the Admin role.",
		Input:      object(props{"project!": projectArg, "columnId!": id("Column ID.")}),
		Operations: []string{"getColumnImpact"},
		run:        func(c *call) (any, error) { return c.get("getColumnImpact", nil, c.str("project"), c.str("columnId")) },
	},
	{
		Name: "save_board", Title: "Create or edit a board", Area: Boards, Scope: ScopeAdmin, Risk: RiskWrite, Role: "admin",
		Description: "Creates a board, or replaces the name, kind and scope of an existing one when boardId is given. In the app a flow board shows all matching cards and a sprint board only the active sprint. The default board must keep scope all. " +
			"A board is only a view: this never changes issues or columns. Nobody is notified. It is recorded in the activity log, and you can save the old values to reverse it. Read get_project first for boards, their versions and scope IDs. " +
			"To add, rename or reorder columns use save_column. To remove a board use delete_board. Requires the Admin role.",
		Input: object(props{
			"project!":        projectArg,
			"boardId":         id("Board to change. Leave out to create one."),
			"name!":           name(100, "Board name, unique in the project."),
			"kind!":           choice("Board type.", "flow", "sprint"),
			"scope!":          boardScope,
			"expectedVersion": version("version of the board. Required with boardId."),
		}),
		Operations: []string{"createBoard", "updateBoard"},
		run: func(c *call) (any, error) {
			if c.has("boardId") != c.has("expectedVersion") {
				return nil, badInput("Give boardId and expectedVersion together to change a board, or neither to create one.")
			}
			fields := c.pick("name", "kind", "scope", "expectedVersion")
			if c.has("boardId") {
				return c.post("updateBoard", fields, c.str("project"), c.str("boardId"))
			}
			return c.post("createBoard", fields, c.str("project"))
		},
	},
	{
		Name: "save_column", Title: "Create, edit or reorder columns", Area: Boards, Scope: ScopeAdmin, Risk: RiskWrite, Role: "admin",
		Description: "Creates a column, renames or changes one, or sets the order of all columns. Columns are shared by every board in the project. Read get_project first and send its workflowVersion. " +
			"update replaces name, category and WIP limit together. Changing the category also completes or reopens every issue in the column, changes the active sprint's burndown and notifies their watchers, so call get_column_impact first and send its revision. " +
			"A project keeps at least one done and one not-done column. A rename or reorder notifies nobody. All of it is recorded in the activity log and can be reversed by saving the old values. To remove a column use delete_column. Requires the Admin role.",
		Input: object(props{
			"project!":                 projectArg,
			"action!":                  choice("What to do.", "create", "update", "reorder"),
			"columnId":                 id("Column to change. Required for update."),
			"name":                     name(30, "Column name, unique in the project. Required for create and update."),
			"category":                 choice("todo, active or done. Required for create and update.", "todo", "active", "done"),
			"wipLimit":                 null(number(1, 1_000_000, "Most cards it should hold, null for no limit. Required for create and update.")),
			"afterId":                  id("Column to place the new one after. Only for create. Default: after the last column of its category."),
			"columnIds":                list(1, 1000, id(""), "Every column ID exactly once, in the new order. Required for reorder."),
			"expectedWorkflowVersion!": workflow,
			"expectedProjectRevision":  version("projectRevision from get_column_impact. Required when the category changes."),
		}),
		Operations: []string{"createColumn", "updateColumn", "orderColumns"},
		run: func(c *call) (any, error) {
			action := c.str("action")
			fields := []string{"name", "category", "wipLimit"}
			base := []string{"project", "action", "expectedWorkflowVersion"}
			mode := "action is " + action
			switch action {
			case "create":
				if err := c.only(mode, append(base, fields...), []string{"afterId"}); err != nil {
					return nil, err
				}
				return c.post("createColumn", c.pick("name", "category", "wipLimit", "afterId", "expectedWorkflowVersion"), c.str("project"))
			case "update":
				if err := c.only(mode, append(append(base, "columnId"), fields...), []string{"expectedProjectRevision"}); err != nil {
					return nil, err
				}
				return c.post("updateColumn", c.pick("name", "category", "wipLimit", "expectedWorkflowVersion", "expectedProjectRevision"), c.str("project"), c.str("columnId"))
			}
			if err := c.only(mode, append(base, "columnIds"), nil); err != nil {
				return nil, err
			}
			return c.post("orderColumns", c.pick("columnIds", "expectedWorkflowVersion"), c.str("project"))
		},
	},
	{
		Name: "delete_board", Title: "Delete a board", Area: Boards, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Permanently deletes a board. Its issues and the project's columns stay. The default board cannot be deleted. Nobody is notified and it cannot be undone, but you can create the board again with save_board. " +
			"Call get_project first for the board's version and confirm its name with the user. To remove a column use delete_column. Requires the Admin role.",
		Input:      object(props{"project!": projectArg, "boardId!": id("Board ID."), "expectedVersion!": version("version of the board, from get_project.")}),
		Operations: []string{"deleteBoard"},
		run: func(c *call) (any, error) {
			return c.post("deleteBoard", c.pick("expectedVersion"), c.str("project"), c.str("boardId"))
		},
	},
	{
		Name: "delete_column", Title: "Delete a column", Area: Boards, Scope: ScopeAdmin, Risk: RiskHigh, Role: "admin",
		Description: "Permanently deletes a board column and moves its issues to another column, on every board of the project. Requires the Admin role. Call get_column_impact first and show the user the result. " +
			"destinationId is required if the column holds any issue, including deleted ones. Watchers of the moved issues are notified, and issues moving into or out of a done column are completed or reopened. " +
			"It cannot be undone: a new column would not get the issues back. The project must keep at least one done and one not-done column. To rename or reorder a column, use save_column. To remove a whole board, use delete_board.",
		Input: object(props{
			"project!":                 projectArg,
			"columnId!":                id("Column to delete."),
			"destinationId":            id("Column that receives its issues."),
			"expectedWorkflowVersion!": describe(workflow, "workflowVersion from get_column_impact."),
			"expectedProjectRevision!": version("projectRevision from get_column_impact."),
		}),
		Operations: []string{"deleteColumn"},
		run: func(c *call) (any, error) {
			return c.post("deleteColumn", c.pick("destinationId", "expectedWorkflowVersion", "expectedProjectRevision"), c.str("project"), c.str("columnId"))
		},
	},
}

var sprintTools = []Tool{
	{
		Name: "get_burndown", Title: "Get a sprint's burndown", Area: Sprints, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns one sprint's progress: starting scope, scope changes, completed and remaining work per day against the guideline, and the events behind them. Use it for “are we on track” or a sprint report. " +
			"state says whether there is data: planned and scheduled sprints have not begun, and untracked ones were imported without history. " +
			"Events come 100 at a time, so pass nextBefore as beforeSeq, or from, for the rest. Get the sprint ID from get_project. To list the issues in the sprint use query_issues. Any role with access to the project.",
		Input: object(props{
			"sprintId!": sprintArg,
			"unit":      choice("Measure in story points or number of issues. Default points.", "points", "issues"),
			"from":      date("Show days from this date."),
			"beforeSeq": version("Show events before this number."),
		}),
		Operations: []string{"getBurndown"},
		run: func(c *call) (any, error) {
			return c.get("getBurndown", c.query("unit", "from", "beforeSeq"), c.str("sprintId"))
		},
	},
	{
		Name: "get_timeline", Title: "Get the timeline", Area: Sprints, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns every epic, story, task and bug of a project with its start date, due date, parent and progress, plus all sprint dates. Use it for schedules, overlaps and overdue work across epics. Subtasks are left out. " +
			"It has no filters and returns the whole project. For a filtered list use query_issues. For progress within one sprint use get_burndown. Any role with access to the project.",
		Input:      object(props{"project!": projectArg}),
		Operations: []string{"getTimeline"},
		run:        func(c *call) (any, error) { return c.get("getTimeline", nil, c.str("project")) },
	},
	{
		Name: "save_sprint", Title: "Create or edit a sprint", Area: Sprints, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Creates a planned sprint, or replaces the details of an existing one when sprintId is given. It never starts a sprint: use start_sprint for that, and move_issue or bulk_update_issues to put issues in it. " +
			"When editing, read get_project first and send every field, copying the ones that stay the same. In an active sprint the timezone and days off are fixed, and the start date can only move while it is still in the future. A completed sprint cannot be changed. " +
			"Nobody is notified. Save the old values to reverse an edit. Requires the Member role.",
		Input: object(merge(required(sprintProps), props{
			"project!":        projectArg,
			"sprintId":        describe(sprintArg, "Sprint to change. Leave out to create one."),
			"expectedVersion": describe(sprintVersion, "version of the sprint, from get_project. Required with sprintId."),
		})),
		Operations: []string{"createSprint", "updateSprint"},
		run: func(c *call) (any, error) {
			if c.has("sprintId") != c.has("expectedVersion") {
				return nil, badInput("Give sprintId and expectedVersion together to change a sprint, or neither to create one.")
			}
			fields := c.pick(append([]string{"expectedVersion"}, sprintNames...)...)
			if c.has("sprintId") {
				return c.post("updateSprint", fields, c.str("project"), c.str("sprintId"))
			}
			return c.post("createSprint", fields, c.str("project"))
		},
	},
	{
		Name: "start_sprint", Title: "Start a sprint", Area: Sprints, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Starts a planned sprint and records its current issues as the committed scope for the burndown. This cannot be undone: a started sprint can only be completed. " +
			"It needs both dates, at least one story, task or bug in the sprint, and no other active sprint in the project. If the start date is in the future, the burndown begins then. Nobody is notified. " +
			"Read get_project first for the sprint, its version and the project revision, and show the user the scope with query_issues. Send every sprint field, because this also saves them. To only change dates or name use save_sprint. Requires the Member role.",
		Input: object(merge(required(sprintProps), props{
			"sprintId!":                sprintArg,
			"expectedVersion!":         sprintVersion,
			"expectedProjectRevision!": revision,
		})),
		Operations: []string{"startSprint"},
		run: func(c *call) (any, error) {
			return c.post("startSprint", c.pick(append([]string{"expectedVersion", "expectedProjectRevision"}, sprintNames...)...), c.str("sprintId"))
		},
	},
	{
		Name: "complete_sprint", Title: "Complete a sprint", Area: Sprints, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Ends the active sprint and freezes its burndown for good. Done issues stay in it. Every unfinished issue moves to the planned sprint in carryToSprintId, or to the backlog when it is null, and its watchers are notified. " +
			"This cannot be undone. Read get_project for the versions and query_issues for the unfinished issues first, and ask the user where they should go. A sprint whose start date is still ahead cannot be completed. " +
			"To finish single issues use move_issue. To remove a planned sprint use delete_sprint. Requires the Member role.",
		Input: object(props{
			"sprintId!":                sprintArg,
			"carryToSprintId!":         null(id("Planned sprint that receives unfinished issues, or null for the backlog.")),
			"expectedVersion!":         sprintVersion,
			"expectedProjectRevision!": revision,
		}),
		Operations: []string{"completeSprint"},
		run: func(c *call) (any, error) {
			return c.post("completeSprint", c.pick("carryToSprintId", "expectedVersion", "expectedProjectRevision"), c.str("sprintId"))
		},
	},
	{
		Name: "delete_sprint", Title: "Delete a planned sprint", Area: Sprints, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Permanently deletes a planned sprint and moves its issues to the backlog, notifying their watchers. The issues themselves stay. It cannot be undone. " +
			"An active sprint must be completed with complete_sprint instead, and completed sprints cannot be deleted. Read get_project first for the versions, and tell the user how many issues will move. Requires the Member role.",
		Input: object(props{
			"project!":                 projectArg,
			"sprintId!":                sprintArg,
			"expectedVersion!":         sprintVersion,
			"expectedProjectRevision!": revision,
		}),
		Operations: []string{"deleteSprint"},
		run: func(c *call) (any, error) {
			return c.post("deleteSprint", c.pick("expectedVersion", "expectedProjectRevision"), c.str("project"), c.str("sprintId"))
		},
	},
}
