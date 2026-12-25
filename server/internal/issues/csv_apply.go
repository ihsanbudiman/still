package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func (p *csvPlan) insert(ctx context.Context, tx *change.Tx) error {
	if err := p.insertNames(ctx, tx); err != nil {
		return err
	}
	var activate *api.Sprint
	for _, key := range slices.Sorted(maps.Keys(p.sprints)) {
		s := p.sprints[key]
		if s.Id != "" {
			continue
		}
		state := s.State
		// Record creation before starting a new sprint, so its initial
		// scope is a baseline, not both a baseline and a set of additions.
		if state == api.SprintActive {
			state = api.SprintPlanned
			activate = &s
		}
		err := tx.DB().QueryRow(ctx, `INSERT INTO sprints(workspace_id,project_id,name,state,start_date,end_date,timezone,non_working_days,
			tracking,started_at,baseline_at,completed_at) VALUES($1,$2,$3,$4,$5::text::date,$6::text::date,$7,$8,$9,$10,$11,$12) RETURNING id`,
			tx.Actor.WorkspaceID, tx.ProjectID, s.Name, state, s.StartDate, s.EndDate, s.Timezone, s.NonWorkingDays, s.Tracking, s.StartedAt, s.BaselineAt, s.CompletedAt).Scan(&s.Id)
		if err != nil {
			return nameConflict(err)
		}
		p.sprints[key] = s
	}
	first, err := position(ctx, tx, nil, len(p.rows))
	if err != nil {
		return err
	}
	ids := make(map[string]string, len(p.rows))
	events := make([]change.Transition, 0, len(p.rows))
	var edits []labelEdit
	var estimated []string
	var minutes []int
	for j := 0; j < len(p.rows); {
		// Keep expanded rich text bounded and insert parents in previous
		// statements so their database-generated IDs are available.
		end := j + 1
		for end < len(p.rows) && end-j < 64 && p.rows[end].level() == p.rows[j].level() {
			end++
		}
		group := p.rows[j:end]
		for _, r := range group {
			i := &r.issue
			i.WorkspaceID, i.ProjectID, i.Rank = tx.Actor.WorkspaceID, tx.ProjectID, first
			first += rankGap
			if i.ParentID == nil && r.parent != "" {
				id := ids[r.parent]
				if id == "" {
					return errors.New("unresolved CSV parent")
				}
				i.ParentID = &id
			}
			if name := r.values["release"]; name != "" {
				id := p.releases[name]
				i.ReleaseID = &id
			}
			if name := r.values["sprint"]; name != "" {
				id := p.sprints[strings.ToLower(name)].Id
				i.SprintID = &id
			}
		}
		if err := insertCSVGroup(ctx, tx, group); err != nil {
			return err
		}
		for _, r := range group {
			i := &r.issue
			ids[r.values["key"]] = i.ID
			i.Body = nil // History references the immutable version saved with the issue.
			events = append(events, change.Transition{After: *i})
			if len(r.labels) > 0 {
				edit := labelEdit{Issue: i.ID}
				// Multiple spellings can resolve to the same project label.
				for _, name := range r.labels {
					if id := p.labels[name]; !slices.Contains(edit.Add, id) {
						edit.Add = append(edit.Add, id)
					}
				}
				edits = append(edits, edit)
			}
			if r.minutes != nil {
				estimated = append(estimated, i.ID)
				minutes = append(minutes, *r.minutes)
			}
		}
		j = end
	}
	if len(estimated) > 0 {
		_, err = tx.DB().Exec(ctx, `INSERT INTO issue_estimates(project_id,issue_id,minutes)
			SELECT $1,id,n FROM unnest($2::text[]::uuid[],$3::integer[]) x(id,n)`, tx.ProjectID, estimated, minutes)
		if err != nil {
			return err
		}
	}
	if err := updateLabels(ctx, tx, events, edits); err != nil {
		return err
	}
	if err := tx.Record(ctx, "import", "create", events...); err != nil {
		return err
	}
	if activate != nil {
		var now time.Time
		if err := tx.DB().QueryRow(ctx, `SELECT statement_timestamp()`).Scan(&now); err != nil {
			return err
		}
		s, err := prepareSprint(nil, api.SprintFields{Name: activate.Name, StartDate: activate.StartDate, EndDate: activate.EndDate,
			Timezone: activate.Timezone, NonWorkingDays: activate.NonWorkingDays}, true, now)
		if err != nil {
			return err
		}
		_, err = tx.DB().Exec(ctx, `UPDATE sprints SET state='active',started_at=$3,baseline_at=$4 WHERE project_id=$1 AND id=$2`, tx.ProjectID, activate.Id, now, s.BaselineAt)
		if err != nil {
			return err
		}
		if err := tx.CaptureSprintBaseline(ctx, activate.Id, now); err != nil {
			return err
		}
	}
	_, err = tx.DB().Exec(ctx, `UPDATE projects SET next_issue_no=greatest(next_issue_no,$2) WHERE id=$1`, tx.ProjectID, p.maxNumber+1)
	if err != nil {
		return err
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,after_state)
		VALUES($1,$2,$3,$7,'transfer','csv.import',$4,$5,$6)`, tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID, p.key,
		fmt.Sprintf("Imported %d issues from CSV", p.Counts.Issues), p.Counts, change.Source(ctx, "import"))
	return err
}

// Use the database's own case folding for both lookup and insertion. Prefer
// an existing spelling, otherwise choose one deterministically per batch.
func (p *csvPlan) insertNames(ctx context.Context, tx *change.Tx) error {
	created := false
	for _, set := range []struct {
		table string
		names map[string]string
	}{{"labels", p.labels}, {"releases", p.releases}} {
		var missing []string
		for name, id := range set.names {
			if id == "" {
				missing = append(missing, name)
			}
		}
		if len(missing) == 0 {
			continue
		}
		_, err := tx.DB().Exec(ctx, `INSERT INTO `+set.table+` (workspace_id,project_id,name,created_by)
			SELECT DISTINCT ON(lower(name)) $1,$2,name,$3 FROM unnest($4::text[]) x(name) ORDER BY lower(name),name`,
			tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID, missing)
		if err != nil {
			return err
		}
		created = true
	}
	if created {
		return p.resolveNames(ctx, tx)
	}
	return nil
}

func insertCSVGroup(ctx context.Context, tx *change.Tx, group []*csvItem) error {
	type document struct {
		store.Issue
		ID   string          `json:"id,omitempty"` // generated by PostgreSQL, never an empty UUID
		Body json.RawMessage `json:"body"`
	}
	input := make([]document, len(group))
	byNumber := make(map[int64]*store.Issue, len(group))
	for j, r := range group {
		input[j] = document{Issue: r.issue, Body: r.issue.Body}
		byNumber[r.issue.Number] = &r.issue
	}
	rows, err := tx.DB().Query(ctx, `INSERT INTO issues(workspace_id,project_id,number,title,description,type,priority,
		column_id,assignee_id,reporter_id,rank,body,parent_id,start_date,due_date,points,release_id,flagged,sprint_id,
		done_at,created_at,updated_at)
		SELECT i.workspace_id,i.project_id,i.number,i.title,i.description,i.type,i.priority,i.column_id,i.assignee_id,
			i.reporter_id,i.rank,i.body,i.parent_id,i.start_date,i.due_date,i.points,i.release_id,i.flagged,i.sprint_id,
			CASE WHEN c.category='done' THEN statement_timestamp() END,statement_timestamp(),statement_timestamp()
		FROM jsonb_populate_recordset(NULL::issues,$2::jsonb) i
		JOIN columns c ON c.project_id=$1 AND c.id=i.column_id WHERE i.project_id=$1 ORDER BY i.rank
		RETURNING number,id,position_version,body_version,done_at,created_at,updated_at`, tx.ProjectID, input)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var saved store.Issue
		if err := rows.Scan(&saved.Number, &saved.ID, &saved.PositionVersion, &saved.BodyVersion, &saved.DoneAt, &saved.CreatedAt, &saved.UpdatedAt); err != nil {
			return err
		}
		i := byNumber[saved.Number]
		if i == nil {
			return errors.New("unexpected CSV issue")
		}
		i.ID, i.PositionVersion, i.BodyVersion = saved.ID, saved.PositionVersion, saved.BodyVersion
		i.DoneAt, i.CreatedAt, i.UpdatedAt = saved.DoneAt, saved.CreatedAt, saved.UpdatedAt
		delete(byNumber, saved.Number)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(byNumber) != 0 {
		return errors.New("incomplete CSV issue insert")
	}
	return nil
}
