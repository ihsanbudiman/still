package github

import (
	"errors"
	"strings"
	"testing"

	"still/internal/testdb"
)

func TestSecretsRoundTripAndScopes(t *testing.T) {
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	sealed, err := Seal("ws-1", "private-key", "private material")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open("ws-1", "private-key", sealed)
	if err != nil || got != "private material" {
		t.Fatalf("round trip = %q, %v", got, err)
	}
	// A nonce makes repeated seals differ.
	again, err := Seal("ws-1", "private-key", "private material")
	if err != nil || string(again) == string(sealed) {
		t.Fatal("seal is not randomized")
	}
	secretSealed, err := Seal("ws-1", "webhook-secret", "hook secret")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open("ws-1", "webhook-secret", secretSealed); err != nil || got != "hook secret" {
		t.Fatalf("webhook round trip = %q, %v", got, err)
	}
	if _, err := Open("ws-2", "private-key", sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("wrong workspace scope: %v", err)
	}
	if _, err := Open("ws-1", "webhook-secret", sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("wrong field scope: %v", err)
	}
	if _, err := Seal("ws-1", "other", "x"); err == nil {
		t.Fatal("invalid field accepted")
	}
	if _, err := Open("ws-1", "private-key", nil); err != nil {
		t.Fatalf("empty ciphertext should be empty value: %v", err)
	}

	t.Setenv("STILL_TOTP_KEY", strings.Repeat("cd", 32))
	if _, err := Open("ws-1", "private-key", sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("wrong deployment key: %v", err)
	}
	t.Setenv("STILL_TOTP_KEY", "")
	if _, err := Seal("ws-1", "private-key", "x"); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("missing key: %v", err)
	}
	if _, err := Open("ws-1", "private-key", sealed); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("missing key open: %v", err)
	}
}

func TestVerifyDeploymentKey(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("12", 32))
	if err := VerifyDeploymentKey(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var ws, user string
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ('W') RETURNING id`).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(name,email,password_hash)
		VALUES ('A','a@test.invalid','unused') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin')`, ws, user); err != nil {
		t.Fatal(err)
	}
	keySealed, err := Seal(ws, "private-key", "pem")
	if err != nil {
		t.Fatal(err)
	}
	hookSealed, err := Seal(ws, "webhook-secret", "hook")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO github_connections
		(workspace_id,app_id,private_key_ciphertext,webhook_secret_ciphertext,connected_by,connected_at)
		VALUES ($1,7,$2,$3,$4,now())`, ws, keySealed, hookSealed, user); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDeploymentKey(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STILL_TOTP_KEY", strings.Repeat("34", 32))
	err = VerifyDeploymentKey(ctx, pool)
	if err == nil {
		t.Fatal("expected decryption failure")
	}
	if strings.Contains(err.Error(), ws) || strings.Contains(err.Error(), "pem") || strings.Contains(err.Error(), "hook") {
		t.Fatalf("error leaked secrets: %v", err)
	}
}
