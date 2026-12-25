package tools

import (
	"strings"
	"unicode/utf8"
)

const docMarkdown = markdownIs + "Headings go down to ###. Tables and - [ ] tasks work. {{children:ID}} alone on a line shows an issue's children. At most 100,000 characters of text."

var docTools = []Tool{
	{
		Name: "list_docs", Title: "Find pages", Area: Docs, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Lists a project's pages sorted by title, with their IDs, parent, version, author and dates. With q it returns only pages whose title or current text contains those words. " +
			"Use it to find a page or see how pages are nested. It does not return the text: use get_doc for that. For issues use search. Any role with access to the project.",
		Input: object(props{
			"project!": projectArg,
			"q":        text(200, "Literal text to find in titles and text."),
			"page":     pageArg,
			"limit":    describe(limitArg, "Pages per answer. Default 50."),
		}),
		Operations: []string{"getDocs"},
		run:        func(c *call) (any, error) { return c.get("getDocs", c.query("q", "page", "limit"), c.str("project")) },
	},
	{
		Name: "get_doc", Title: "Read a page", Area: Docs, Core: true, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Reads one page. By default it returns the current title, version, Markdown text and linked issues. Read it right before save_doc, because saving replaces the whole text. " +
			"Set view for something else: summary is the page's details without its text, versions lists earlier versions, version returns the text of one of them, comments lists discussions about the page or its passages, and replies lists the answers to one comment. " +
			"To find a page first use list_docs. For comments on an issue use get_issue_activity. Any role with access to the project.",
		Input: object(props{
			"docId":     describe(docArg, "Page ID, from list_docs. Required except for replies."),
			"view":      choice("Default content.", "content", "summary", "versions", "version", "comments", "replies"),
			"version":   version("Version to read. Only for version."),
			"commentId": id("Comment whose replies to list. Only for replies."),
			"kind":      choice("Only comments about the page, or only those on a passage. Only for comments.", "page", "inline"),
			"around":    id("Return the page containing this comment. Only for comments and replies."),
			"direction": choice("Order by time. Only for comments.", "asc", "desc"),
			"page":      describe(pageArg, "Page number. Default 1. Only for lists."),
			"limit":     describe(limitArg, "Items per page. Default 50. Only for lists."),
		}),
		Operations: []string{"getDoc", "getDocSummary", "getDocVersions", "getDocVersion", "getDocComments", "getReplies"},
		run: func(c *call) (any, error) {
			view := c.str("view")
			if view == "" {
				view = "content"
			}
			mode := "view is " + view
			read := func(operation, target string, required, optional []string) (any, error) {
				if err := c.only(mode, append(required, target), append(optional, "view")); err != nil {
					return nil, err
				}
				return c.get(operation, c.query(append(optional, required...)...), c.str(target))
			}
			switch view {
			case "summary":
				return read("getDocSummary", "docId", nil, nil)
			case "versions":
				return read("getDocVersions", "docId", nil, []string{"page", "limit"})
			case "comments":
				return read("getDocComments", "docId", nil, []string{"kind", "around", "direction", "page", "limit"})
			case "replies":
				return read("getReplies", "commentId", nil, []string{"around", "page", "limit"})
			case "version":
				return withoutPlainText(read("getDocVersion", "docId", []string{"version"}, nil))
			}
			return withoutPlainText(read("getDoc", "docId", nil, nil))
		},
	},
	{
		Name: "save_doc", Title: "Write a page", Area: Docs, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Creates a page, saves new text, moves it under another page, copies it, or restores an earlier version. " +
			"save replaces the whole title and text: call get_doc first, change only what was asked, keep every {{…}} reference and still-json block, and send the version you read. If someone saved in between it is refused, so read again and merge. " +
			"Every save, copy and restore creates a new version and older ones are kept, so an edit can be reversed with restore. The page's creator and newly mentioned people are notified. Moving changes no text and notifies nobody. " +
			"Files must be uploaded to the page with upload_attachment before the text can show them. To comment without changing the text use save_comment. To remove a page use delete_doc. Requires the Member role.",
		Input: object(props{
			"action!":          choice("What to do.", "create", "save", "move", "duplicate", "restore"),
			"project":          describe(projectArg, "Project of the new page. Required for create."),
			"docId":            describe(docArg, "Page to change or copy. Required except for create."),
			"title":            name(200, "Page title. Required for create and save."),
			"text":             text(1_000_000, docMarkdown+" Required for create and save."),
			"parentId":         null(id("Page to nest it under, null for the top level. For create and move. Pages nest up to 16 levels.")),
			"expectedParentId": null(id("Its current parentId. Required for move.")),
			"expectedVersion":  version("version from get_doc. Required for save, duplicate and restore."),
			"sourceVersion":    version("Older version to bring back. Required for restore."),
		}),
		Operations: []string{"createDoc", "saveDoc", "moveDoc", "duplicateDoc", "restoreDoc"},
		run: func(c *call) (any, error) {
			action := c.str("action")
			exact := map[string][]string{
				"create":    {"project", "title", "text"},
				"save":      {"docId", "title", "text", "expectedVersion"},
				"move":      {"docId", "parentId", "expectedParentId"},
				"duplicate": {"docId", "expectedVersion"},
				"restore":   {"docId", "expectedVersion", "sourceVersion"},
			}[action]
			optional := []string{"action"}
			if action == "create" {
				optional = append(optional, "parentId")
			}
			if err := c.only("action is "+action, exact, optional); err != nil {
				return nil, err
			}
			fields := c.pick("title", "parentId", "expectedParentId", "expectedVersion", "sourceVersion")
			if c.has("text") {
				body, err := markdown(c.str("text"), true)
				if err != nil {
					return nil, err
				}
				fields["body"] = body
			}
			switch action {
			case "create":
				if !c.has("parentId") {
					fields["parentId"] = nil
				}
				return c.post("createDoc", fields, c.str("project"))
			case "save":
				return c.post("saveDoc", fields, c.str("docId"))
			case "move":
				return c.post("moveDoc", fields, c.str("docId"))
			case "duplicate":
				return c.post("duplicateDoc", fields, c.str("docId"))
			}
			return c.post("restoreDoc", fields, c.str("docId"))
		},
	},
	{
		Name: "delete_doc", Title: "Delete a page", Area: Docs, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Deletes a page with its versions and comments. Its child pages stay and move up to its parent. Nobody is notified. There is no way to restore it in the app or here, so confirm the title with the user and suggest keeping a copy of the text if it may be needed. " +
			"Call get_doc first for the version. To undo an edit use save_doc with restore. To delete only a comment use delete_comment. Requires the Member role.",
		Input:      object(props{"docId!": docArg, "expectedVersion!": version("version from get_doc.")}),
		Operations: []string{"deleteDoc"},
		run: func(c *call) (any, error) {
			return c.post("deleteDoc", c.pick("expectedVersion"), c.str("docId"))
		},
	},
}

// The Markdown already carries the text.
func withoutPlainText(value any, err error) (any, error) {
	if page, ok := value.(map[string]any); ok {
		delete(page, "plainText")
	}
	return value, err
}

var commentArg = id("Comment ID, from get_issue_activity or get_doc.")
var commentVersion = version("version of the comment.")

var collaborationTools = []Tool{
	{
		Name: "get_inbox", Title: "Get the Inbox", Area: Collaboration, Scope: ScopeRead, Risk: RiskRead, Role: "viewer",
		Description: "Returns the signed-in person's own notifications, newest first: mentions, replies, assignments and changes to issues they watch, with the unread count. It never shows anyone else's Inbox. " +
			"Reading them does not mark them as read: use update_inbox for that. For the next page pass nextBefore as before. Keep through if you may mark everything as read later. Set countOnly for just the unread count. Any role.",
		Input: object(props{
			"unread":    flag("Only unread notifications."),
			"before":    Schema{Type: "string", Pattern: "^[1-9][0-9]{0,18}$", Description: "nextBefore from the previous page."},
			"limit":     describe(limitArg, "Notifications per page. Default 30."),
			"countOnly": flag("Return only the number of unread notifications."),
		}),
		Operations: []string{"getInbox", "getInboxCount"},
		run: func(c *call) (any, error) {
			if c.flag("countOnly") {
				return c.get("getInboxCount", nil)
			}
			return c.get("getInbox", c.query("unread", "before", "limit"))
		},
	},
	{
		Name: "update_inbox", Title: "Mark notifications", Area: Collaboration, Scope: ScopeWrite, Risk: RiskWrite, Role: "viewer",
		Description: "Marks the signed-in person's own notifications as read or unread, dismisses them from the Inbox, or brings dismissed ones back. It affects nobody else and does not change the issues or pages. " +
			"read, unread, dismiss and restore take the notification IDs from get_inbox and save them one at a time, so if one fails the earlier ones stay changed. Each can be reversed with its opposite. " +
			"read_all marks everything up to the through list of that same get_inbox answer, leaving later arrivals unread. It can only be reversed one notification at a time. To stop future notifications from an issue use set_watching. Any role.",
		Input: object(props{
			"action!": choice("What to do.", "read", "unread", "dismiss", "restore", "read_all"),
			"ids":     list(1, 50, Schema{Type: "string", Pattern: "^[1-9][0-9]{0,18}$"}, "Notification IDs. Required except for read_all."),
			"through": list(0, 1000, Schema{Type: "string", Pattern: "^[1-9][0-9]{0,18}$"}, "through from get_inbox, unchanged. Required for read_all."),
		}),
		Operations: []string{"updateInbox", "readAll"},
		run: func(c *call) (any, error) {
			action := c.str("action")
			if action == "read_all" {
				if err := c.only("action is read_all", []string{"action", "through"}, nil); err != nil {
					return nil, err
				}
				return c.post("readAll", c.pick("through"))
			}
			if err := c.only("action is "+action, []string{"action", "ids"}, nil); err != nil {
				return nil, err
			}
			var steps []step
			for _, item := range c.query("ids")["ids"] {
				steps = append(steps, step{"updateInbox", func() (any, error) {
					return c.post("updateInbox", map[string]any{"action": action}, item)
				}})
			}
			_, err := c.steps(steps...)
			return map[string]any{"affectedCount": len(c.result.Completed)}, err
		},
	},
	{
		Name: "save_comment", Title: "Write or edit a comment", Area: Collaboration, Scope: ScopeWrite, Risk: RiskWrite, Role: "viewer",
		Description: "Posts a comment on an issue, on a page, or on a quoted passage of a page, replies to a thread, or edits an existing comment. Everyone with access to the project can read it. " +
			"A new comment notifies the issue's watchers or the page's creator, anyone mentioned, and for a reply the thread's author. An edit notifies only newly mentioned people and marks the comment as edited; the old text is not kept, so an edit cannot be undone. A new comment can be removed with delete_comment. " +
			"Read the thread first with get_issue_activity or get_doc to avoid repeating an answer. Only the author or an admin can edit a comment, and that needs its version. " +
			"For a thumbs-up or to resolve a thread use respond_to_comment. To change the issue's description use update_issue. To change the page use save_doc. Any role with access to the project, including Viewer.",
		Input: object(props{
			"target!":         choice("Where to write. edit changes an existing comment.", "issue", "page", "passage", "edit"),
			"text!":           name(100_000, markdownIs+"Headings start at ##. No tables. At most 10,000 characters of text."),
			"issue":           describe(issueArg, "Issue key or ID. Required for issue."),
			"docId":           describe(docArg, "Page ID. Required for page and passage."),
			"replyTo":         id("First comment of the thread to answer. Only for issue and page. For a passage thread use page."),
			"quote":           name(2048, "Exact text to comment on, without Markdown marks. Required for passage."),
			"occurrence":      number(1, 1000, "Which match, if the quote appears more than once. Only for passage."),
			"sourceVersion":   version("version of the page the quote comes from. Must be the current one. Required for passage."),
			"commentId":       describe(commentArg, "Comment to change. Required for edit."),
			"expectedVersion": describe(commentVersion, "version of the comment. Required for edit."),
		}),
		Operations: []string{"createComment", "createDocComment", "createInlineComment", "editComment", "getIssue", "getDocVersion"},
		run:        saveComment,
	},
	{
		Name: "respond_to_comment", Title: "React or resolve", Area: Collaboration, Scope: ScopeWrite, Risk: RiskWrite, Role: "viewer",
		Description: "Adds or removes your emoji reaction on a comment, or marks a discussion about a page passage as resolved or open again. Adding a reaction notifies the comment's author. Resolving notifies nobody. Both can be reversed with another call. " +
			"Only threads on a passage can be resolved, by the person who started them or anyone with the Member role. Read the comment first with get_issue_activity or get_doc. " +
			"To answer in words use save_comment. Any role with access to the project can react.",
		Input: object(props{
			"commentId!": commentArg,
			"action!":    choice("What to do.", "react", "resolve"),
			"emoji":      choice("Required for react.", "👍", "❤️", "🎉", "😄", "👀", "🚀"),
			"active":     flag("true adds the reaction, false removes it. Required for react."),
			"resolved":   flag("true resolves the thread, false reopens it. Required for resolve."),
			"expected":   flag("Its current resolved state. Required for resolve."),
		}),
		Operations: []string{"setReaction", "setResolution"},
		run: func(c *call) (any, error) {
			operation, fields := "setReaction", []string{"emoji", "active"}
			if c.str("action") == "resolve" {
				operation, fields = "setResolution", []string{"resolved", "expected"}
			}
			if err := c.only("action is "+c.str("action"), append(fields, "commentId", "action"), nil); err != nil {
				return nil, err
			}
			return c.post(operation, c.pick(fields...), c.str("commentId"))
		},
	},
	{
		Name: "set_watching", Title: "Watch or stop watching", Area: Collaboration, Scope: ScopeWrite, Risk: RiskWrite, Role: "viewer",
		Description: "Starts or stops the signed-in person's own notifications about one issue. It cannot subscribe anyone else. Nobody is notified, and another call reverses it. " +
			"Mentions, replies and assignments still arrive after you stop watching. To see who watches an issue use get_issue with include watchers. To clear notifications that already arrived use update_inbox. Any role with access to the project.",
		Input:      object(props{"issue!": issueArg, "watching!": flag("true to watch, false to stop.")}),
		Operations: []string{"setWatching", "getIssue"},
		run: func(c *call) (any, error) {
			issue, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.post("setWatching", c.pick("watching"), issue)
		},
	},
	{
		Name: "save_worklog", Title: "Log or correct time", Area: Collaboration, Scope: ScopeWrite, Risk: RiskWrite, Role: "member",
		Description: "Logs time the signed-in person spent on an issue, or corrects an entry when worklogId is given. It always logs as that person, never for someone else. The issue's watchers are notified. " +
			"A correction replaces minutes, day and note together and needs the entry's version from get_issue_activity (worklogs). Only the author or an admin can correct an entry. " +
			"Confirm the day and duration if the user was vague. To set how long the work should take use update_issue with estimateMinutes. To undo a new entry use delete_worklog. Requires the Member role.",
		Input: object(props{
			"issue":           describe(issueArg, "Issue key or ID. Required for a new entry."),
			"worklogId":       id("Entry to correct. Leave out to add one."),
			"expectedVersion": version("version of the entry. Required with worklogId."),
			"minutes!":        number(1, 525_600, "Minutes worked."),
			"workedOn!":       date("Day the work was done."),
			"note":            text(2000, "Plain text. Default empty."),
		}),
		Operations: []string{"createWorklog", "editWorklog", "getIssue"},
		run: func(c *call) (any, error) {
			fields := c.pick("minutes", "workedOn", "note", "expectedVersion")
			if !c.has("note") {
				fields["note"] = ""
			}
			if c.has("worklogId") {
				if err := c.only("worklogId is given", []string{"worklogId", "expectedVersion", "note"}, []string{"minutes", "workedOn"}); err != nil {
					return nil, err
				}
				return c.post("editWorklog", fields, c.str("worklogId"))
			}
			if err := c.only("adding an entry", []string{"issue"}, []string{"minutes", "workedOn", "note"}); err != nil {
				return nil, err
			}
			issue, err := c.issue("issue")
			if err != nil {
				return nil, err
			}
			return c.post("createWorklog", fields, issue)
		},
	},
	{
		Name: "delete_worklog", Title: "Delete logged time", Area: Collaboration, Scope: ScopeWrite, Risk: RiskHigh, Role: "member",
		Description: "Deletes one time entry and lowers the issue's logged total. The issue's watchers are notified. It cannot be undone, but the time can be logged again. " +
			"Read get_issue_activity (worklogs) first for the entry and its version, and tell the user the person, day and minutes. Only the author or an admin can delete it. To correct a mistake use save_worklog instead. Requires the Member role.",
		Input:      object(props{"worklogId!": id("Entry ID."), "expectedVersion!": version("version of the entry.")}),
		Operations: []string{"deleteWorklog"},
		run: func(c *call) (any, error) {
			return c.post("deleteWorklog", c.pick("expectedVersion"), c.str("worklogId"))
		},
	},
	{
		Name: "delete_comment", Title: "Delete a comment", Area: Collaboration, Scope: ScopeWrite, Risk: RiskHigh, Role: "viewer",
		Description: "Permanently deletes the text of one comment. Replies to it stay visible. Nobody is notified and it cannot be undone. Only the author or an admin can delete it. " +
			"Read the comment first with get_issue_activity or get_doc for its version, and show the user its text. To fix a comment use save_comment with edit. To close a discussion about a passage use respond_to_comment. Any role, for your own comments.",
		Input:      object(props{"commentId!": commentArg, "expectedVersion!": commentVersion}),
		Operations: []string{"deleteComment"},
		run: func(c *call) (any, error) {
			return c.post("deleteComment", c.pick("expectedVersion"), c.str("commentId"))
		},
	},
}

func saveComment(c *call) (any, error) {
	target := c.str("target")
	required := map[string][]string{
		"issue": {"issue"}, "page": {"docId"}, "passage": {"docId", "quote", "sourceVersion"}, "edit": {"commentId", "expectedVersion"},
	}[target]
	optional := map[string][]string{"issue": {"replyTo"}, "page": {"replyTo"}, "passage": {"occurrence"}}[target]
	if err := c.only("target is "+target, append(required, "target", "text"), optional); err != nil {
		return nil, err
	}
	body, err := markdown(c.str("text"), false)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{"body": body}
	if c.has("replyTo") {
		fields["parentId"] = c.str("replyTo")
	}
	switch target {
	case "edit":
		fields["expectedVersion"] = c.args["expectedVersion"]
		return c.post("editComment", fields, c.str("commentId"))
	case "page":
		return c.post("createDocComment", fields, c.str("docId"))
	case "passage":
		// A saved version never changes, so a retry finds the same place.
		page, err := c.get("getDocVersion", urlValues("version", c.args["sourceVersion"]), c.str("docId"))
		if err != nil {
			return nil, err
		}
		plain, _ := stringAt(page, "plainText")
		quote := c.str("quote")
		matches := strings.Count(plain, quote)
		wanted := c.int("occurrence", 1)
		if matches == 0 {
			return nil, badInput("The quote is not in that version of the page. Copy it exactly, without Markdown marks.")
		}
		if matches > 1 && !c.has("occurrence") || wanted > matches {
			return nil, badInput("The quote appears %d times. Quote more text, or choose an occurrence.", matches)
		}
		at := 0
		for n := 1; n < wanted; n++ {
			at += strings.Index(plain[at:], quote) + len(quote)
		}
		at += strings.Index(plain[at:], quote)
		start := utf8.RuneCountInString(plain[:at])
		fields["sourceVersion"], fields["quote"] = c.args["sourceVersion"], quote
		fields["start"], fields["end"] = start, start+utf8.RuneCountInString(quote)
		fields["prefix"], fields["suffix"] = "", "" // The API saves the surroundings itself.
		return c.post("createInlineComment", fields, c.str("docId"))
	}
	issue, err := c.issue("issue")
	if err != nil {
		return nil, err
	}
	return c.post("createComment", fields, issue)
}
