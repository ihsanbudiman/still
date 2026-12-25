package admin

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"still/internal/api"
	"still/internal/change"
)

// Pass only the event's selected metadata, never an input object, state
// snapshot, credential, digest or link. Project scope follows the receipt.
func record(ctx context.Context, tx *change.Tx, category, action, subject, detail string) error {
	var project *string
	if tx.ProjectID != "" {
		project = &tx.ProjectID
	}
	_, err := tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,after_state)
		VALUES ($1,$2,$3,$8,$4,$5,$6,$7,jsonb_build_object('detail',$7::text))`, tx.Actor.WorkspaceID, project, tx.Actor.UserID, category, action, subject, detail, change.Source(ctx, "api"))
	return err
}

func auditLog(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	query := r.URL.Query()
	category := query.Get("category")
	switch category {
	case "all":
		category = ""
	case "", "workspace", "people", "security", "project", "transfer":
	default:
		return nil, change.Invalid("Choose a valid activity category.")
	}
	limit, err := positive(query.Get("limit"), 25, 100)
	if err != nil {
		return nil, err
	}
	var before *time.Time
	var id *string
	if cursor := query.Get("before"); cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		stamp, key, ok := strings.Cut(string(data), ",")
		t, parseErr := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || !ok || !change.ValidID(key) || parseErr != nil || t.Year() < 1 {
			return nil, change.Invalid("Invalid activity cursor.")
		}
		before, id = &t, &key
	}
	// Apply current access before LIMIT, including on subsequent pages. Do
	// not join through the actor's membership: inactive actors remain visible.
	rows, err := tx.DB().Query(ctx, `SELECT l.id,u.id,u.name,l.action,l.category,l.subject,l.detail,l.source,l.created_at,p.key
		FROM audit_log l JOIN users u ON u.id=l.actor_id LEFT JOIN projects p ON p.workspace_id=l.workspace_id AND p.id=l.project_id
		WHERE l.workspace_id=$1 AND ($3='' OR l.category=$3)
		AND (l.project_id IS NULL OR (EXISTS (SELECT FROM memberships m JOIN role_permissions rp ON rp.role=m.role
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active AND rp.permission='project.read')
			AND (p.visibility='workspace' OR EXISTS(SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))))
		AND ($4::timestamptz IS NULL OR (l.created_at,l.id)<($4,$5::uuid))
		ORDER BY l.created_at DESC,l.id DESC LIMIT $6`, tx.Actor.WorkspaceID, tx.Actor.UserID, category, before, id, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.AuditPage{Items: []api.AuditEntry{}}
	for rows.Next() {
		if len(out.Items) == limit {
			last := out.Items[limit-1]
			cursor := base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.UTC().Format(time.RFC3339Nano) + "," + last.Id))
			out.NextBefore = &cursor
			break
		}
		var item api.AuditEntry
		if err := rows.Scan(&item.Id, &item.Actor.Id, &item.Actor.Name, &item.Action, &item.Category, &item.Subject, &item.Detail, &item.Source, &item.CreatedAt, &item.ProjectKey); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
