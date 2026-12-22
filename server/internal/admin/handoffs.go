package admin

import (
	"context"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

func handoffConflict() error {
	return change.Conflict("handoff_conflict", "Refresh the directory and issue a new link or rotate the current one.")
}

func issueHandoff(ctx context.Context, tx *change.Tx, in api.HandoffInput, _ string) (any, error) {
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if addr, err := mail.ParseAddress(in.Email); err != nil || addr.Address != in.Email || len(in.Email) > 254 || strings.Count(in.Email, "@") != 1 {
		return nil, change.Invalid("Enter a valid email address.")
	}
	if len(in.TokenDigest) != 64 || strings.ToLower(in.TokenDigest) != in.TokenDigest {
		return nil, change.Invalid("Provide a valid token digest.")
	}
	digest, err := hex.DecodeString(in.TokenDigest)
	if err != nil {
		return nil, change.Invalid("Provide a valid token digest.")
	}
	for _, id := range []*string{in.UserId, in.RequestId, in.ReplacesId} {
		if id != nil && !change.ValidID(*id) {
			return nil, change.Invalid("Provide valid identifiers.")
		}
	}
	ws := tx.Actor.WorkspaceID
	entry := api.DirectoryEntry{Kind: in.Kind, Email: in.Email, Role: in.Role, Version: 1}
	var generation *int64
	switch in.Kind {
	case "invite":
		if !validRole(in.Role) || in.UserId != nil {
			return nil, change.Invalid("Choose a valid invitation role.")
		}
		var taken bool
		if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM users WHERE email=$1)`, in.Email).Scan(&taken); err != nil {
			return nil, err
		}
		if taken {
			return nil, change.Conflict("account_exists", "This address is already registered. Review the existing account.")
		}
	case "reset":
		if in.Role != "" || in.UserId == nil {
			return nil, change.Invalid("Choose an active account without assigning a role.")
		}
		// Issuance never changes credentials or sessions. Redemption must
		// still match both this user and this authorization generation.
		err = tx.DB().QueryRow(ctx, `SELECT m.user_id,m.auth_version,u.name FROM memberships m JOIN users u ON u.id=m.user_id
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active AND u.email=$3
			AND (SELECT count(*) FROM memberships WHERE user_id=u.id)=1`, ws, *in.UserId, in.Email).
			Scan(&entry.UserId, &generation, &entry.Name)
		if err != nil {
			return nil, err
		}
	default:
		return nil, change.Invalid("Choose invite or reset.")
	}
	if in.RequestId != nil {
		if err := approve(ctx, tx, in); err != nil {
			return nil, err
		}
	}
	// Open uniqueness also covers expired rows. Close them under the same
	// lock; rotation additionally requires a matching, still-live link.
	if _, err := tx.DB().Exec(ctx, `UPDATE account_handoffs SET revoked_at=statement_timestamp()
		WHERE workspace_id=$1 AND kind=$2 AND email=$3 AND used_at IS NULL AND revoked_at IS NULL AND expires_at<=statement_timestamp()`, ws, in.Kind, in.Email); err != nil {
		return nil, err
	}
	action := in.Kind + ".issued"
	if in.ReplacesId != nil {
		tag, err := tx.DB().Exec(ctx, `UPDATE account_handoffs SET revoked_at=statement_timestamp()
			WHERE workspace_id=$1 AND id=$2 AND kind=$3 AND email=$4 AND coalesce(role,'')=$5 AND user_id IS NOT DISTINCT FROM $6::uuid
			AND used_at IS NULL AND revoked_at IS NULL AND expires_at>statement_timestamp()`, ws, *in.ReplacesId, in.Kind, in.Email, in.Role, entry.UserId)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, handoffConflict()
		}
		action = in.Kind + ".rotated"
	}
	err = tx.DB().QueryRow(ctx, `INSERT INTO account_handoffs(workspace_id,kind,email,role,user_id,auth_version,token_hash,issued_by,expires_at)
		VALUES ($1,$2,$3,nullif($4,''),$5,$6,$7,$8,statement_timestamp()+CASE WHEN $2='invite' THEN interval '72 hours' ELSE interval '1 hour' END)
		ON CONFLICT DO NOTHING RETURNING id,created_at,expires_at`, ws, in.Kind, in.Email, in.Role, entry.UserId, generation, digest, tx.Actor.UserID).
		Scan(&entry.Id, &entry.RequestedAt, &entry.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, handoffConflict()
	}
	if err != nil {
		return nil, err
	}
	detail := "Password reset"
	if in.Kind == "invite" {
		detail = "Invitation role: " + in.Role
	}
	if in.RequestId != nil {
		detail += "; request approved"
	}
	if err := record(ctx, tx, "people", action, in.Email, detail); err != nil {
		return nil, err
	}
	return entry, nil
}

// Consume the reviewed row only if all of its eligibility criteria still
// hold. Any failure issuing the link rolls this deletion back as well.
func approve(ctx context.Context, tx *change.Tx, in api.HandoffInput) error {
	kind := "reset"
	if in.Kind == "invite" {
		kind = "join"
		if in.Role != "viewer" {
			return change.Invalid("Join requests may only be approved as viewers.")
		}
	}
	tag, err := tx.DB().Exec(ctx, `DELETE FROM account_requests r USING workspaces w
		WHERE r.workspace_id=w.id AND w.id=$1 AND r.id=$2 AND r.email=$3 AND r.kind=$4
		AND (r.kind='reset' OR (w.join_domain<>'' AND split_part(r.email,'@',2)=w.join_domain))`, tx.Actor.WorkspaceID, *in.RequestId, in.Email, kind)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return change.Conflict("request_changed", "The request or domain policy changed. Refresh and review it again.")
	}
	return nil
}

func revokeHandoff(ctx context.Context, tx *change.Tx, _ struct{}, id string) (any, error) {
	if !change.ValidID(id) {
		return nil, change.NotFound
	}
	var kind, email string
	err := tx.DB().QueryRow(ctx, `UPDATE account_handoffs SET revoked_at=statement_timestamp()
		WHERE workspace_id=$1 AND id=$2 AND used_at IS NULL AND revoked_at IS NULL AND expires_at>statement_timestamp()
		RETURNING kind,email`, tx.Actor.WorkspaceID, id).Scan(&kind, &email)
	if err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "people", kind+".revoked", email, "Link revoked"); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: 1}, nil
}

func dismissRequest(ctx context.Context, tx *change.Tx, _ struct{}, id string) (any, error) {
	if !change.ValidID(id) {
		return nil, change.NotFound
	}
	var kind, email string
	err := tx.DB().QueryRow(ctx, `DELETE FROM account_requests WHERE workspace_id=$1 AND id=$2 RETURNING kind,email`, tx.Actor.WorkspaceID, id).Scan(&kind, &email)
	if err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "people", kind+".dismissed", email, "Request dismissed"); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: 1}, nil
}
