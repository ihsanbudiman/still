package issues

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

// Called once for a read-only preview, or on a freshly parsed plan under
// the write lock. Never trust a client-supplied identifier as a resolution.
func (p *csvPlan) resolve(ctx context.Context, tx *change.Tx, statuses []api.CsvStatus) error {
	var zone string
	err := tx.DB().QueryRow(ctx, `SELECT p.revision,w.timezone FROM projects p JOIN workspaces w ON w.id=p.workspace_id
		WHERE p.id=$1 AND p.workspace_id=$2 AND p.key=$3`, tx.ProjectID, tx.Actor.WorkspaceID, p.key).Scan(&p.Revision, &zone)
	if err != nil {
		return err
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return err
	}
	p.resolveStatus(columns, statuses)
	if err := p.resolveTree(ctx, tx); err != nil {
		return err
	}
	if err := p.resolvePeople(ctx, tx); err != nil {
		return err
	}
	if err := p.resolveNames(ctx, tx); err != nil {
		return err
	}
	if err := p.resolveSprints(ctx, tx, zone); err != nil {
		return err
	}

	// Valid edges always lead to a lower level. Preserve file order within each level.
	slices.SortStableFunc(p.rows, func(a, b *csvItem) int { return cmp.Compare(a.level(), b.level()) })
	var fields []string
	for _, c := range p.Columns {
		fields = append(fields, c.Field)
	}
	colNames := make(map[string]string)
	for _, c := range columns {
		colNames[c.ID] = c.Name
	}
	type resolved struct {
		Reporter, Column string
		Assignee, Parent *string
		Done             bool
	}
	identities := make([]resolved, 0, len(p.rows))
	for _, r := range p.rows {
		i := r.issue
		identities = append(identities, resolved{i.ReporterID, i.ColumnID, i.AssigneeID, i.ParentID, r.done})
		if len(p.Sample) < csvMaxSample {
			p.Sample = append(p.Sample, api.CsvSample{Key: csvShort(r.values["key"]), Type: csvShort(i.Type), Parent: csvShort(r.parent), Summary: csvShort(i.Title), Status: colNames[i.ColumnID]})
		}
	}
	p.PreviewId = csvDigest("import", tx.ProjectID, p.Revision, p.fileHash, fields, p.Statuses, identities, p.sprints, p.labels, p.releases, p.Errors)
	return nil
}

func (p *csvPlan) resolveStatus(columns []store.Column, supplied []api.CsvStatus) {
	byID, byName := make(map[string]store.Column), make(map[string]string)
	var fallback store.Column
	for _, c := range columns {
		// Columns are in workflow order, not grouped by category.
		if fallback.ID == "" && c.Category != "done" {
			fallback = c
		}
		byID[c.ID] = c
		if _, ok := byName[c.Name]; ok {
			byName[c.Name] = ""
		} else {
			byName[c.Name] = c.ID
		}
	}
	mapped := make(map[string]string)
	for _, s := range supplied {
		if _, ok := mapped[s.Status]; ok {
			p.invalid(1, "status", "Map each status once.")
		}
		mapped[s.Status] = strings.ToLower(s.ColumnId)
	}
	used := make(map[string]bool)
	warned := false
	for _, r := range p.rows {
		c := fallback
		if s := r.values["status"]; s != "" {
			if !validName(s, 100) || !used[s] && len(used) >= csvMaxStatuses {
				p.invalid(r.line, "status", "Use at most 128 statuses, each up to 100 characters.")
				continue
			}
			id, ok := mapped[s]
			if !ok {
				id = byName[s]
			}
			c = byID[id]
			if !used[s] {
				p.Statuses = append(p.Statuses, api.CsvStatus{Status: s, ColumnId: c.ID})
				used[s] = true
			}
			if c.ID == "" {
				p.invalid(r.line, "status", "Map this status to a column in this project.")
			}
		} else if c.ID == "" {
			p.invalid(r.line, "status", "No non-done column is available. Provide a status or add a non-done workflow column.")
		} else if !warned {
			p.diagnostic("warning", r.line, "Status", "Missing statuses will default to “"+c.Name+"”, the first non-done workflow column.")
			warned = true
		}
		r.issue.ColumnID = c.ID
		r.done = c.Category == "done"
	}
	for _, s := range supplied {
		if !used[s.Status] {
			p.invalid(1, "status", "Remove the mapping for a status not present in the file.")
		}
	}
}

func (r *csvItem) level() int {
	switch r.issue.Type {
	case "epic":
		return 0
	case "subtask":
		return 2
	}
	return 1
}

func (p *csvPlan) resolveTree(ctx context.Context, tx *change.Tx) error {
	keys := make(map[string]string)
	ids := make(map[string]string)
	var numbers []int64
	for _, r := range p.rows {
		if r.issue.Number == 0 {
			continue
		} // invalid keys must not become parent aliases
		k := r.values["key"]
		if _, ok := keys[k]; ok {
			p.invalid(r.line, "key", "Duplicate issue key in this file.")
		}
		keys[k] = r.issue.Type
		numbers = append(numbers, r.issue.Number)
		p.maxNumber = max(p.maxNumber, r.issue.Number)
		if id := r.values["id"]; id != "" {
			if _, ok := ids[id]; ok {
				p.invalid(r.line, "id", "Duplicate source issue ID.")
			}
			if csvNumber(id, p.key) != 0 && k != id {
				p.invalid(r.line, "id", "Source ID is ambiguous with a project key.")
			}
			ids[id] = k
		}
	}
	for _, r := range p.rows {
		for _, f := range []string{"parent", "parentKey", "epic"} {
			ref := r.values[f]
			if ref == "" {
				continue
			}
			if k, ok := ids[ref]; ok && f != "parentKey" {
				ref = k
			}
			if n := csvNumber(ref, p.key); n != 0 {
				numbers = append(numbers, n)
			} else {
				p.invalid(r.line, f, "Use a key in this project or an issue ID from this file.")
				continue
			}
			if r.parent != "" && ref != r.parent {
				p.invalid(r.line, f, "Parent and epic references disagree.")
			}
			r.parent = ref
		}
	}
	type parent struct {
		id, kind string
		deleted  bool
	}
	existing := make(map[int64]parent)
	rows, err := tx.DB().Query(ctx, `SELECT number,id,type,deleted_at IS NOT NULL FROM issues
		WHERE project_id=$1 AND number=ANY($2::bigint[])`, tx.ProjectID, numbers)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		var par parent
		if err := rows.Scan(&n, &par.id, &par.kind, &par.deleted); err != nil {
			return err
		}
		existing[n] = par
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range p.rows {
		if _, ok := existing[r.issue.Number]; ok {
			p.invalid(r.line, "key", "This project already uses that key, including deleted issues. No issues will be overwritten.")
		}
		if r.parent == "" {
			if r.issue.Type == "subtask" {
				p.invalid(r.line, "parent", "A sub-task requires a parent story, task or bug.")
			}
			continue
		}
		kind, uploaded := keys[r.parent]
		if !uploaded {
			par, ok := existing[csvNumber(r.parent, p.key)]
			if !ok || par.deleted {
				p.invalid(r.line, "parent", "Parent not found in this file or live project.")
				continue
			}
			r.issue.ParentID = &par.id
			kind = par.kind
		}
		if r.values["epic"] != "" && kind != "epic" || !(boardCard(r.issue.Type) && kind == "epic" || r.issue.Type == "subtask" && boardCard(kind)) {
			p.invalid(r.line, "parent", "Epics must be roots. Stories, tasks and bugs may belong to an epic; sub-tasks belong to a story, task or bug.")
		}
	}
	return nil
}

func (p *csvPlan) resolvePeople(ctx context.Context, tx *change.Tx) error {
	people, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: tx.ProjectID})
	if err != nil {
		return err
	}
	var ids []string
	lookup := make(map[string]string)
	add := func(ref, id string) {
		ref = strings.ToLower(ref)
		if old, ok := lookup[ref]; ok && old != id {
			lookup[ref] = ""
		} else {
			lookup[ref] = id
		}
	}
	for _, user := range people {
		ids = append(ids, user.ID)
		add(user.Name, user.ID)
	}
	rows, err := tx.DB().Query(ctx, `SELECT id,email FROM users WHERE id=ANY($1::text[]::uuid[])`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			return err
		}
		add(email, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		lookup[id] = id
	}
	used := make(map[string]bool)
	for _, r := range p.rows {
		r.issue.ReporterID = tx.Actor.UserID
		for _, field := range []string{"assignee", "reporter"} {
			ref := r.values[field]
			if ref == "" {
				continue
			}
			id := lookup[strings.ToLower(ref)]
			if id == "" {
				p.invalid(r.line, field, "Use a unique name, email or ID of an active person with project access.")
				continue
			}
			if field == "assignee" {
				r.issue.AssigneeID = &id
			} else {
				r.issue.ReporterID = id
			}
			used[id] = true
		}
	}
	p.Counts.People = len(used)
	return nil
}

func (p *csvPlan) resolveNames(ctx context.Context, tx *change.Tx) error {
	p.labels, p.releases = make(map[string]string), make(map[string]string)
	for _, r := range p.rows {
		for _, name := range r.labels {
			p.labels[name] = ""
		}
		if name := r.values["release"]; name != "" {
			p.releases[name] = ""
		}
	}
	if len(p.labels) > csvMaxRows {
		p.invalid(1, "labels", "Use at most 5,000 distinct labels per file.")
		return nil
	}
	for _, set := range []struct {
		table string
		names map[string]string
	}{{"labels", p.labels}, {"releases", p.releases}} {
		if len(set.names) == 0 {
			continue
		}
		var keys []string
		for name := range set.names {
			keys = append(keys, name)
		}
		rows, err := tx.DB().Query(ctx, `SELECT k.name,t.id FROM unnest($2::text[]) k(name) JOIN `+set.table+` t
			ON t.project_id=$1 AND lower(t.name)=lower(k.name)`, tx.ProjectID, keys)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name, id string
			if err := rows.Scan(&name, &id); err != nil {
				rows.Close()
				return err
			}
			set.names[name] = id
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}
