package main

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"still/internal/testdb"
)

func TestServeAIStartupConfiguration(t *testing.T) {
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

	t.Setenv("STILL_AI_PROVIDER", "not-a-provider")
	t.Setenv("STILL_AI_MODELS", "test-model")
	t.Setenv("STILL_AI_API_KEY", "super-secret-ai-key")
	t.Setenv("STILL_AI_BASE_URL", "https://still.test")
	err = run(t.Context(), []string{"serve"})
	if err == nil || !strings.Contains(err.Error(), "AI configuration") || strings.Contains(err.Error(), "super-secret-ai-key") {
		t.Fatalf("invalid AI configuration error: %v", err)
	}
	// An absent configuration is normal and startup continues to the web root.
	for _, name := range []string{"STILL_AI_PROVIDER", "STILL_AI_MODELS", "STILL_AI_API_KEY", "STILL_AI_BASE_URL"} {
		t.Setenv(name, "")
	}
	if err := run(t.Context(), []string{"serve"}); err == nil || !strings.Contains(err.Error(), "WEB_DIR") {
		t.Fatalf("absent AI configuration did not start normally: %v", err)
	}
}
