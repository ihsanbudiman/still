package auth

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/access"
)

type principalKey struct{}
type credentialKey struct{}

// Querier is satisfied by both the pool and a transaction.
type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Check reports whether a credential other than a session is still usable:
// not revoked, not expired, and allowed by the workspace. It runs before every
// request and again inside its transaction after any locks, so it must only
// read, and only through db. The caller's membership is checked separately.
type Check func(ctx context.Context, db Querier) (bool, error)

// Principal identifies the caller of an in-process request. It holds no
// permissions: role, membership and credential are checked again on every use.
type Principal struct {
	workspace, user string
	session         []byte
	check           Check
}

// PrincipalFrom captures the session behind an authenticated request, so that
// work done on its behalf ends when that session does. It reports false when
// the request was not authenticated with a session cookie.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	a, ok := ctx.Value(actorKey{}).(access.Actor)
	session, captured := ctx.Value(sessionKey{}).(sessionSnapshot)
	if !ok || !captured {
		return Principal{}, false
	}
	return Principal{workspace: a.WorkspaceID, user: a.UserID, session: session.hash}, true
}

// CredentialPrincipal acts for one member through a credential that the caller
// has already verified, such as a personal access token.
func CredentialPrincipal(workspaceID, userID string, check Check) Principal {
	if check == nil {
		panic("auth: a credential needs a check")
	}
	return Principal{workspace: workspaceID, user: userID, check: check}
}

func (p Principal) UserID() string      { return p.user }
func (p Principal) WorkspaceID() string { return p.workspace }

// WithPrincipal authenticates in-process requests made with this context. The
// key is private to this package, so no header, cookie or body can set it.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// The two-step policy applies to people, not only to their browser sessions.
// An agent account has no sign-in, so it has no second step either.
const validMember = `
	FROM memberships m JOIN workspaces w ON w.id=m.workspace_id
	WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active
	AND (NOT w.require_totp OR EXISTS (
		SELECT FROM totp_factors f WHERE f.workspace_id=m.workspace_id AND f.user_id=m.user_id)
		OR EXISTS (SELECT FROM users u WHERE u.id=m.user_id AND u.kind='agent'))`

func (p Principal) authenticate(ctx context.Context, pool *pgxpool.Pool) (context.Context, error) {
	// A caller may hold an outer request's context. Its session must not
	// stand in for this principal.
	ctx = context.WithValue(ctx, sessionKey{}, nil)
	ctx = context.WithValue(ctx, credentialKey{}, nil)
	switch {
	case p.session != nil:
		return authenticateSession(ctx, pool, p.session)
	case p.check == nil:
		return nil, pgx.ErrNoRows
	}
	actor := access.Actor{WorkspaceID: p.workspace, UserID: p.user}
	c := credentialSnapshot{check: p.check}
	var due bool
	err := pool.QueryRow(ctx, `SELECT m.role,m.auth_version,`+activityDue+`
`+validMember, p.workspace, p.user).
		Scan(&actor.Role, &c.version, &due)
	if err != nil {
		return nil, err
	}
	if ok, err := p.check(ctx, pool); err != nil {
		return nil, err
	} else if !ok {
		return nil, pgx.ErrNoRows
	}
	if due {
		touch(ctx, pool, actor)
	}
	return context.WithValue(context.WithValue(ctx, actorKey{}, actor), credentialKey{}, c), nil
}

type credentialSnapshot struct {
	check   Check
	version int64
}

func (c credentialSnapshot) current(ctx context.Context, db pgx.Tx, a access.Actor) (bool, error) {
	var current bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT`+validMember+` AND m.role=$3 AND m.auth_version=$4)`,
		a.WorkspaceID, a.UserID, a.Role, c.version).Scan(&current)
	if err != nil || !current {
		return false, err
	}
	return c.check(ctx, db)
}
