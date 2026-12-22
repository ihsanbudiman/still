package admin

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"still/internal/api"
	"still/internal/change"
)

func (s settings) workspace(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	out := api.WorkspaceSettings{Origin: s.origin, PasswordEnabled: true}
	err := tx.DB().QueryRow(ctx, `SELECT name,timezone,week_start,version,require_totp,join_domain FROM workspaces WHERE id=$1`, tx.Actor.WorkspaceID).
		Scan(&out.Name, &out.Timezone, &out.WeekStart, &out.Version, &out.RequireTotp, &out.JoinDomain)
	return out, err
}

func (s settings) updateWorkspace(ctx context.Context, tx *change.Tx, in api.UpdateWorkspaceInput, _ string) (any, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !validName(in.Name) {
		return nil, change.Invalid("Enter a workspace name of 1–100 characters.")
	}
	if in.Timezone == "" || len(in.Timezone) > 80 || in.Timezone == "Local" || strings.ContainsRune(in.Timezone, 0) {
		return nil, change.Invalid("Choose an IANA timezone.")
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return nil, change.Invalid("Choose an IANA timezone.")
	}
	if in.WeekStart != "monday" && in.WeekStart != "sunday" {
		return nil, change.Invalid("Choose Monday or Sunday.")
	}
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the workspace version.")
	}
	tag, err := tx.DB().Exec(ctx, `UPDATE workspaces SET name=$3,timezone=$4,week_start=$5,version=version+1 WHERE id=$1 AND version=$2`,
		tx.Actor.WorkspaceID, in.ExpectedVersion, in.Name, in.Timezone, in.WeekStart)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, stale()
	}
	if err := record(ctx, tx, "workspace", "workspace.updated", "Workspace settings", "Timezone: "+in.Timezone+"; week starts: "+in.WeekStart); err != nil {
		return nil, err
	}
	return s.workspace(ctx, tx, nil)
}

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (s settings) signIn(ctx context.Context, tx *change.Tx, in api.SignInPolicyInput, _ string) (any, error) {
	if !in.PasswordEnabled {
		return nil, change.Invalid("Password sign-in must stay enabled.")
	}
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the workspace version.")
	}
	domain := strings.ToLower(strings.TrimSpace(in.JoinDomain))
	if domain != "" && (len(domain) > 253 || !domainPattern.MatchString(domain)) {
		return nil, change.Invalid("Enter a domain such as example.org, or leave it blank.")
	}
	ws := tx.Actor.WorkspaceID
	var required bool
	var version int64
	if err := tx.DB().QueryRow(ctx, `SELECT require_totp,version FROM workspaces WHERE id=$1`, ws).Scan(&required, &version); err != nil {
		return nil, err
	}
	if version != in.ExpectedVersion {
		return nil, stale()
	}
	if in.RequireTotp && !required {
		key, err := hex.DecodeString(os.Getenv("STILL_TOTP_KEY"))
		if err != nil || len(key) != 32 {
			return nil, change.Conflict("totp_unavailable", "Configure the authenticator key before requiring two-step sign-in.")
		}
		// A recovery code has a composite foreign key to its enrolled factor.
		var ready bool
		if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM recovery_codes WHERE workspace_id=$1 AND user_id=$2)`, ws, tx.Actor.UserID).Scan(&ready); err != nil {
			return nil, err
		}
		if !ready {
			return nil, change.Conflict("recovery_required", "Set up your authenticator and recovery codes first.")
		}
		if _, err := tx.DB().Exec(ctx, `DELETE FROM sessions WHERE workspace_id=$1 AND NOT second_factor`, ws); err != nil {
			return nil, err
		}
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM login_challenges WHERE workspace_id=$1`, ws); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE workspaces SET require_totp=$2,join_domain=$3,version=version+1 WHERE id=$1`, ws, in.RequireTotp, domain); err != nil {
		return nil, err
	}
	detail := fmt.Sprintf("Two-step required: %t; reviewed domain requests enabled: %t", in.RequireTotp, domain != "")
	if err := record(ctx, tx, "security", "sign_in.updated", "Sign-in policy", detail); err != nil {
		return nil, err
	}
	return s.workspace(ctx, tx, nil)
}

func roles(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	rows, err := tx.DB().Query(ctx, `SELECT role,array_agg(permission ORDER BY permission) FROM role_permissions GROUP BY role ORDER BY role`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.RoleMatrix{Roles: []api.RoleInfo{}}
	for rows.Next() {
		var role api.RoleInfo
		if err := rows.Scan(&role.Role, &role.Permissions); err != nil {
			return nil, err
		}
		out.Roles = append(out.Roles, role)
	}
	return out, rows.Err()
}
