package issues

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"still/internal/api"
	"still/internal/change"
	"still/internal/reports"
)

func burndownQuery(raw string) (reports.Query, error) {
	q := reports.Query{Unit: api.BurnPoints}
	v, err := url.ParseQuery(raw)
	invalid := change.Invalid("Use points or issues, a YYYY-MM-DD date and a positive event sequence.")
	if err != nil {
		return q, invalid
	}
	for k, values := range v {
		if len(values) != 1 {
			return q, invalid
		}
		s := values[0]
		switch k {
		case "unit":
			q.Unit = api.BurndownUnit(s)
			if !q.Unit.Valid() {
				return q, invalid
			}
		case "from":
			if _, err := date(&s); err != nil {
				return q, err
			}
			q.From = s
		case "beforeSeq":
			n, err := strconv.ParseUint(s, 10, 63)
			if err != nil || n == 0 {
				return q, invalid
			}
			q.BeforeSeq = int64(n)
		default:
			return q, invalid
		}
	}
	return q, nil
}

func (h handler) burndown(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		if !change.ValidID(id) {
			return nil, change.NotFound
		}
		var snapshot reports.Snapshot
		err := tx.DB().QueryRow(ctx, `SELECT s.project_id,p.revision,s.event_seq,statement_timestamp()
			FROM sprints s JOIN projects p ON p.workspace_id=s.workspace_id AND p.id=s.project_id
			WHERE s.workspace_id=$1 AND s.id=$2`, tx.Actor.WorkspaceID, id).
			Scan(&snapshot.ProjectID, &snapshot.Revision, &snapshot.LastSeq, &snapshot.At)
		if err != nil {
			return nil, err
		}
		tx.ProjectID = snapshot.ProjectID
		if err := tx.Check(ctx, tx.ProjectID, "project.read"); err != nil {
			return nil, err
		}
		q, err := burndownQuery(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		snapshot.Sprint, err = configuredSprint(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		plan, err := reports.Prepare(snapshot, q)
		if err != nil {
			return nil, err
		}

		var key string
		if h.cache != nil {
			key = fmt.Sprintf("still:v1:w:%s:p:%s:r:%d:burndown:%s:%s:%s:%s:from:%s:before:%d", tx.Actor.WorkspaceID,
				tx.ProjectID, snapshot.Revision, snapshot.Sprint.Id, q.Unit, plan.AsOf(), plan.State(), q.From, q.BeforeSeq)
			var cached api.BurndownReport
			if h.cache.Get(ctx, key, &cached) && plan.Accepts(cached) {
				return cached, nil
			}
		}
		out, err := readBurndown(ctx, tx, snapshot, plan)
		if err == nil && h.cache != nil {
			h.cache.Set(ctx, key, out)
		}
		return out, err
	})
}

func readBurndown(ctx context.Context, tx *change.Tx, snapshot reports.Snapshot, plan reports.Plan) (api.BurndownReport, error) {
	var initial reports.Scope
	ws, project, sprint := tx.Actor.WorkspaceID, tx.ProjectID, snapshot.Sprint.Id
	switch plan.State() {
	case api.BurnUntracked:
		return plan.Calculate(initial, nil), nil
	case api.BurnPlanned, api.BurnScheduled:
		err := tx.DB().QueryRow(ctx, `SELECT count(*),coalesce(sum(points),0) FROM issues
			WHERE project_id=$1 AND sprint_id=$2 AND deleted_at IS NULL AND type IN ('story','task','bug')`, project, sprint).
			Scan(&initial.Issues, &initial.Points)
		return plan.Calculate(initial, nil), err
	}

	// Read only the three values relevant to the starting tallies. Neither
	// baseline size nor event count determines the Go projection's size.
	base, err := tx.DB().Query(ctx, `SELECT state->>'type',(state->>'points')::integer,(state->>'done')::boolean
		FROM sprint_baseline WHERE workspace_id=$1 AND project_id=$2 AND sprint_id=$3`, ws, project, sprint)
	if err != nil {
		return api.BurndownReport{}, err
	}
	defer base.Close()
	for base.Next() {
		var card reports.State
		if err := base.Scan(&card.Type, &card.Points, &card.Done); err != nil {
			return api.BurndownReport{}, err
		}
		initial.Include(&card)
	}
	if err := base.Err(); err != nil {
		return api.BurndownReport{}, err
	}

	// Only link availability depends on live data. Require the saved ID and
	// key to still identify this issue in this project, including after restore.
	rows, err := tx.DB().Query(ctx, `SELECT e.seq,e.occurred_at,e.source,e.action,e.before_state,e.after_state,
		EXISTS (SELECT FROM issues i JOIN projects p ON p.id=i.project_id
			WHERE i.project_id=e.project_id AND i.id=e.issue_id AND i.deleted_at IS NULL
			AND i.id::text=(coalesce(e.after_state,e.before_state)->>'id')
			AND p.key||'-'||i.number=(coalesce(e.after_state,e.before_state)->>'key'))
		FROM sprint_events e WHERE e.workspace_id=$1 AND e.project_id=$2 AND e.sprint_id=$3
		AND e.seq<=$4 ORDER BY e.seq`, ws, project, sprint, snapshot.LastSeq)
	if err != nil {
		return api.BurndownReport{}, err
	}
	defer rows.Close()
	changes := func(yield func(reports.Event) bool) {
		for rows.Next() {
			var e reports.Event
			err = rows.Scan(&e.Seq, &e.At, &e.Source, &e.Action, &e.Before, &e.After, &e.Available)
			if err != nil || !yield(e) {
				return
			}
		}
		err = rows.Err()
	}
	out := plan.Calculate(initial, changes)
	return out, err
}
