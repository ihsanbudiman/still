// Package inbox serves the signed-in member's live, authorized notifications.
package inbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
)

type handler struct{ pool *pgxpool.Pool }

func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	h := handler{pool}
	mux.HandleFunc("GET /api/v1/inbox", auth.Require(pool, h.list))
	mux.HandleFunc("GET /api/v1/inbox/unread-count", auth.Require(pool, h.count))
	mux.HandleFunc("PUT /api/v1/inbox/{id}", auth.Require(pool, h.update))
	mux.HandleFunc("POST /api/v1/inbox/read-all", auth.Require(pool, h.readAll))
}

// The count, cursor, content and actions all see exactly the same targets.
// Dismissed rows only participate when restoring or replaying a dismissal.
const accessible = `
 FROM notifications n
 JOIN memberships m ON m.workspace_id=n.workspace_id AND m.user_id=n.recipient_id AND m.active
 JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
 JOIN users a ON a.id=n.actor_id
 JOIN projects p ON p.workspace_id=n.workspace_id AND p.id=n.project_id
 LEFT JOIN issues i ON i.project_id=p.id AND i.id=n.issue_id AND i.deleted_at IS NULL
 LEFT JOIN docs d ON d.project_id=p.id AND d.id=n.doc_id AND d.deleted_at IS NULL
 LEFT JOIN comments c ON c.project_id=p.id AND c.id=n.comment_id AND c.deleted_at IS NULL
 WHERE n.workspace_id=$1 AND n.recipient_id=$2 AND (i.id IS NOT NULL OR d.id IS NOT NULL)
 AND (n.comment_id IS NULL OR c.id IS NOT NULL)
 AND (p.visibility='workspace' OR EXISTS(
  SELECT FROM project_access x WHERE x.project_id=n.project_id AND x.user_id=n.recipient_id))`
const visible = accessible + " AND n.dismissed_at IS NULL"

type filter struct {
	before int64
	limit  int
	unread bool
}

func parse(raw string) (filter, error) {
	q, err := url.ParseQuery(raw)
	invalid := change.Invalid("Use a positive cursor, a limit of 1–100 and an optional unread filter.")
	f := filter{limit: 30}
	if err != nil {
		return f, invalid
	}
	for key, values := range q {
		if len(values) != 1 {
			return f, invalid
		}
		value := values[0]
		switch key {
		case "before":
			f.before, err = strconv.ParseInt(value, 10, 64)
			if err != nil || f.before < 1 || value != strconv.FormatInt(f.before, 10) {
				return f, invalid
			}
		case "limit":
			f.limit, err = strconv.Atoi(value)
			if err != nil || f.limit < 1 || f.limit > 100 || value != strconv.Itoa(f.limit) {
				return f, invalid
			}
		case "unread":
			if value != "true" && value != "false" {
				return f, invalid
			}
			f.unread = value == "true"
		default:
			return f, invalid
		}
	}
	return f, nil
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", "project.read"); err != nil {
			return nil, err
		}
		f, err := parse(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		var page api.InboxPage
		actor := tx.Actor
		// Project writes serialize before allocating notification IDs. Across
		// projects, a smaller ID can still be in flight when a larger one
		// commits. Capture each project's own boundary in this read snapshot.
		err = tx.DB().QueryRow(ctx, `SELECT coalesce(sum(unread),0)::bigint,coalesce(array_agg(last_id::text ORDER BY last_id),'{}')
        FROM (SELECT n.project_id,count(*) unread,max(n.id) last_id`+visible+`
        AND n.read_at IS NULL GROUP BY n.project_id) boundaries`, actor.WorkspaceID, actor.UserID).Scan(&page.Unread, &page.Through)
		if err != nil {
			return nil, err
		}
		rows, err := tx.DB().Query(ctx, `SELECT n.id::text,p.key,a.id,a.name,n.kind,coalesce(i.title,d.title),
     p.key||'-'||i.number,d.id,n.comment_id,c.parent_id,n.created_at,n.read_at IS NOT NULL`+visible+`
    AND ($3::bigint=0 OR n.id<$3) AND (NOT $4::boolean OR n.read_at IS NULL)
    ORDER BY n.id DESC LIMIT $5`, actor.WorkspaceID, actor.UserID, f.before, f.unread, f.limit+1)
		if err != nil {
			return nil, err
		}
		page.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.InboxItem, error) {
			var item api.InboxItem
			err := row.Scan(&item.Id, &item.ProjectKey, &item.Actor.Id, &item.Actor.Name, &item.Kind, &item.Title,
				&item.IssueKey, &item.DocId, &item.CommentId, &item.RootId, &item.CreatedAt, &item.Read)
			return item, err
		})
		if err != nil {
			return nil, err
		}
		if len(page.Items) > f.limit {
			page.Items = page.Items[:f.limit]
			id := page.Items[f.limit-1].Id
			page.NextBefore = &id
		}
		return page, nil
	})
}

func (h handler) count(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", "project.read"); err != nil {
			return nil, err
		}
		if r.URL.RawQuery != "" {
			return nil, change.Invalid("This count does not accept filters.")
		}
		var count api.InboxCount
		err := tx.DB().QueryRow(ctx, `SELECT count(*)`+visible+` AND n.read_at IS NULL`, tx.Actor.WorkspaceID, tx.Actor.UserID).Scan(&count.Unread)
		return count, err
	})
}

func (h handler) update(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || raw != strconv.FormatInt(id, 10) {
		httpx.Error(w, 404, "not_found", "Not found.")
		return
	}
	var in api.InboxAction
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, ActorScoped: true, Permission: "project.read", Status: 200,
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			var seen bool
			return tx.DB().QueryRow(ctx, `SELECT true`+accessible+` AND n.id=$3`, tx.Actor.WorkspaceID, tx.Actor.UserID, id).Scan(&seen)
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if r.URL.RawQuery != "" {
				return nil, change.Invalid("This action does not accept filters.")
			}
			var operation string
			selection := visible
			switch in.Action {
			case "read":
				operation = "read_at=coalesce(read_at,statement_timestamp())"
			case "unread":
				operation = "read_at=NULL"
			case "dismiss":
				operation = "dismissed_at=coalesce(dismissed_at,statement_timestamp())"
				selection = accessible
			case "restore":
				operation = "dismissed_at=NULL"
				selection = accessible
			default:
				return nil, change.Invalid("Choose read, unread, dismiss or restore.")
			}
			tag, err := tx.DB().Exec(ctx, `UPDATE notifications SET `+operation+`
      WHERE id IN (SELECT n.id`+selection+` AND n.id=$3)`, tx.Actor.WorkspaceID, tx.Actor.UserID, id)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, change.NotFound
			}
			return api.BatchResult{AffectedCount: 1}, nil
		},
	})
}

func (h handler) readAll(w http.ResponseWriter, r *http.Request) {
	var in api.InboxReadAll
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, ActorScoped: true, Permission: "project.read", Status: 200,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if in.Through == nil || r.URL.RawQuery != "" {
				return nil, change.Invalid("Use the visible Inbox boundaries.")
			}
			ids := make([]int64, len(in.Through))
			for i, value := range in.Through {
				id, err := strconv.ParseInt(value, 10, 64)
				if err != nil || id < 1 || strconv.FormatInt(id, 10) != value {
					return nil, change.Invalid("Use the visible Inbox boundaries.")
				}
				ids[i] = id
			}
			// The caller's snapshot excludes later deliveries. Replaying this key
			// must not mark a notification that has since been marked unread.
			tag, err := tx.DB().Exec(ctx, `WITH bounds AS (
      SELECT project_id,max(id) last_id FROM notifications WHERE workspace_id=$1
         AND recipient_id=$2 AND id=ANY($3::bigint[]) GROUP BY project_id
    )
    UPDATE notifications SET read_at=statement_timestamp()
    WHERE read_at IS NULL AND dismissed_at IS NULL AND id IN (
      SELECT n.id`+visible+` AND n.read_at IS NULL AND EXISTS (
          SELECT FROM bounds b WHERE b.project_id=n.project_id AND b.last_id>=n.id))`, tx.Actor.WorkspaceID, tx.Actor.UserID, ids)
			if err != nil {
				return nil, err
			}
			return api.BatchResult{AffectedCount: int(tag.RowsAffected())}, nil
		},
	})
}
