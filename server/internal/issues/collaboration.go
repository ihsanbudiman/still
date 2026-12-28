package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/notify"
)

func (h handler) registerCollaboration(mux *http.ServeMux) {
	register := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, auth.Require(h.pool, fn))
	}
	register("GET /api/v1/docs/{id}/comments", h.docComments)
	register("POST /api/v1/docs/{id}/comments", h.addDocComment)
	register("POST /api/v1/docs/{id}/inline-comments", h.addInlineComment)
	register("GET /api/v1/comments/{id}/replies", h.replies)
	register("PUT /api/v1/comments/{id}/reactions", h.setReaction)
	register("GET /api/v1/issues/{id}/watchers", h.watchers)
	register("PUT /api/v1/issues/{id}/watchers", h.setWatching)
	register("GET /api/v1/issues/{id}/worklogs", h.worklogs)
	register("POST /api/v1/issues/{id}/worklogs", h.createWorklog)
	register("PATCH /api/v1/worklogs/{id}", h.editWorklog)
	register("DELETE /api/v1/worklogs/{id}", h.removeWorklog)
	register("PUT /api/v1/issues/{id}/estimate", h.setEstimate)
	register("GET /api/v1/issues/{id}/links", h.links)
	register("POST /api/v1/issues/{id}/links", h.linkIssue)
	register("PATCH /api/v1/issue-links/{id}", h.editLink)
	register("DELETE /api/v1/issue-links/{id}", h.unlinkIssue)
	register("PUT /api/v1/issues/{id}/docs", h.linkDoc)
}

func (h handler) readCollaboration(w http.ResponseWriter, r *http.Request, read func(context.Context, *change.Tx, string) (any, error)) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		project, err := resolveIssue(id)(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "project.read"); err != nil {
			return nil, err
		}
		tx.ProjectID = project
		return read(ctx, tx, id)
	})
}

func collaborationPage(raw string) (timelinePage, url.Values, error) {
	var page timelinePage
	v, err := url.ParseQuery(raw)
	if err != nil {
		return page, nil, change.Invalid("Use a valid page.")
	}
	page.number, err = readPositive(v, "page", 1, 1000000)
	if err != nil {
		return page, nil, err
	}
	page.limit, err = readPositive(v, "limit", 50, 100)
	page.offset = (page.number - 1) * page.limit
	return page, v, err
}

// Preserve M2 issue activity semantics without including comment text, worklog
// notes or other collaboration content in the transition. No planning fields change.
func recordActivity(ctx context.Context, tx *change.Tx, id, action string) error {
	before, err := live(ctx, tx, id)
	if err != nil {
		return err
	}
	after := before
	err = tx.DB().QueryRow(ctx, `UPDATE issues SET updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 RETURNING updated_at`, tx.ProjectID, id).Scan(&after.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Record(ctx, "api", action, change.Transition{Before: &before, After: after})
}

func notifyWatchers(ctx context.Context, tx *change.Tx, issue, action, kind string) error {
	if err := recordActivity(ctx, tx, issue, action); err != nil {
		return err
	}
	return notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, notify.Event{IssueID: issue, Kind: kind, Watch: true})
}

const watcherDirectory = ` FROM projects p
	JOIN memberships m ON m.workspace_id=p.workspace_id AND m.active
	JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
	JOIN users u ON u.id=m.user_id AND u.kind='person'
	WHERE p.id=$1 AND (p.visibility='workspace' OR EXISTS (
		SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=m.user_id))`

func loadWatchers(ctx context.Context, tx *change.Tx, id string) (api.IssueWatchers, error) {
	var out api.IssueWatchers
	// Compute the count and my own state over all eligible watchers, even when
	// the displayed directory is capped. Keep the caller in the visible set.
	rows, err := tx.DB().Query(ctx, `SELECT u.id,u.name,count(*) OVER (),bool_or(u.id=$3) OVER ()`+watcherDirectory+`
		AND EXISTS (SELECT FROM issue_watchers w WHERE w.project_id=p.id AND w.issue_id=$2 AND w.user_id=u.id)
		ORDER BY (u.id=$3) DESC,u.name,u.id LIMIT 100`, tx.ProjectID, id, tx.Actor.UserID)
	if err != nil {
		return out, err
	}
	out.People, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Person, error) {
		var person api.Person
		err := row.Scan(&person.Id, &person.Name, &out.Count, &out.Watching)
		return person, err
	})
	return out, err
}

func (h handler) watchers(w http.ResponseWriter, r *http.Request) {
	h.readCollaboration(w, r, func(ctx context.Context, tx *change.Tx, id string) (any, error) {
		return loadWatchers(ctx, tx, id)
	})
}

func (h handler) setWatching(w http.ResponseWriter, r *http.Request) {
	var in api.WatchInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusOK, Permission: "project.read", Resolve: resolveIssue(id),
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return err
			}
			var saved api.IssueWatchers
			if err := json.Unmarshal(data, &saved); err != nil {
				return err
			}
			ids := make([]string, len(saved.People))
			for i, person := range saved.People {
				ids[i] = person.Id
			}
			// A later unwatch does not invalidate a receipt, but loss of
			// project access must not expose a former member's identity.
			var count int
			err := tx.DB().QueryRow(ctx, `SELECT count(*)`+watcherDirectory+` AND u.id=ANY($2::text[]::uuid[])`, tx.ProjectID, ids).Scan(&count)
			if err == nil && count != len(ids) {
				return change.NotFound
			}
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return nil, err
			}
			query := `DELETE FROM issue_watchers WHERE workspace_id=$1 AND project_id=$2 AND issue_id=$3 AND user_id=$4`
			if in.Watching {
				query = `INSERT INTO issue_watchers(workspace_id,project_id,issue_id,user_id) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`
			}
			if _, err := tx.DB().Exec(ctx, query, tx.Actor.WorkspaceID, tx.ProjectID, id, tx.Actor.UserID); err != nil {
				return nil, err
			}
			return loadWatchers(ctx, tx, id)
		},
	})
}
