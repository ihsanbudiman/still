// Package issues exposes board and issue APIs.
package issues

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/cache"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

type handler struct {
	pool   *pgxpool.Pool
	cache  cache.Store
	agents *agents.Service // Without it, a mention of an agent is only text.
}

func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	RegisterWithCache(mux, pool, nil)
}

func RegisterWithCache(mux *http.ServeMux, pool *pgxpool.Pool, c cache.Store) {
	RegisterWithServices(mux, pool, c, nil)
}

// RegisterWithServices also lets a comment that mentions an agent start it.
func RegisterWithServices(mux *http.ServeMux, pool *pgxpool.Pool, c cache.Store, a *agents.Service) {
	h := handler{pool: pool, cache: c, agents: a}
	h.registerDiscovery(mux)
	h.registerBoards(mux)
	h.registerSprints(mux)
	h.registerCollaboration(mux)
	mux.HandleFunc("GET /api/v1/sprints/{id}/burndown", auth.Require(pool, h.burndown))
	mux.HandleFunc("GET /api/v1/projects/{key}/timeline", auth.Require(pool, h.timeline))
	mux.HandleFunc("POST /api/v1/issues/{id}/plan", auth.Require(pool, h.planIssue))
	mux.HandleFunc("GET /api/v1/boards/{id}/cards", auth.Require(pool, h.board))
	mux.HandleFunc("GET /api/v1/projects/{key}/issues", auth.Require(pool, h.read))
	mux.HandleFunc("GET /api/v1/projects/{key}/issues/{number}", auth.Require(pool, h.read))
	mux.HandleFunc("POST /api/v1/projects/{key}/issues", auth.Require(pool, h.create))
	mux.HandleFunc("POST /api/v1/issues/{id}/move", auth.Require(pool, h.move))
	mux.HandleFunc("PATCH /api/v1/issues/{id}", auth.Require(pool, h.edit))
	mux.HandleFunc("PUT /api/v1/issues/{id}/body", auth.Require(pool, h.body))
	mux.HandleFunc("POST /api/v1/issues/{id}/duplicate", auth.Require(pool, h.duplicate))
	mux.HandleFunc("DELETE /api/v1/issues/{id}", auth.Require(pool, h.remove))
	mux.HandleFunc("POST /api/v1/delete-batches/{id}/restore", auth.Require(pool, h.restore))
	mux.HandleFunc("POST /api/v1/projects/{key}/issues/bulk", auth.Require(pool, h.bulk))
	mux.HandleFunc("POST /api/v1/projects/{key}/labels", auth.Require(pool, h.label))
	mux.HandleFunc("DELETE /api/v1/projects/{key}/labels/{id}", auth.Require(pool, h.removeLabel))
	mux.HandleFunc("POST /api/v1/projects/{key}/releases", auth.Require(pool, h.release))
	mux.HandleFunc("GET /api/v1/issues/{id}/history", auth.Require(pool, h.history))
	mux.HandleFunc("GET /api/v1/issues/{id}/comments", auth.Require(pool, h.comments))
	mux.HandleFunc("POST /api/v1/issues/{id}/comments", auth.Require(pool, h.addComment))
	mux.HandleFunc("PATCH /api/v1/comments/{id}", auth.Require(pool, h.editComment))
	mux.HandleFunc("DELETE /api/v1/comments/{id}", auth.Require(pool, h.removeComment))
}

func (h handler) read(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		if raw := r.PathValue("number"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 1 {
				return nil, change.NotFound
			}
			return single(ctx, tx, id, n)
		}
		return projectIssues(ctx, tx, id, issueSelection{})
	})
}

type issueSelection struct {
	number int64 // only detail reads include the document
	ids    []string
	board  *api.BoardSummary
}

func summaries(ctx context.Context, tx *change.Tx, projectID string, ids []string) ([]api.Issue, error) {
	if len(ids) == 0 {
		return []api.Issue{}, nil
	}
	return projectIssues(ctx, tx, projectID, issueSelection{ids: ids})
}

func single(ctx context.Context, tx *change.Tx, projectID string, number int64) (api.Issue, error) {
	list, err := projectIssues(ctx, tx, projectID, issueSelection{number: number})
	if err != nil {
		return api.Issue{}, err
	}
	if len(list) == 0 {
		return api.Issue{}, change.NotFound
	}
	i := list[0]
	// Depth is limited to two edges. Fetch all direct references and the
	// extra count for each branch in one query, even for a large epic.
	rows, err := tx.DB().Query(ctx, `SELECT c.id,p.key||'-'||c.number,c.title,c.type,c.column_id,
		coalesce(a.id::text,''),coalesce(a.name,''),
		(SELECT count(*) FROM issues g WHERE g.project_id=c.project_id AND g.parent_id=c.id AND g.deleted_at IS NULL)
		FROM issues c JOIN projects p ON p.id=c.project_id LEFT JOIN users a ON a.id=c.assignee_id
		WHERE c.project_id=$1 AND c.parent_id=$2 AND c.deleted_at IS NULL ORDER BY c.rank`, projectID, i.Id)
	if err != nil {
		return api.Issue{}, err
	}
	descendants := i.ChildCount
	children, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.IssueRef, error) {
		var ref api.IssueRef
		var a api.Person
		var count int
		err := row.Scan(&ref.Id, &ref.Key, &ref.Title, &ref.Type, &ref.ColumnId, &a.Id, &a.Name, &count)
		if a.Id != "" {
			ref.Assignee = &a
		}
		descendants += count
		return ref, err
	})
	i.Children, i.DescendantCount = &children, &descendants
	return i, err
}

func projectIssues(ctx context.Context, tx *change.Tx, projectID string, selection issueSelection) ([]api.Issue, error) {
	args := pgx.NamedArgs{"project": projectID}
	where, body := "", "NULL::jsonb"
	switch {
	case selection.number != 0:
		where, body = " AND i.number=@number", "i.body"
		args["number"] = selection.number
	case selection.board != nil:
		where = boardSelection(*selection.board, args)
	case selection.ids != nil:
		where = " AND i.id=ANY(@ids::text[]::uuid[])"
		args["ids"] = selection.ids
	}
	// Select IDs once. Group labels and child progress over that set rather
	// than running a pair of correlated aggregates for every card on a board.
	rows, err := tx.DB().Query(ctx, `WITH selected AS MATERIALIZED (
			SELECT i.id FROM issues i WHERE i.project_id=@project AND i.deleted_at IS NULL`+where+`
		), tags AS (
			SELECT il.issue_id, jsonb_agg(jsonb_build_object('id',l.id,'name',l.name,'color',l.color)
			 ORDER BY lower(l.name),l.id) AS items
			FROM selected s JOIN issue_labels il ON il.project_id=@project AND il.issue_id=s.id
			JOIN labels l ON l.project_id=il.project_id AND l.id=il.label_id
			GROUP BY il.issue_id
		), children AS (
			SELECT c.parent_id, count(*) AS total, count(*) FILTER (WHERE col.category='done') AS done
			FROM selected s JOIN issues c ON c.project_id=@project AND c.parent_id=s.id AND c.deleted_at IS NULL
			JOIN columns col ON col.project_id=c.project_id AND col.id=c.column_id
			GROUP BY c.parent_id
		)
		SELECT i.id,p.key||'-'||i.number,i.number,i.title,i.description,i.type,i.priority,
			i.column_id,i.position_version,i.done_at,i.created_at,i.updated_at,i.body_version,i.flagged,
			EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id),
			coalesce(ls.state,'')::text,coalesce(ls.role,'')::text,coalesce(ls.outcome,'')::text,
			CASE WHEN ls.role='worker' AND ls.state='done' AND ap.enabled
				AND ap.review_column_id IS NOT NULL AND ap.review_column_id=i.column_id
				AND ap.reviewer_agent_id IS NOT NULL AND NOT i.flagged
				AND NOT EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
				AND coalesce(icol.category,'')<>'done'
				THEN true ELSE false END,
			CASE WHEN i.type='subtask' THEN par.sprint_id ELSE i.sprint_id END,
			to_char(i.start_date,'YYYY-MM-DD'),to_char(i.due_date,'YYYY-MM-DD'),i.points,
			r.id,r.name,coalesce(a.id::text,''),coalesce(a.name,''),coalesce(rel.id::text,''),coalesce(rel.name,''),
			CASE WHEN par.id IS NOT NULL THEN jsonb_build_object(
				'id',par.id,'key',p.key||'-'||par.number,'title',par.title,'type',par.type,'columnId',par.column_id,
				'assignee',CASE WHEN pa.id IS NOT NULL THEN jsonb_build_object('id',pa.id,'name',pa.name) END) END,
			CASE WHEN d.id IS NOT NULL THEN jsonb_build_object('id',d.id,'name',d.name,'avatarColor',d.avatar_color) END,
			coalesce(tags.items,'[]'::jsonb),coalesce(children.total,0),coalesce(children.done,0),`+body+`
		FROM selected s JOIN issues i ON i.project_id=@project AND i.id=s.id
		JOIN projects p ON p.id=i.project_id
		LEFT JOIN tags ON tags.issue_id=i.id
		LEFT JOIN children ON children.parent_id=i.id
		JOIN users r ON r.id=i.reporter_id LEFT JOIN users a ON a.id=i.assignee_id
		LEFT JOIN users d ON d.id=i.delegate_id
		LEFT JOIN releases rel ON rel.project_id=i.project_id AND rel.id=i.release_id
		LEFT JOIN issues par ON par.project_id=i.project_id AND par.id=i.parent_id AND par.deleted_at IS NULL
		LEFT JOIN users pa ON pa.id=par.assignee_id
		LEFT JOIN LATERAL (
			SELECT s.state,s.role,s.outcome FROM agent_sessions s
			WHERE s.project_id=i.project_id AND s.issue_id=i.id AND NOT s.cancelled_before_start
			ORDER BY s.created_at DESC,s.id DESC LIMIT 1
		) ls ON true
		LEFT JOIN columns icol ON icol.project_id=i.project_id AND icol.id=i.column_id
		LEFT JOIN project_agent_auto_pickup ap ON ap.workspace_id=i.workspace_id AND ap.project_id=i.project_id
		ORDER BY i.rank`, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Issue, error) {
		var i api.Issue
		var a api.Person
		var rel api.Release
		var held, waitingForReview bool
		var sessionState, sessionRole, sessionOutcome string
		err := row.Scan(&i.Id, &i.Key, &i.Number, &i.Title, &i.Description, &i.Type, &i.Priority, &i.ColumnId,
			&i.PositionVersion, &i.DoneAt, &i.CreatedAt, &i.UpdatedAt, &i.BodyVersion, &i.Flagged, &held,
			&sessionState, &sessionRole, &sessionOutcome, &waitingForReview, &i.SprintId,
			&i.StartDate, &i.DueDate, &i.Points, &i.Reporter.Id, &i.Reporter.Name, &a.Id, &a.Name, &rel.Id, &rel.Name,
			&i.Parent, &i.Delegate, &i.Labels, &i.ChildCount, &i.ChildDone, &i.Body)
		i.AgentHeld = &held
		i.AgentWaitingForReview = &waitingForReview
		if sessionState != "" {
			state := api.AgentSessionState(sessionState)
			i.AgentSessionState = &state
		}
		if sessionRole != "" {
			role := api.AgentSessionRole(sessionRole)
			i.AgentSessionRole = &role
		}
		if sessionOutcome != "" {
			outcome := api.AgentSessionOutcome(sessionOutcome)
			i.AgentSessionOutcome = &outcome
		}
		if a.Id != "" {
			i.Assignee = &a
		}
		if rel.Id != "" {
			i.Release = &rel
		}
		i.CreatedAt, i.UpdatedAt = i.CreatedAt.UTC(), i.UpdatedAt.UTC()
		if i.DoneAt != nil {
			at := i.DoneAt.UTC()
			i.DoneAt = &at
		}
		return i, err
	})
}

func (h handler) board(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		if !change.ValidID(id) {
			return nil, change.NotFound
		}
		b, err := tx.Q.GetBoard(ctx, store.GetBoardParams{ID: id, WorkspaceID: tx.Actor.WorkspaceID})
		if err != nil {
			return nil, err
		}
		project, err := projects.Get(ctx, tx, b.ProjectID)
		if err != nil {
			return nil, err
		}
		view, workflow, err := lookupBoardView(ctx, tx, project.Id, b.ID)
		if err != nil {
			return nil, err
		}
		cards, err := projectIssues(ctx, tx, project.Id, issueSelection{board: &view})
		if err != nil {
			return nil, err
		}
		columns, err := tx.Q.Columns(ctx, project.Id)
		if err != nil {
			return nil, err
		}
		people, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: project.Id})
		if err != nil {
			return nil, err
		}
		out := api.Board{
			Id: view.Id, Kind: view.Kind, Name: view.Name, Project: project, Cards: cards,
			IsDefault: view.IsDefault, Version: view.Version, Scope: view.Scope, ScopeLabel: view.ScopeLabel,
			ScopeAvailable: view.ScopeAvailable, ScopeEpic: view.ScopeEpic, WorkflowVersion: workflow,
			Columns: make([]api.Column, len(columns)), People: make([]api.Person, len(people)),
		}
		for j, c := range columns {
			out.Columns[j] = boardColumn(c)
		}
		for j, u := range people {
			out.People[j] = api.Person{Id: u.ID, Name: u.Name}
		}
		return out, nil
	})
}
