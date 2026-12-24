package httpserver

import (
	"strings"

	"still/internal/api"
	"still/internal/richtext"
)

func (m *permissionMatrix) workflow(board api.Board) {
	scope := api.BoardScope{Kind: api.ScopeAll}
	var extra api.BoardSummary
	m.run("createBoard", "", api.CreateBoardInput{Name: "Iteration", Kind: api.SprintBoard, Scope: scope}, &extra)
	m.run("updateBoard", extra.Id, api.UpdateBoardInput{Name: "Flow", Kind: api.Flow, Scope: scope, ExpectedVersion: extra.Version}, &extra)
	m.run("deleteBoard", extra.Id, api.DeleteBoardInput{ExpectedVersion: extra.Version}, nil)
	var column api.Column
	v := board.WorkflowVersion
	m.run("createColumn", "", api.CreateColumnInput{Name: "Review", Category: api.Active, ExpectedWorkflowVersion: v}, &column)
	m.run("updateColumn", column.Id, api.UpdateColumnInput{Name: "Reviewing", Category: api.Active, ExpectedWorkflowVersion: v + 1}, nil)
	ids := []string{column.Id}
	for _, c := range board.Columns {
		ids = append(ids, c.Id)
	}
	m.run("orderColumns", "", api.OrderColumnsInput{ColumnIds: ids, ExpectedWorkflowVersion: v + 2}, nil)
	var impact api.ColumnImpact
	m.run("getColumnImpact", column.Id, nil, &impact)
	m.run("deleteColumn", column.Id, api.DeleteColumnInput{ExpectedProjectRevision: impact.ProjectRevision, ExpectedWorkflowVersion: impact.WorkflowVersion}, nil)
}

func (m *permissionMatrix) issues(board api.Board) {
	var label api.Label
	m.run("createLabel", "", api.CreateLabelInput{Name: "Label"}, &label)
	m.run("deleteLabel", label.Id, struct{}{}, nil)
	m.run("createRelease", "", api.CreateReleaseInput{Name: "Release"}, nil)
	var issue, duplicate api.Issue
	m.run("createIssue", "", api.CreateIssueInput{Title: "Needle", ColumnId: board.Columns[0].Id}, &issue)
	m.run("listIssues", "", nil, nil)
	m.run("getIssue", "", nil, &issue)
	m.run("getIssueOptions", "", nil, nil)
	m.run("getIssueView", "", nil, nil)
	var hits []api.IssueRef
	m.run("searchIssues", "", nil, &hits)
	if len(hits) != 1 || hits[0].Id != issue.Id {
		m.t.Fatal("missing visible search result")
	}
	m.run("moveIssue", issue.Id, api.MoveIssueInput{ColumnId: board.Columns[1].Id, ExpectedPositionVersion: issue.PositionVersion}, &issue)
	m.run("editIssue", issue.Id, map[string]any{"changes": []map[string]any{{"field": "title", "expected": "Needle", "value": "Revised"}}}, nil)
	m.run("saveBody", issue.Id, api.SaveBodyInput{ExpectedBodyVersion: issue.BodyVersion, Body: richtext.Plain("Description")}, nil)
	m.run("getHistory", issue.Id, nil, nil)
	m.run("duplicateIssue", issue.Id, struct{}{}, &duplicate)
	var link api.IssueLink
	m.run("linkIssue", issue.Id, api.LinkIssueInput{Kind: "relates", TargetId: duplicate.Id}, &link)
	m.run("getLinks", issue.Id, nil, nil)
	m.run("editLink", link.Id, api.EditLinkInput{IssueId: issue.Id, Expected: "relates", Kind: "blocks"}, nil)
	m.run("unlinkIssue", link.Id, struct{}{}, nil)
	var batch api.BatchResult
	m.run("deleteIssue", duplicate.Id, struct{}{}, &batch)
	if batch.BatchId == nil {
		m.t.Fatal("missing deletion batch")
	}
	m.run("restoreBatch", *batch.BatchId, struct{}{}, nil)
	m.run("bulkIssues", "", api.BulkInput{Action: api.BulkDelete, Items: []api.BulkItem{{Id: duplicate.Id}}}, nil)
	m.sprints(issue)
	m.inbox(issue.Id)
	m.collaboration(issue.Id)
	m.documents(issue.Id)
	m.csv()
}

func (m *permissionMatrix) sprints(issue api.Issue) {
	revision := func() int64 {
		var p api.Project
		m.send(m.role, "getProject", "", nil, 200, &p)
		return p.Revision
	}
	days := []int{6, 7}
	var plan api.Sprint
	m.run("createSprint", "", api.SprintFields{Name: "Plan", Timezone: "UTC", NonWorkingDays: days}, &plan)
	m.run("updateSprint", plan.Id, api.SprintUpdate{Name: "Iteration", Timezone: "UTC", NonWorkingDays: days, ExpectedVersion: plan.Version}, &plan)
	m.run("planIssue", issue.Id, api.PlanIssueInput{ExpectedPositionVersion: issue.PositionVersion, SprintId: &plan.Id}, nil)
	start, end := "2020-01-01", "2020-01-14"
	m.run("startSprint", plan.Id, api.SprintStart{Name: plan.Name, StartDate: &start, EndDate: &end, Timezone: "UTC", NonWorkingDays: days, ExpectedVersion: plan.Version, ExpectedProjectRevision: revision()}, &plan)
	m.run("getBurndown", plan.Id, nil, nil)
	m.run("getTimeline", "", nil, nil)
	m.run("completeSprint", plan.Id, api.SprintComplete{ExpectedVersion: plan.Version, ExpectedProjectRevision: revision()}, nil)
	m.run("createSprint", "", api.SprintFields{Name: "Spare", Timezone: "UTC", NonWorkingDays: days}, &plan)
	m.run("deleteSprint", plan.Id, api.SprintDelete{ExpectedVersion: plan.Version, ExpectedProjectRevision: revision()}, nil)
}

func (m *permissionMatrix) inbox(issue string) {
	// Simulate two earlier deliveries, including one for a currently hidden
	// recipient (e.g. after revocation). Only visible recipients can act.
	m.exec(`INSERT INTO notifications(workspace_id,project_id,recipient_id,actor_id,issue_id,kind)
		SELECT i.workspace_id,i.project_id,u.id,peer.id,i.id,'updated' FROM issues i,users u,users peer,generate_series(1,2)
		WHERE i.id=$1 AND u.name IN ($2,'hidden') AND peer.name='peer'`, issue, m.role)
	var page api.InboxPage
	var count api.InboxCount
	m.run("getInbox", "", nil, &page)
	m.run("getInboxCount", "", nil, &count)
	if len(page.Items) < 2 || count.Unread != page.Unread {
		m.t.Fatal("missing personal deliveries")
	}
	mark := api.InboxAction{Action: "read"}
	all := api.InboxReadAll{Through: page.Through}
	for _, actor := range []string{"hidden", "outside"} {
		var empty api.InboxPage
		var affected api.BatchResult
		m.send(actor, "getInbox", "", nil, 200, &empty)
		m.send(actor, "getInboxCount", "", nil, 200, &count)
		m.send(actor, "updateInbox", page.Items[0].Id, mark, 404, nil)
		m.send(actor, "readAll", "", all, 200, &affected)
		if len(empty.Items) != 0 || count.Unread != 0 || affected.AffectedCount != 0 {
			m.t.Fatalf("inbox crossed visibility boundary for %s", actor)
		}
	}
	peer := "member"
	if m.role == peer {
		peer = "admin"
	}
	m.send(peer, "updateInbox", page.Items[0].Id, mark, 404, nil)
	m.run("updateInbox", page.Items[0].Id, mark, nil)
	var result api.BatchResult
	m.run("readAll", "", all, &result)
	if int64(result.AffectedCount) != page.Unread-1 {
		m.t.Fatal("unexpected personal read boundary")
	}
}

func (m *permissionMatrix) collaboration(issue string) {
	m.run("getWatchers", issue, nil, nil)
	m.run("setWatching", issue, api.WatchInput{Watching: true}, nil)
	var comment api.IssueComment
	m.run("createComment", issue, api.CreateCommentInput{Body: richtext.Plain("Discussion")}, &comment)
	m.run("getComments", issue, nil, nil)
	m.run("getReplies", comment.Id, nil, nil)
	m.run("setReaction", comment.Id, api.ReactionInput{Emoji: "👍", Active: true}, nil)
	edit := api.EditCommentInput{Body: richtext.Plain("Correction"), ExpectedVersion: comment.Version}
	if m.role == "admin" {
		m.send("member", "editComment", comment.Id, edit, 403, nil)
		m.send("viewer", "deleteComment", comment.Id, api.DeleteCommentInput{ExpectedVersion: comment.Version}, 403, nil)
	}
	m.run("editComment", comment.Id, edit, &comment)
	m.run("deleteComment", comment.Id, api.DeleteCommentInput{ExpectedVersion: comment.Version}, nil)
	minutes := 120
	m.run("setEstimate", issue, api.EstimateInput{Minutes: &minutes}, nil)
	var work api.Worklog
	m.run("createWorklog", issue, api.CreateWorklogInput{WorkedOn: "2024-02-29", Minutes: 30}, &work)
	m.run("getWorklogs", issue, nil, nil)
	m.run("editWorklog", work.Id, api.EditWorklogInput{ExpectedVersion: work.Version, WorkedOn: work.WorkedOn, Minutes: 40}, &work)
	m.run("deleteWorklog", work.Id, api.ExpectedVersion{ExpectedVersion: work.Version}, nil)
}

func (m *permissionMatrix) documents(issue string) {
	var doc, duplicate api.DocSummary
	m.run("createDoc", "", api.CreateDocInput{Title: "Notes", Body: richtext.Plain("Alpha")}, &doc)
	m.run("getDocs", "", nil, nil)
	m.run("getDoc", doc.Id, nil, nil)
	m.run("getDocSummary", doc.Id, nil, nil)
	m.run("linkDoc", issue, api.LinkDocInput{DocId: doc.Id, Linked: true}, nil)
	m.run("createDocComment", doc.Id, api.CreateCommentInput{Body: richtext.Plain("Page comment")}, nil)
	var inline api.IssueComment
	m.run("createInlineComment", doc.Id, api.InlineCommentInput{SourceVersion: doc.Version, Quote: "Alpha", Start: 0, End: 5, Body: richtext.Plain("Inline")}, &inline)
	m.run("getDocComments", doc.Id, nil, nil)
	m.run("setResolution", inline.Id, api.ResolutionInput{Expected: false, Resolved: true}, nil)
	m.run("saveDoc", doc.Id, api.SaveDocInput{Title: doc.Title, Body: richtext.Plain("Beta"), ExpectedVersion: doc.Version}, &doc)
	m.run("getDocVersions", doc.Id, nil, nil)
	m.run("getDocVersion", doc.Id, nil, nil)
	m.run("restoreDoc", doc.Id, api.RestoreDocInput{ExpectedVersion: doc.Version, SourceVersion: 1}, &doc)
	m.run("duplicateDoc", doc.Id, api.ExpectedVersion{ExpectedVersion: doc.Version}, &duplicate)
	m.run("moveDoc", duplicate.Id, api.MoveDocInput{ParentId: &doc.Id}, nil)
	m.run("deleteDoc", duplicate.Id, api.ExpectedVersion{ExpectedVersion: duplicate.Version}, nil)
	var file api.Attachment
	m.run("uploadIssueAttachment", issue, nil, &file)
	m.run("getIssueAttachments", issue, nil, nil)
	m.run("uploadDocAttachment", doc.Id, nil, nil)
	m.run("getDocAttachments", doc.Id, nil, nil)
	m.run("downloadAttachment", file.Id, nil, nil)
	m.run("removeAttachment", file.Id, struct{}{}, nil)
}

func (m *permissionMatrix) csv() {
	file := api.CsvImportInput{Csv: "Issue Key,Summary\nPX-42,Imported", Fields: []string{}, Statuses: []api.CsvStatus{}}
	var preview api.CsvPreview
	m.run("previewCsv", "", file, &preview)
	for _, column := range preview.Columns {
		file.Fields = append(file.Fields, column.Field)
	}
	file.Statuses = preview.Statuses
	m.run("applyCsv", "", api.CsvApplyInput{File: file, ExpectedRevision: preview.Revision, PreviewId: preview.PreviewId}, nil)
	selection := api.CsvSelection{Scope: "all"}
	var export api.CsvExportPreview
	var download api.CsvDownload
	m.run("previewCsvExport", "", selection, &export)
	m.run("exportCsv", "", api.CsvExportInput{Selection: selection, ExpectedRevision: export.Revision, PreviewId: export.PreviewId}, &download)
	if !strings.Contains(download.Csv, "PX-42") {
		m.t.Fatal("export missing imported issue")
	}
}
