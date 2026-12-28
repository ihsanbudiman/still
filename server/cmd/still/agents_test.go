package main

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"still/internal/testdb"
)

func TestServeAgentRunnerAndDeploymentKey(t *testing.T) {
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

	t.Setenv("STILL_AGENT_RUNNER", "unknown")
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "STILL_AGENT_RUNNER") {
		t.Fatalf("invalid runner: %v", err)
	}
	t.Setenv("STILL_AGENT_RUNNER", "fake")
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "WEB_DIR") {
		t.Fatalf("a valid runner did not reach web startup: %v", err)
	}
	// The real runner starts with the server and ends with it.
	web := t.TempDir()
	if err := os.WriteFile(web+"/200.html", []byte("<!doctype html><title>Test</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEB_DIR", web)
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("APP_ORIGIN", "https://example.test")
	for _, value := range []string{"", "instabox", "off"} {
		t.Setenv("STILL_AGENT_RUNNER", value)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		if err := run(ctx, []string{"serve"}); err != nil {
			t.Fatalf("the server with the runner %q did not start and stop cleanly: %v", value, err)
		}
		cancel()
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO workspaces(name) VALUES ('Test');
		INSERT INTO users(name,email,password_hash) VALUES ('Sample','owner@test.invalid','unused');
		INSERT INTO memberships(workspace_id,user_id,role) SELECT w.id,u.id,'admin' FROM workspaces w,users u;
	`); err != nil {
		t.Fatal(err)
	}
	// Both kinds of saved keys must be readable.
	for _, sql := range []string{
		`INSERT INTO agent_settings(workspace_id,provider,credentials_ciphertext,connected_by,connected_at)
			SELECT workspace_id,'instabox',decode('00','hex'),user_id,now() FROM memberships`,
		`WITH gone AS (DELETE FROM agent_settings) UPDATE agent_providers SET api_key_ciphertext=decode('00','hex') WHERE id='anthropic'`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{"serve", "migrate"} {
			if err := run(t.Context(), []string{command}); err == nil || !strings.Contains(err.Error(), "STILL_TOTP_KEY") {
				t.Fatalf("%s did not fail closed on unreadable agent credentials: %v", command, err)
			}
		}
	}
}
