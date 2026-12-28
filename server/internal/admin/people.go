package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// Agent accounts are managed on their own page. They have no email or role to
// edit here.
const members = `SELECT m.user_id AS id,'member' AS kind,u.name,u.email,m.role,m.active,
	EXISTS(SELECT FROM totp_factors f WHERE f.workspace_id=m.workspace_id AND f.user_id=m.user_id) AS two_step,
	m.version,m.user_id,m.last_active_at,NULL::timestamptz AS requested_at,NULL::timestamptz AS expires_at
	FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=$1 AND u.kind='person'`

const directory = `WITH directory AS (` + members + `
	UNION ALL
	SELECT h.id,h.kind,coalesce(u.name,''),h.email,coalesce(h.role,''),false,false,1,h.user_id,NULL,h.created_at,h.expires_at
	FROM account_handoffs h LEFT JOIN users u ON u.id=h.user_id
	WHERE h.workspace_id=$1 AND h.used_at IS NULL AND h.revoked_at IS NULL AND h.expires_at>now()
	UNION ALL
	SELECT r.id,r.kind||'Request',coalesce(u.name,''),r.email,CASE WHEN r.kind='join' THEN 'viewer' ELSE '' END,
		false,false,1,m.user_id,NULL,r.requested_at,NULL
	FROM account_requests r LEFT JOIN users u ON u.email=r.email AND r.kind='reset'
	LEFT JOIN memberships m ON m.user_id=u.id AND m.workspace_id=r.workspace_id AND m.active
	WHERE r.workspace_id=$1 AND (r.kind='join' OR m.user_id IS NOT NULL)
), filtered AS (
	SELECT * FROM directory WHERE (strpos(lower(name),lower($2))>0 OR strpos(lower(email),lower($2))>0)
	AND ($3='all' OR ($3='active' AND kind='member' AND active) OR ($3='inactive' AND kind='member' AND NOT active)
	OR ($3='invited' AND kind='invite') OR ($3='requests' AND kind IN ('joinRequest','resetRequest')) OR ($3='resets' AND kind='reset'))
) `

func scanEntry(row pgx.Row) (api.DirectoryEntry, error) {
	var e api.DirectoryEntry
	err := row.Scan(&e.Id, &e.Kind, &e.Name, &e.Email, &e.Role, &e.Active, &e.TwoStep, &e.Version, &e.UserId, &e.LastActiveAt, &e.RequestedAt, &e.ExpiresAt)
	return e, err
}

func people(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	params := r.URL.Query()
	state, q := params.Get("state"), strings.TrimSpace(params.Get("q"))
	switch state {
	case "":
		state = "all"
	case "all", "active", "inactive", "invited", "requests", "resets":
	default:
		return nil, change.Invalid("Choose a valid directory filter.")
	}
	if len(q) > 512 || strings.ContainsRune(q, 0) || !utf8.ValidString(q) {
		return nil, change.Invalid("Enter a valid search term.")
	}
	page, err := positive(params.Get("page"), 1, 1_000_000)
	if err != nil {
		return nil, err
	}
	limit, err := positive(params.Get("limit"), 25, 100)
	if err != nil {
		return nil, err
	}
	out := api.PeoplePage{Items: []api.DirectoryEntry{}, Page: page}
	if err := tx.DB().QueryRow(ctx, directory+`SELECT count(*) FROM filtered`, tx.Actor.WorkspaceID, q, state).Scan(&out.Total); err != nil {
		return nil, err
	}
	out.PageCount = max(1, (out.Total+limit-1)/limit)
	rows, err := tx.DB().Query(ctx, directory+`SELECT * FROM filtered ORDER BY email,kind,id LIMIT $4 OFFSET $5`, tx.Actor.WorkspaceID, q, state, limit, (page-1)*limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

func member(ctx context.Context, tx *change.Tx, id string) (api.DirectoryEntry, error) {
	return scanEntry(tx.DB().QueryRow(ctx, members+` AND m.user_id=$2`, tx.Actor.WorkspaceID, id))
}

func updateMember(ctx context.Context, tx *change.Tx, in api.UpdateMemberInput, id string) (any, error) {
	if !change.ValidID(id) {
		return nil, change.NotFound
	}
	if !validRole(in.Role) || in.ExpectedVersion < 1 {
		return nil, change.Invalid("Choose a valid role and provide the member version.")
	}
	before, err := member(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if before.Version != in.ExpectedVersion {
		return nil, stale()
	}
	if before.Role == in.Role && before.Active == in.Active {
		return before, nil
	}
	if before.Active && !in.Active {
		var lead bool
		if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM projects WHERE workspace_id=$1 AND lead_id=$2)`, tx.Actor.WorkspaceID, id).Scan(&lead); err != nil {
			return nil, err
		}
		if lead {
			return nil, change.Conflict("project_lead", "Reassign this person's project leadership before deactivating them.")
		}
	}
	if before.Active && before.Role == "admin" && (!in.Active || in.Role != "admin") {
		if err := checkAdmins(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	ws := tx.Actor.WorkspaceID
	if _, err := tx.DB().Exec(ctx, `UPDATE memberships SET role=$3,active=$4,version=version+1,auth_version=auth_version+1
		WHERE workspace_id=$1 AND user_id=$2`, ws, id, in.Role, in.Active); err != nil {
		return nil, err
	}
	// Invalidate the old directory snapshots before removing the grants that
	// identify which private projects contained this member. No history changes.
	if _, err := tx.DB().Exec(ctx, `UPDATE projects p SET revision=revision+1 WHERE workspace_id=$1 AND
		(visibility='workspace' OR EXISTS(SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))`, ws, id); err != nil {
		return nil, err
	}
	if !in.Active {
		if _, err := tx.DB().Exec(ctx, `DELETE FROM project_access WHERE workspace_id=$1 AND user_id=$2`, ws, id); err != nil {
			return nil, err
		}
		if _, err := tx.DB().Exec(ctx, `DELETE FROM account_requests WHERE workspace_id=$1 AND email=$2`, ws, before.Email); err != nil {
			return nil, err
		}
		// Reactivating someone later must not revive their old tokens.
		if _, err := tx.DB().Exec(ctx, `UPDATE personal_tokens SET revoked_at=statement_timestamp(),revoked_by=$3
			WHERE workspace_id=$1 AND user_id=$2 AND revoked_at IS NULL`, ws, id, tx.Actor.UserID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM sessions WHERE workspace_id=$1 AND user_id=$2`, ws, id); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM login_challenges WHERE workspace_id=$1 AND user_id=$2`, ws, id); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE account_handoffs SET revoked_at=statement_timestamp()
		WHERE workspace_id=$1 AND used_at IS NULL AND revoked_at IS NULL AND (user_id=$2 OR issued_by=$2 OR email=$3)`, ws, id, before.Email); err != nil {
		return nil, err
	}
	detail := fmt.Sprintf("Role: %s → %s; active: %t → %t", before.Role, in.Role, before.Active, in.Active)
	if err := record(ctx, tx, "people", "member.updated", before.Email, detail); err != nil {
		return nil, err
	}
	return member(ctx, tx, id)
}

// The caller holds the exclusive workspace lock. Check even private projects
// hidden from this admin, but never identify one in the conflict or receipt.
func checkAdmins(ctx context.Context, tx *change.Tx, id string) error {
	var workspaceOK, stranded bool
	err := tx.DB().QueryRow(ctx, `WITH remaining AS (
		SELECT user_id FROM memberships WHERE workspace_id=$1 AND active AND role='admin' AND user_id<>$2
	)
	SELECT EXISTS(SELECT FROM remaining), EXISTS(
		SELECT FROM project_access a JOIN projects p ON p.id=a.project_id
		WHERE a.workspace_id=$1 AND a.user_id=$2 AND p.visibility='private'
		AND NOT EXISTS (SELECT FROM project_access b JOIN remaining r ON r.user_id=b.user_id WHERE b.project_id=p.id))`, tx.Actor.WorkspaceID, id).
		Scan(&workspaceOK, &stranded)
	if err != nil {
		return err
	}
	if !workspaceOK {
		return change.Conflict("last_admin", "Keep at least one active workspace administrator.")
	}
	if stranded {
		return change.Conflict("last_project_admin", "Ensure another active administrator has access to every affected private project.")
	}
	return nil
}
