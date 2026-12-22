package main

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"still/internal/testdb"
)

func TestServeRejectsUnreadableEnrollmentBeforeOpeningTheApplication(t *testing.T) {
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
	// A fresh workspace can pass the preflight and reaches the web directory check.
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "WEB_DIR") {
		t.Fatal("fresh installation rejected before web startup")
	}
	_, err = pool.Exec(t.Context(), `
        INSERT INTO workspaces(name) VALUES ('Test');
        INSERT INTO users(name,email,password_hash) VALUES ('Sample','owner@test.invalid','unused');
        INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
        INSERT INTO totp_factors(workspace_id,user_id,secret_ciphertext,last_step)
        SELECT workspace_id,user_id,decode(repeat('cd',60),'hex'),1 FROM memberships;`)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "STILL_TOTP_KEY") {
		t.Fatal("serve did not fail closed on an unreadable enrollment")
	}
}
