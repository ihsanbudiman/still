package tokens_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/auth"
	"still/internal/testdb"
	"still/internal/tokens"
	"still/internal/tools"
)

func checkCurrent(t *testing.T, ctx context.Context, db *pgxpool.Pool, p auth.Principal) bool {
	t.Helper()
	var ok bool
	h := auth.Require(db, func(w http.ResponseWriter, r *http.Request) {
		err := pgx.BeginTxFunc(r.Context(), db, pgx.TxOptions{}, func(tx pgx.Tx) error {
			var err error
			ok, err = auth.Current(r.Context(), tx)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, p), http.MethodGet, "/check", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code == http.StatusOK && ok
}

func TestAgentSessionTokensLifecycleAndScoping(t *testing.T) {
	ctx, db := t.Context(), testdb.New(t)
	var ws, owner, agent, project, column, issue, session string
	if err := db.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ('AgentTok') RETURNING id`).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO users(name,email,password_hash) VALUES ('Owner','owner@example.test','unused') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9') RETURNING id`).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin'),($1,$3,'member')`, ws, owner, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,max_minutes,max_cost_cents,created_by)
		VALUES ($1,$2,'claude-code','anthropic','m',60,500,$3)`, agent, ws, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO projects(workspace_id,key,name,lead_id) VALUES ($1,'AG','Agent',$2) RETURNING id`, ws, owner).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'To do','todo','#000000',0) RETURNING id`, project).Scan(&column); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank) VALUES ($1,$2,1,'Fix bug',$3,$4,100) RETURNING id`,
		ws, project, column, owner).Scan(&issue); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state)
		VALUES ($1,$2,$3,$4,$5,'{}','working') RETURNING id`, ws, project, issue, agent, owner).Scan(&session); err != nil {
		t.Fatal(err)
	}

	secret, err := tokens.MintAgentSession(ctx, db, session, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, tokens.AgentSecretPrefix) || len(secret) != len(tokens.AgentSecretPrefix)+43 {
		t.Fatalf("unexpected secret format: %q (len=%d)", secret, len(secret))
	}
	// Never stored in personal_tokens.
	var patCount int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM personal_tokens`).Scan(&patCount); err != nil || patCount != 0 {
		t.Fatalf("personal_tokens count=%d err=%v", patCount, err)
	}

	tok, err := tokens.Authenticate(ctx, db, secret)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AgentSession == nil || tok.AgentSession.SessionID != session || tok.AgentSession.IssueID != issue || tok.AgentSession.IssueKey != "AG-1" {
		t.Fatalf("unexpected agent scope: %+v", tok.AgentSession)
	}
	if !slices.Equal(tok.Scopes, []tools.Scope{tools.ScopeRead, tools.ScopeWrite}) {
		t.Fatalf("expected read+write only (never admin), got %v", tok.Scopes)
	}
	if !checkCurrent(t, ctx, db, tok.Principal) {
		t.Fatal("principal check failed")
	}

	// Malformed agent secrets fail cleanly.
	for _, bad := range []string{"still_agt_", "still_agt_short", secret + "x", strings.Replace(secret, "still_agt_", "still_pat_", 1)} {
		if _, err := tokens.Authenticate(ctx, db, bad); err != tokens.ErrInvalid {
			t.Fatalf("%q: got %v, want ErrInvalid", bad, err)
		}
	}

	// Revocation invalidates Authenticate and Principal.Check immediately.
	if err := tokens.RevokeAgentSession(ctx, db, session); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Authenticate(ctx, db, secret); err != tokens.ErrInvalid {
		t.Fatalf("revoked token authenticated: %v", err)
	}
	if checkCurrent(t, ctx, db, tok.Principal) {
		t.Fatal("revoked token passed Check")
	}

	// Finishing a session also invalidates active tokens.
	secret2, err := tokens.MintAgentSession(ctx, db, session, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tok2, err := tokens.Authenticate(ctx, db, secret2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE agent_sessions SET state='done',finished_at=now() WHERE id=$1`, session); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Authenticate(ctx, db, secret2); err != tokens.ErrInvalid {
		t.Fatalf("finished session token authenticated: %v", err)
	}
	if checkCurrent(t, ctx, db, tok2.Principal) {
		t.Fatal("finished session token passed Check")
	}
	// Minting for a finished session is refused.
	if _, err := tokens.MintAgentSession(ctx, db, session, time.Hour); err != tokens.ErrInvalid {
		t.Fatalf("minted token for finished session: %v", err)
	}

	// Sweep removes old revoked/expired tokens.
	if _, err := db.Exec(ctx, `UPDATE agent_session_tokens SET revoked_at=now()-interval '8 days' WHERE session_id=$1`, session); err != nil {
		t.Fatal(err)
	}
	if err := tokens.SweepExpiredAgentSessions(ctx, db); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_session_tokens WHERE session_id=$1`, session).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expected swept tokens, left=%d err=%v", left, err)
	}
}
