package auth

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errInitialized = errors.New("workspace already initialized")

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validPassword(password string) bool {
	return len(password) <= 1024 && utf8.ValidString(password) && utf8.RuneCountInString(password) >= 12 && strings.TrimSpace(password) != ""
}

// Bootstrap provisions the only workspace. Do not expose query or connection
// details to the operator, including on validation or constraint failures.
func Bootstrap(ctx context.Context, pool *pgxpool.Pool, workspace, name, email, password string) error {
	workspace, name, email = strings.TrimSpace(workspace), strings.TrimSpace(name), normalizeEmail(email)
	for _, value := range []string{workspace, name} {
		if value == "" || utf8.RuneCountInString(value) > 100 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return errors.New("workspace and administrator names must be 1–100 characters")
		}
	}
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 254 {
		return errors.New("expected a valid administrator email address")
	}
	if !validPassword(password) {
		return errors.New("password must be at least 12 characters and at most 1024 bytes")
	}

	hash := HashPassword(password)
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Lock even when there is no row to lock. A second bootstrap sees
		// the first commit before it tests for an existing workspace.
		if _, err := tx.Exec(ctx, "LOCK TABLE workspaces IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM workspaces)").Scan(&exists); err != nil {
			return err
		}
		if exists {
			return errInitialized
		}
		_, err := tx.Exec(ctx, `WITH w AS (
				INSERT INTO workspaces (name) VALUES ($1) RETURNING id
			), u AS (
				INSERT INTO users (name, email, password_hash) VALUES ($2, $3, $4) RETURNING id
			)
			INSERT INTO memberships (workspace_id, user_id, role)
			SELECT w.id, u.id, 'admin' FROM w, u`, workspace, name, email, hash)
		return err
	})
	if err != nil && !errors.Is(err, errInitialized) {
		return errors.New("administrator bootstrap failed")
	}
	return err
}
