package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/tools"
)

type chatPreview struct {
	Summary string                      `json:"summary"`
	Changes []api.AssistantActionChange `json:"changes"`
}

type chatResolver struct {
	ctx         context.Context
	exec        *tools.Executor
	principal   auth.Principal
	scopes      []tools.Scope
	users       map[string]string
	columns     map[string]string
	sprints     map[string]string
	labels      map[string]string
	releases    map[string]string
	boards      map[string]string
	projects    map[string]string // id or key -> "Name (KEY)"
	projectKeys map[string]string // id -> key
	projectList []string          // keys visible to the caller
	issues      map[string]string // id or key -> "KEY — Title"
	docs        map[string]string // id -> Title
	loadedProj  map[string]bool
	loadedIssue map[string]bool
	loadedDoc   map[string]bool
	loadedCtx   bool
	loadedAdmin bool
	issueData   map[string]map[string]any // key -> current issue
	docData     map[string]map[string]any // id -> current doc detail
}

func chatNewResolver(ctx context.Context, exec *tools.Executor, principal auth.Principal, scopes []tools.Scope) *chatResolver {
	return &chatResolver{
		ctx: ctx, exec: exec, principal: principal, scopes: scopes,
		users: map[string]string{}, columns: map[string]string{}, sprints: map[string]string{},
		labels: map[string]string{}, releases: map[string]string{}, boards: map[string]string{},
		projects: map[string]string{}, projectKeys: map[string]string{},
		issues: map[string]string{}, docs: map[string]string{},
		loadedProj: map[string]bool{}, loadedIssue: map[string]bool{}, loadedDoc: map[string]bool{},
		issueData: map[string]map[string]any{}, docData: map[string]map[string]any{},
	}
}

func chatReadTool(ctx context.Context, exec *tools.Executor, principal auth.Principal, scopes []tools.Scope, name string, args any) (any, error) {
	if exec == nil {
		return nil, fmt.Errorf("no executor")
	}
	data, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	result := exec.Run(ctx, tools.Call{Tool: name, Arguments: data, Principal: principal, Scopes: scopes, Origin: change.Assistant})
	if result.Err != nil {
		return nil, result.Err
	}
	if len(result.Content) == 0 {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(result.Content))
	d.UseNumber()
	var out any
	if err := d.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *chatResolver) loadContext() {
	if r.loadedCtx || r.exec == nil {
		return
	}
	r.loadedCtx = true
	out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "get_context", map[string]any{})
	if err != nil {
		return
	}
	root, _ := out.(map[string]any)
	projects, _ := root["projects"].([]any)
	for _, item := range projects {
		project, _ := item.(map[string]any)
		id, _ := project["id"].(string)
		key, _ := project["key"].(string)
		name, _ := project["name"].(string)
		label := name
		if key != "" {
			label = name + " (" + key + ")"
		}
		if id != "" {
			r.projects[id] = label
			if key != "" {
				r.projectKeys[id] = key
			}
		}
		if key != "" {
			r.projects[key] = label
			r.projectList = append(r.projectList, key)
		}
	}
}

func (r *chatResolver) loadAdminMembers() {
	if r.loadedAdmin || r.exec == nil || !slices.Contains(r.scopes, tools.ScopeAdmin) {
		return
	}
	r.loadedAdmin = true
	out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "get_admin", map[string]any{"view": "members"})
	if err != nil {
		return
	}
	list, _ := out.([]any)
	for _, item := range list {
		person, _ := item.(map[string]any)
		id, _ := person["id"].(string)
		name, _ := person["name"].(string)
		if id != "" && name != "" {
			r.users[id] = name
		}
	}
}

func (r *chatResolver) loadProject(key string) {
	if r.exec == nil || key == "" {
		return
	}
	r.loadContext()
	if rawKey := r.projectKeys[key]; rawKey != "" {
		key = rawKey
	}
	if r.loadedProj[key] {
		return
	}
	r.loadedProj[key] = true
	out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "get_project", map[string]any{"project": key})
	if err != nil {
		return
	}
	root, _ := out.(map[string]any)
	if project, ok := root["project"].(map[string]any); ok {
		id, _ := project["id"].(string)
		pkey, _ := project["key"].(string)
		name, _ := project["name"].(string)
		label := name
		if pkey != "" {
			label = name + " (" + pkey + ")"
		}
		if id != "" {
			r.projects[id] = label
			if pkey != "" {
				r.projectKeys[id] = pkey
			}
		}
		if pkey != "" {
			r.projects[pkey] = label
		}
	}
	collectPeople := func(items any) {
		list, _ := items.([]any)
		for _, item := range list {
			m, _ := item.(map[string]any)
			if person, ok := m["person"].(map[string]any); ok {
				m = person
			}
			id, _ := m["id"].(string)
			name, _ := m["name"].(string)
			if id != "" && name != "" {
				r.users[id] = name
			}
		}
	}
	collectPeople(root["people"])
	collectNamed := func(key string, target map[string]string) {
		list, _ := root[key].([]any)
		for _, item := range list {
			m, _ := item.(map[string]any)
			id, _ := m["id"].(string)
			name, _ := m["name"].(string)
			if id != "" && name != "" {
				target[id] = name
			}
		}
	}
	collectNamed("columns", r.columns)
	collectNamed("labels", r.labels)
	collectNamed("releases", r.releases)
	collectNamed("sprints", r.sprints)
	collectNamed("boards", r.boards)
}

func (r *chatResolver) resolveIssueKey(id string) (string, string) {
	if chatIssueKey(id) {
		return id, ""
	}
	if !chatUUID(id) || r.exec == nil {
		return "", ""
	}
	r.loadContext()
	for _, projectKey := range r.projectList {
		out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "search", map[string]any{
			"project": projectKey, "ids": []any{id}, "limit": 1,
		})
		if err != nil {
			continue
		}
		list, _ := out.([]any)
		if len(list) == 0 {
			continue
		}
		item, _ := list[0].(map[string]any)
		key, _ := item["key"].(string)
		title, _ := item["title"].(string)
		if key != "" {
			return key, title
		}
	}
	return "", ""
}

func (r *chatResolver) loadIssue(key string) {
	if r.exec == nil || key == "" || r.loadedIssue[key] {
		return
	}
	if !chatIssueKey(key) {
		if !chatUUID(key) {
			return
		}
		resolved, title := r.resolveIssueKey(key)
		if resolved == "" {
			return
		}
		r.loadedIssue[key] = true
		r.issues[key] = resolved + " — " + title
		r.loadIssue(resolved)
		if data := r.issueData[resolved]; data != nil {
			r.issueData[key] = data
		}
		return
	}
	r.loadedIssue[key] = true
	out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "get_issue", map[string]any{"issue": key})
	if err != nil {
		return
	}
	root, _ := out.(map[string]any)
	issue, _ := root["issue"].(map[string]any)
	if issue == nil {
		return
	}
	r.issueData[key] = issue
	issueID, _ := issue["id"].(string)
	title, _ := issue["title"].(string)
	if issueID != "" {
		r.issues[issueID] = key + " — " + title
	}
	r.issues[key] = key + " — " + title
	if person, ok := issue["assignee"].(map[string]any); ok {
		if id, _ := person["id"].(string); id != "" {
			if name, _ := person["name"].(string); name != "" {
				r.users[id] = name
			}
		}
	}
	if person, ok := issue["reporter"].(map[string]any); ok {
		if id, _ := person["id"].(string); id != "" {
			if name, _ := person["name"].(string); name != "" {
				r.users[id] = name
			}
		}
	}
	if labels, ok := issue["labels"].([]any); ok {
		for _, item := range labels {
			label, _ := item.(map[string]any)
			if id, _ := label["id"].(string); id != "" {
				if name, _ := label["name"].(string); name != "" {
					r.labels[id] = name
				}
			}
		}
	}
	if projectKey, _, ok := strings.Cut(key, "-"); ok && projectKey != "" {
		r.loadProject(projectKey)
	}
}

func (r *chatResolver) loadDoc(id string) {
	if r.exec == nil || id == "" || r.loadedDoc[id] {
		return
	}
	if !chatUUID(id) {
		return
	}
	r.loadedDoc[id] = true
	out, err := chatReadTool(r.ctx, r.exec, r.principal, r.scopes, "get_doc", map[string]any{"docId": id, "view": "content"})
	if err != nil {
		return
	}
	root, _ := out.(map[string]any)
	if root == nil {
		return
	}
	r.docData[id] = root
	page, _ := root["page"].(map[string]any)
	if page != nil {
		title, _ := page["title"].(string)
		if title != "" {
			r.docs[id] = title
		}
		if projectKey, _ := page["projectKey"].(string); projectKey != "" {
			r.loadProject(projectKey)
		}
	}
}

func (r *chatResolver) loadForArgs(args map[string]any) {
	if r.exec == nil {
		return
	}
	r.loadContext()
	if project, ok := args["project"].(string); ok {
		r.loadProject(project)
	}
	for _, keyName := range []string{"issue", "issueId", "duplicateOf", "target"} {
		if key, ok := args[keyName].(string); ok {
			r.loadIssue(key)
		}
	}
	if docID, ok := args["docId"].(string); ok {
		r.loadDoc(docID)
	}
	if _, ok := args["userId"]; ok {
		r.loadAdminMembers()
	}
	if _, ok := args["leadId"]; ok {
		r.loadAdminMembers()
	}
}

func (r *chatResolver) resolveForKey(key, raw string) string {
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(key)
	switch {
	case lower == "project" || lower == "projectid":
		if v := r.projects[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "user") || strings.Contains(lower, "assignee") || strings.Contains(lower, "reporter") || strings.Contains(lower, "lead") || lower == "person":
		if v := r.users[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "column") || lower == "destinationid":
		if v := r.columns[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "sprint"):
		if v := r.sprints[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "label"):
		if v := r.labels[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "release"):
		if v := r.releases[raw]; v != "" {
			return v
		}
	case strings.Contains(lower, "board"):
		if v := r.boards[raw]; v != "" {
			return v
		}
	case lower == "docid" || lower == "docids" || lower == "parentid" || lower == "expectedparentid":
		if v := r.docs[raw]; v != "" {
			return v
		}
		if v := r.issues[raw]; v != "" {
			return v
		}
	case lower == "issue" || lower == "issueid" || lower == "target" || lower == "duplicateof" || lower == "beforeid":
		if v := r.issues[raw]; v != "" {
			return v
		}
	case lower == "id":
		// Context-dependent; try every known map below.
	}
	for _, table := range []map[string]string{r.issues, r.docs, r.users, r.columns, r.sprints, r.labels, r.releases, r.boards, r.projects} {
		if v := table[raw]; v != "" {
			return v
		}
	}
	return ""
}

func (r *chatResolver) resolveForJSON(key string, value any) any {
	switch v := value.(type) {
	case string:
		if resolved := r.resolveForKey(key, v); resolved != "" && resolved != v {
			return resolved + " (" + v + ")"
		}
		return v
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = r.resolveForJSON(key, item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = r.resolveForJSON(k, item)
		}
		return out
	default:
		return value
	}
}

func chatFormatValue(key string, value any, res *chatResolver) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		if resolved := res.resolveForKey(key, v); resolved != "" && resolved != v {
			return chatSanitize(resolved) + " (" + chatSanitize(v) + ")"
		}
		return chatSanitize(v)
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	case []any, map[string]any:
		resolved := res.resolveForJSON(key, v)
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(resolved); err != nil {
			return chatSanitize(fmt.Sprint(v))
		}
		return chatSanitize(strings.TrimSpace(buf.String()))
	default:
		return chatSanitize(fmt.Sprint(v))
	}
}

func chatCheckPreviewSize(path string, value any) error {
	switch v := value.(type) {
	case string:
		if utf8.RuneCountInString(v) > chatMaxPreviewText {
			if path == "" {
				path = "argument"
			}
			return fmt.Errorf("%s is too long for an approval card (maximum %d characters).", path, chatMaxPreviewText)
		}
	case []any:
		for i, item := range v {
			child := fmt.Sprintf("%s[%d]", path, i)
			if path == "" {
				child = fmt.Sprintf("[%d]", i)
			}
			if err := chatCheckPreviewSize(child, item); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			child := k
			if path != "" {
				child = path + "." + k
			}
			if err := chatCheckPreviewSize(child, v[k]); err != nil {
				return err
			}
		}
	}
	return nil
}

// chatFieldLabel turns an argument name into words: "docId" is "Doc" and
// "estimateMinutes" is "Estimate minutes".
func chatFieldLabel(field string) string {
	name := field
	if short, ok := strings.CutSuffix(name, "Ids"); ok && short != "" {
		name = short + "s"
	} else if short, ok := strings.CutSuffix(name, "Id"); ok && short != "" {
		name = short
	}
	var b strings.Builder
	for i, r := range name {
		switch {
		case i == 0:
			b.WriteRune(unicode.ToUpper(r))
		case unicode.IsUpper(r):
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func chatStringPtr(s string) *string { return &s }

func chatTargetSummary(tool tools.Tool, args map[string]any, res *chatResolver) string {
	summary := tool.Title
	var target string
	for _, key := range []string{"issue", "issueId", "duplicateOf", "docId", "project", "projectId"} {
		if raw, ok := args[key].(string); ok && raw != "" {
			if resolved := res.resolveForKey(key, raw); resolved != "" {
				target = resolved
			} else {
				target = raw
			}
			break
		}
	}
	if target != "" {
		summary += ": " + target
	}
	return chatSanitize(summary)
}

func chatBuildPreview(ctx context.Context, exec *tools.Executor, principal auth.Principal, scopes []tools.Scope, tool tools.Tool, raw json.RawMessage) (chatPreview, error) {
	args, err := tools.DecodeArguments(raw)
	if err != nil {
		return chatPreview{}, err
	}
	if err := chatCheckPreviewSize("", args); err != nil {
		return chatPreview{}, err
	}
	res := chatNewResolver(ctx, exec, principal, scopes)
	res.loadForArgs(args)

	out := chatPreview{Changes: []api.AssistantActionChange{}}
	out.Summary = chatTargetSummary(tool, args, res)
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	covered := map[string]bool{}

	if tool.Name == "update_issue" {
		issueKey, _ := args["issue"].(string)
		res.loadIssue(issueKey)
		issue := res.issueData[issueKey]
		if changes, ok := args["changes"].([]any); ok {
			for _, item := range changes {
				changeMap, _ := item.(map[string]any)
				if changeMap == nil {
					continue
				}
				field, _ := changeMap["field"].(string)
				if field == "" {
					continue
				}
				after := chatFormatValue(field, changeMap["value"], res)
				change := api.AssistantActionChange{Label: chatFieldLabel(field), After: chatStringPtr(after)}
				if issue != nil {
					if beforeVal, ok := chatIssueField(issue, field); ok {
						before := chatFormatValue(field, beforeVal, res)
						change.Before = chatStringPtr(before)
					}
				}
				out.Changes = append(out.Changes, change)
			}
			// The rows above say everything once the current values are known.
			covered["changes"] = issue != nil
		}
		if description, ok := args["description"].(string); ok {
			change := api.AssistantActionChange{Label: "Description", After: chatStringPtr(chatSanitize(description))}
			if issue != nil {
				if beforeVal, ok := chatIssueField(issue, "description"); ok {
					change.Before = chatStringPtr(chatFormatValue("description", beforeVal, res))
				}
			}
			out.Changes = append(out.Changes, change)
			covered["description"] = true
		}
		if estimate, ok := args["estimateMinutes"]; ok {
			change := api.AssistantActionChange{Label: "Estimate minutes", After: chatStringPtr(chatFormatValue("estimateMinutes", estimate, res))}
			if issue != nil {
				if work, err := chatReadTool(ctx, exec, principal, scopes, "get_issue_activity", map[string]any{"kind": "worklogs", "issue": issueKey, "limit": 1}); err == nil {
					if wm, _ := work.(map[string]any); wm != nil {
						change.Before = chatStringPtr(chatFormatValue("estimateMinutes", wm["estimateMinutes"], res))
					}
				}
			}
			out.Changes = append(out.Changes, change)
			covered["estimateMinutes"] = true
		}
		if add, ok := args["addLabelIds"]; ok {
			change := api.AssistantActionChange{Label: "Add labels", After: chatStringPtr(chatFormatValue("addLabelIds", add, res))}
			if issue != nil {
				if beforeVal, ok := chatIssueField(issue, "labels"); ok {
					change.Before = chatStringPtr(chatFormatValue("labelIds", beforeVal, res))
				}
			}
			out.Changes = append(out.Changes, change)
			covered["addLabelIds"] = true
		}
		if remove, ok := args["removeLabelIds"]; ok {
			change := api.AssistantActionChange{Label: "Remove labels", After: chatStringPtr(chatFormatValue("removeLabelIds", remove, res))}
			if issue != nil {
				if beforeVal, ok := chatIssueField(issue, "labels"); ok {
					change.Before = chatStringPtr(chatFormatValue("labelIds", beforeVal, res))
				}
			}
			out.Changes = append(out.Changes, change)
			covered["removeLabelIds"] = true
		}
	}

	if tool.Name == "save_doc" {
		if action, _ := args["action"].(string); action == "save" {
			docID, _ := args["docId"].(string)
			res.loadDoc(docID)
			detail := res.docData[docID]
			if title, ok := args["title"].(string); ok {
				change := api.AssistantActionChange{Label: "Title", After: chatStringPtr(chatSanitize(title))}
				if detail != nil {
					if page, _ := detail["page"].(map[string]any); page != nil {
						if before, ok := page["title"].(string); ok {
							change.Before = chatStringPtr(chatSanitize(before))
						}
					}
				}
				out.Changes = append(out.Changes, change)
				covered["title"] = true
			}
			if text, ok := args["text"].(string); ok {
				change := api.AssistantActionChange{Label: "Text", After: chatStringPtr(chatSanitize(text))}
				if detail != nil {
					if before, ok := detail["body"].(string); ok {
						change.Before = chatStringPtr(chatSanitize(before))
					}
				}
				out.Changes = append(out.Changes, change)
				covered["text"] = true
			}
		}
	}

	for _, key := range keys {
		if covered[key] {
			continue
		}
		value := chatFormatValue(key, args[key], res)
		out.Changes = append(out.Changes, api.AssistantActionChange{Label: chatFieldLabel(key), After: chatStringPtr(value)})
	}
	return out, nil
}

func chatIssueField(issue map[string]any, field string) (any, bool) {
	switch field {
	case "assigneeId":
		if person, ok := issue["assignee"].(map[string]any); ok {
			return person["id"], true
		}
		return nil, true
	case "reporterId":
		if person, ok := issue["reporter"].(map[string]any); ok {
			return person["id"], true
		}
		return nil, true
	case "parentId":
		if parent, ok := issue["parent"].(map[string]any); ok {
			return parent["id"], true
		}
		return nil, true
	case "releaseId":
		if release, ok := issue["release"].(map[string]any); ok {
			return release["id"], true
		}
		return nil, true
	case "description":
		if body, ok := issue["body"].(string); ok {
			return body, true
		}
		if desc, ok := issue["description"].(string); ok {
			return desc, true
		}
		return "", true
	case "labels":
		labels, _ := issue["labels"].([]any)
		ids := make([]any, 0, len(labels))
		for _, item := range labels {
			label, _ := item.(map[string]any)
			if id, ok := label["id"].(string); ok && id != "" {
				ids = append(ids, id)
			}
		}
		return ids, true
	default:
		if value, ok := issue[field]; ok {
			return value, true
		}
		return nil, false
	}
}

func chatUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func chatIssueKey(s string) bool {
	project, number, ok := strings.Cut(s, "-")
	if !ok || number == "" || number[0] < '1' || number[0] > '9' {
		return false
	}
	for _, r := range number {
		if r < '0' || r > '9' {
			return false
		}
	}
	if len(number) > 10 {
		return false
	}
	return chatProjectKey(project)
}

func chatProjectKey(s string) bool {
	if len(s) < 2 || len(s) > 10 || !(s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') {
		return false
	}
	for _, r := range s[1:] {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
