package main

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"still/internal/testdb"
)

func TestServeGithubURLValidationAndDeploymentKey(t *testing.T) {
	pool := testdb.New(t)
	dsn, err := url.Parse(os.Getenv("STILL_TEST_DATABASE_URL"))
	if err != nil || dsn.Host == "" {
		t.Fatal("expected the disposable database URL")
	}
	q := dsn.Query()
	q.Set("search_path", pool.Config().ConnConfig.RuntimeParams["search_path"])
	dsn.RawQuery = q.Encode()
	t.Setenv("DATABASE_URL", dsn.String())
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	t.Setenv("WEB_DIR", t.TempDir()+"/missing")

	t.Setenv("STILL_GITHUB_API_URL", "not a url with secret-token")
	err = run(t.Context(), []string{"serve"})
	if err == nil || !strings.Contains(err.Error(), "STILL_GITHUB_API_URL") ||
		!strings.Contains(err.Error(), "GitHub configuration") || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("invalid GitHub URL error: %v", err)
	}
	t.Setenv("STILL_GITHUB_API_URL", "https://github.example/api/v3")
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "WEB_DIR") {
		t.Fatalf("valid GitHub URL did not reach web startup: %v", err)
	}
	t.Setenv("STILL_GITHUB_API_URL", "")

	if _, err := pool.Exec(t.Context(), `
		INSERT INTO workspaces(name) VALUES ('Test');
		INSERT INTO users(name,email,password_hash) VALUES ('Sample','owner@test.invalid','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
		INSERT INTO github_connections(workspace_id,app_id,private_key_ciphertext,connected_by,connected_at)
		SELECT m.workspace_id,42,decode('00','hex'),m.user_id,now() FROM memberships m;`); err != nil {
		t.Fatal(err)
	}
	err = run(t.Context(), []string{"serve"})
	if err == nil || !strings.Contains(err.Error(), "STILL_TOTP_KEY") {
		t.Fatalf("serve did not fail closed on unreadable GitHub credentials: %v", err)
	}
	err = run(t.Context(), []string{"migrate"})
	if err == nil || !strings.Contains(err.Error(), "STILL_TOTP_KEY") {
		t.Fatalf("migrate did not fail closed on unreadable GitHub credentials: %v", err)
	}
}
