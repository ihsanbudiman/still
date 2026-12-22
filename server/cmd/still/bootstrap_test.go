package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/testdb"
)

func invokeBootstrap(t *testing.T, pool *pgxpool.Pool, input string, pipe bool) error {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.WriteString(input); err != nil {
		t.Fatal(err)
	}
	w.Close()
	var output bytes.Buffer
	err = runBootstrap(t.Context(), pool, r, &output, pipe)
	if strings.Contains(output.String(), "fixture") || err != nil && strings.Contains(err.Error(), "fixture") {
		t.Fatal("bootstrap exposed input")
	}
	return err
}

func TestBootstrapRefusesInvalidInput(t *testing.T) {
	for _, input := range []string{
		"fixture\nAdmin\n", "fixture\nAdmin\nadmin@test.invalid\nshort\n",
		"fixture\nAdmin\ninvalid\nfixture-password\n", " \nAdmin\nadmin@test.invalid\nfixture-password\n",
	} {
		if err := invokeBootstrap(t, nil, input, true); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if err := invokeBootstrap(t, nil, "", false); err == nil || !strings.Contains(err.Error(), "--stdin") {
		t.Fatal("piped input must be explicit")
	}
}

func TestBootstrapPipe(t *testing.T) {
	pool := testdb.New(t)
	const input = "Workspace fixture\r\nAdmin fixture\r\nADMIN@test.invalid\r\nfixture-password\r\n"
	if err := invokeBootstrap(t, pool, input, true); err != nil {
		t.Fatal(err)
	}
	var correct bool
	err := pool.QueryRow(t.Context(), `SELECT w.name='Workspace fixture' AND u.name='Admin fixture'
		AND u.email='admin@test.invalid' AND u.password_hash LIKE '$argon2id$%' AND m.role='admin' AND m.active
		FROM memberships m JOIN users u ON u.id=m.user_id JOIN workspaces w ON w.id=m.workspace_id`).Scan(&correct)
	if err != nil || !correct {
		t.Fatal("unexpected administrator")
	}
	if err := invokeBootstrap(t, pool, input, true); err == nil {
		t.Fatal("bootstrap repeated")
	}
}
