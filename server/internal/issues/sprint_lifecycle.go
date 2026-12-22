package issues

import (
	"context"
	"net/http"
	"time"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
)

func (h handler) registerSprints(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/projects/{key}/sprints", auth.Require(h.pool, h.createSprint))
	mux.HandleFunc("PUT /api/v1/projects/{key}/sprints/{id}", auth.Require(h.pool, h.updateSprint))
	mux.HandleFunc("DELETE /api/v1/projects/{key}/sprints/{id}", auth.Require(h.pool, h.deleteSprint))
	mux.HandleFunc("POST /api/v1/sprints/{id}/start", auth.Require(h.pool, h.startSprint))
	mux.HandleFunc("POST /api/v1/sprints/{id}/complete", auth.Require(h.pool, h.completeSprint))
}

func (h handler) writeSprint(w http.ResponseWriter, r *http.Request, m change.Mutation) {
	m.Permission = "sprint.manage"
	if key := r.PathValue("key"); key != "" {
		// The project outlives a deleted plan, so its DELETE remains replayable.
		m.Resolve = projects.ResolveByKey(key)
	} else {
		m.Resolve = func(ctx context.Context, tx *change.Tx) (string, error) {
			id := r.PathValue("id")
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			var project string
			err := tx.DB().QueryRow(ctx, `SELECT project_id FROM sprints WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id).Scan(&project)
			return project, err
		}
	}
	if r.Method != http.MethodDelete {
		m.CheckReplay = checkSprintReplay
	}
	change.Write(w, r, h.pool, m)
}

// Called only in Apply, after authorization and the project lock. Transaction
// start time could predate a competing write or the scheduled baseline.
func sprintForEdit(ctx context.Context, tx *change.Tx, id string, version int64, revision *int64) (api.Sprint, time.Time, error) {
	var now time.Time
	s, err := configuredSprint(ctx, tx, id)
	if err != nil {
		return s, now, err
	}
	if version < 1 || revision != nil && *revision < 1 {
		return s, now, change.Invalid("Provide the sprint version and required project revision.")
	}
	if version != s.Version {
		return s, now, change.Conflict("sprint_changed", "The sprint changed. Refresh and try again.")
	}
	var current int64
	err = tx.DB().QueryRow(ctx, `SELECT revision,statement_timestamp() FROM projects WHERE id=$1`, tx.ProjectID).Scan(&current, &now)
	if err == nil && revision != nil && *revision != current {
		return s, now, change.Conflict("impact_changed", "The project changed. Review the sprint impact again.")
	}
	return s, now.UTC(), err
}

func (h handler) createSprint(w http.ResponseWriter, r *http.Request) {
	var in api.SprintFields
	h.writeSprint(w, r, change.Mutation{
		Input: &in, Status: http.StatusCreated, Nullable: []string{"startDate", "endDate"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			s, err := prepareSprint(nil, in, false, time.Time{})
			if err != nil {
				return nil, err
			}
			err = tx.DB().QueryRow(ctx, `INSERT INTO sprints(workspace_id,project_id,name,goal,start_date,end_date,timezone,non_working_days)
                VALUES ($1,$2,$3,$4,$5::text::date,$6::text::date,$7,$8) RETURNING id,state,version,tracking`,
				tx.Actor.WorkspaceID, tx.ProjectID, s.Name, s.Goal, s.StartDate, s.EndDate, s.Timezone, s.NonWorkingDays).Scan(&s.Id, &s.State, &s.Version, &s.Tracking)
			if err != nil {
				return nil, nameConflict(err)
			}
			return s, auditConfiguration(ctx, tx, "sprint.create", nil, s)
		},
	})
}

func (h handler) updateSprint(w http.ResponseWriter, r *http.Request) {
	var in api.SprintUpdate
	h.writeSprint(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK, Nullable: []string{"startDate", "endDate"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			fields := api.SprintFields{Name: in.Name, Goal: in.Goal, StartDate: in.StartDate, EndDate: in.EndDate, Timezone: in.Timezone, NonWorkingDays: in.NonWorkingDays}
			return saveSprint(ctx, tx, r.PathValue("id"), fields, in.ExpectedVersion, nil)
		},
	})
}

func (h handler) startSprint(w http.ResponseWriter, r *http.Request) {
	var in api.SprintStart
	h.writeSprint(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK, Nullable: []string{"startDate", "endDate"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			fields := api.SprintFields{Name: in.Name, Goal: in.Goal, StartDate: in.StartDate, EndDate: in.EndDate, Timezone: in.Timezone, NonWorkingDays: in.NonWorkingDays}
			return saveSprint(ctx, tx, r.PathValue("id"), fields, in.ExpectedVersion, &in.ExpectedProjectRevision)
		},
	})
}

// A start is one versioned schedule edit with an additional impact check.
func saveSprint(ctx context.Context, tx *change.Tx, id string, fields api.SprintFields, version int64, startRevision *int64) (any, error) {
	before, now, err := sprintForEdit(ctx, tx, id, version, startRevision)
	if err != nil {
		return nil, err
	}
	starting := startRevision != nil
	s, err := prepareSprint(&before, fields, starting, now)
	if err != nil {
		return nil, err
	}
	action := "sprint.update"
	if starting {
		action = "sprint.start"
		var busy bool
		err = tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM sprints WHERE project_id=$1 AND state='active')`, tx.ProjectID).Scan(&busy)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, change.Conflict("active_sprint", "Complete the active sprint first.")
		}
	}
	err = tx.DB().QueryRow(ctx, `UPDATE sprints SET name=$3,goal=$4,start_date=$5::text::date,end_date=$6::text::date,
        timezone=$7,non_working_days=$8,state=$9,started_at=$10,baseline_at=$11,version=version+1
        WHERE project_id=$1 AND id=$2 RETURNING version`, tx.ProjectID, s.Id, s.Name, s.Goal, s.StartDate, s.EndDate,
		s.Timezone, s.NonWorkingDays, s.State, s.StartedAt, s.BaselineAt).Scan(&s.Version)
	if err != nil {
		return nil, nameConflict(err)
	}
	if starting {
		// Capture rejects an empty baseline; the state change rolls back too.
		if err := tx.CaptureSprintBaseline(ctx, s.Id, now); err != nil {
			return nil, err
		}
	}
	return s, auditConfiguration(ctx, tx, action, before, s)
}

func (h handler) completeSprint(w http.ResponseWriter, r *http.Request) {
	var in api.SprintComplete
	h.writeSprint(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK, Nullable: []string{"carryToSprintId"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, now, err := sprintForEdit(ctx, tx, r.PathValue("id"), in.ExpectedVersion, &in.ExpectedProjectRevision)
			if err != nil {
				return nil, err
			}
			if before.State != api.SprintActive || now.Before(*before.BaselineAt) {
				return nil, change.Conflict("sprint_state", "Only an effective active sprint can be completed.")
			}
			var destination *string
			if in.CarryToSprintId != nil {
				to, err := configuredSprint(ctx, tx, *in.CarryToSprintId)
				if err != nil {
					return nil, err
				}
				if to.State != api.SprintPlanned {
					return nil, change.Conflict("sprint_state", "Choose a planned sprint or the backlog.")
				}
				destination = &to.Id
			}
			// Freeze the report before Record sees any derived transfers.
			after := before
			err = tx.DB().QueryRow(ctx, `UPDATE sprints SET state='completed',completed_at=$3,version=version+1
                WHERE project_id=$1 AND id=$2 RETURNING version,state`, tx.ProjectID, before.Id, now).Scan(&after.Version, &after.State)
			if err != nil {
				return nil, err
			}
			after.CompletedAt = &now
			count, err := transferSprint(ctx, tx, before, destination, now)
			if err != nil {
				return nil, err
			}
			audit := struct {
				api.Sprint
				CarryToSprintID *string `json:"carryToSprintId"`
				AffectedCount   int     `json:"affectedCount"`
			}{after, destination, count}
			return after, auditConfiguration(ctx, tx, "sprint.complete", before, audit)
		},
	})
}

func (h handler) deleteSprint(w http.ResponseWriter, r *http.Request) {
	var in api.SprintDelete
	h.writeSprint(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, now, err := sprintForEdit(ctx, tx, r.PathValue("id"), in.ExpectedVersion, &in.ExpectedProjectRevision)
			if err != nil {
				return nil, err
			}
			if before.State != api.SprintPlanned {
				return nil, change.Conflict("sprint_state", "Only planned sprints can be removed.")
			}
			// Capture the old name in history before removing its directory entry.
			count, err := transferSprint(ctx, tx, before, nil, now)
			if err != nil {
				return nil, err
			}
			if _, err := tx.DB().Exec(ctx, `DELETE FROM sprints WHERE project_id=$1 AND id=$2`, tx.ProjectID, before.Id); err != nil {
				return nil, err
			}
			return api.BatchResult{AffectedCount: count}, auditConfiguration(ctx, tx, "sprint.delete", before, nil)
		},
	})
}
