package github

import (
	"bytes"
	"log"
	"reflect"
	"strings"
	"testing"

	"still/internal/api"
	"still/internal/github/githubtest"
)

func TestRouteConnectionLifecycleAndSecrets(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	var logs bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldLog)

	responses := []routeTestResponse{}
	send := func(actor, method, path, key string, body any) routeTestResponse {
		r := s.send(actor, method, path, key, body)
		responses = append(responses, r)
		return r
	}

	initial := routeTestDecode[api.GithubConnection](t, s.get("admin", "/admin/github"), 200)
	if initial.Connected || initial.Version != 1 || initial.WebhookUrl != routeTestOrigin+"/api/v1/github/webhook" ||
		initial.WebhookSecretConfigured || len(initial.Repositories) != 0 || initial.AppId != nil {
		t.Fatalf("wrong initial connection view: %+v", initial)
	}

	secret := "It's a Secret to Everybody"
	first := send("admin", "PUT", "/admin/github", "connect", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), WebhookSecret: &secret, ExpectedVersion: 1,
	})
	connected := routeTestDecode[api.GithubConnection](t, first, 200)
	if !connected.Connected || connected.Version != 2 || connected.AppId == nil || *connected.AppId != s.fake.AppID ||
		connected.AppName == nil || *connected.AppName != s.fake.AppName ||
		connected.AppUrl == nil || *connected.AppUrl != s.fake.AppURL ||
		!connected.WebhookSecretConfigured || connected.ConnectedBy == nil || connected.ConnectedBy.Id != s.admin ||
		connected.ConnectedAt == nil || connected.SyncedAt == nil || len(connected.Repositories) != 1 ||
		connected.Repositories[0].FullName != "acme/app" || len(connected.Repositories[0].Links) != 0 ||
		connected.Repositories[0].Version != 1 {
		t.Fatalf("wrong connected view: %+v", connected)
	}
	s.check(`SELECT count(*)=1 FROM audit_log WHERE workspace_id=$1 AND category='workspace' AND action='github.connection.saved' AND project_id IS NULL`, s.ws)
	s.check(`SELECT private_key_ciphertext IS NOT NULL AND webhook_secret_ciphertext IS NOT NULL
		AND position(convert_to($2,'UTF8') IN private_key_ciphertext)=0
		AND position(convert_to($3,'UTF8') IN webhook_secret_ciphertext)=0
		FROM github_connections WHERE workspace_id=$1`, s.ws, strings.TrimSpace(string(s.fake.PrivateKeyPEM)), secret)
	keyPlain, err := Open(s.ws, "private-key", s.bytesValue(`SELECT private_key_ciphertext FROM github_connections WHERE workspace_id=$1`, s.ws))
	if err != nil || keyPlain != strings.TrimSpace(string(s.fake.PrivateKeyPEM)) {
		t.Fatalf("saved private key did not decrypt: %v", err)
	}
	secretPlain, err := Open(s.ws, "webhook-secret", s.bytesValue(`SELECT webhook_secret_ciphertext FROM github_connections WHERE workspace_id=$1`, s.ws))
	if err != nil || secretPlain != secret {
		t.Fatalf("saved webhook secret did not decrypt: %v", err)
	}

	callsBefore := s.fake.Calls(githubtest.RouteApp)
	replay := send("admin", "PUT", "/admin/github", "connect", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), WebhookSecret: &secret, ExpectedVersion: 1,
	})
	replayed := routeTestDecode[api.GithubConnection](t, replay, 200)
	if !reflect.DeepEqual(replayed, connected) {
		t.Fatalf("replay differs:\n%+v\n%+v", replayed, connected)
	}
	if s.fake.Calls(githubtest.RouteApp) != callsBefore {
		t.Fatal("replayed save called GitHub again")
	}
	s.check(`SELECT count(*)=1 FROM audit_log WHERE workspace_id=$1 AND action='github.connection.saved'`, s.ws)
	s.check(`SELECT count(*)=1 FROM idempotency_keys WHERE workspace_id=$1 AND key='connect'`, s.ws)

	oldKey := s.bytesValue(`SELECT private_key_ciphertext FROM github_connections WHERE workspace_id=$1`, s.ws)
	keep := send("admin", "PUT", "/admin/github", "keep-key", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, WebhookSecret: routeTestPtr("new-secret"), ExpectedVersion: 2,
	})
	kept := routeTestDecode[api.GithubConnection](t, keep, 200)
	if kept.Version != 3 || !kept.WebhookSecretConfigured || len(kept.Repositories) != 1 {
		t.Fatalf("keep key failed: %+v", kept)
	}
	if !bytes.Equal(oldKey, s.bytesValue(`SELECT private_key_ciphertext FROM github_connections WHERE workspace_id=$1`, s.ws)) {
		t.Fatal("omitting privateKey changed the saved key")
	}

	replace := send("admin", "PUT", "/admin/github", "replace-key", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)),
		ClearWebhookSecret: routeTestPtr(true), ExpectedVersion: 3,
	})
	replaced := routeTestDecode[api.GithubConnection](t, replace, 200)
	if replaced.Version != 4 || replaced.WebhookSecretConfigured || len(replaced.Repositories) != 1 {
		t.Fatalf("replace key failed: %+v", replaced)
	}
	if bytes.Equal(oldKey, s.bytesValue(`SELECT private_key_ciphertext FROM github_connections WHERE workspace_id=$1`, s.ws)) {
		t.Fatal("replacing the key did not change the ciphertext")
	}

	// Keep project rules when the old App is replaced or disconnected.
	project := s.project("PRJ", "workspace", s.viewer)
	ruleID := s.value(`INSERT INTO github_rule_settings(project_id,workspace_id,updated_by,version)
		VALUES($1,$2,$3,2) RETURNING project_id`, project.id, s.ws, s.admin)
	s.exec(`INSERT INTO github_rules(project_id,event,column_id,enabled) VALUES($1,'pull_opened',$2,true)`,
		ruleID, project.columns[1])

	fake2 := githubtest.New()
	t.Cleanup(fake2.Close)
	fake2.AppID = 5555
	fake2.AppName = "Second App"
	fake2.AppURL = "https://github.example/second"
	fake2.AddInstallation(2002, false)
	fake2.AddRepository(2002, 9002, "acme/new", "main")
	s.service.Options.BaseURL = fake2.URL()
	s.exec(`UPDATE github_connections SET webhook_secret_ciphertext=private_key_ciphertext WHERE workspace_id=$1`, s.ws)
	changeApp := send("admin", "PUT", "/admin/github", "change-app", api.SaveGithubConnectionInput{
		AppId: fake2.AppID, PrivateKey: routeTestPtr(string(fake2.PrivateKeyPEM)), ExpectedVersion: 4,
	})
	changed := routeTestDecode[api.GithubConnection](t, changeApp, 200)
	if changed.Version != 5 || changed.WebhookSecretConfigured || changed.AppId == nil || *changed.AppId != 5555 ||
		changed.AppName == nil || *changed.AppName != "Second App" || len(changed.Repositories) != 1 ||
		changed.Repositories[0].FullName != "acme/new" {
		t.Fatalf("change app failed: %+v", changed)
	}
	s.check(`SELECT count(*)=0 FROM github_repositories WHERE workspace_id=$1 AND full_name='acme/app'`, s.ws)
	s.check(`SELECT count(*)=1 FROM github_rules WHERE project_id=$1`, project.id)

	disconnect := send("admin", "DELETE", "/admin/github", "disconnect", api.GithubVersionInput{ExpectedVersion: 5})
	disconnected := routeTestDecode[api.GithubConnection](t, disconnect, 200)
	if disconnected.Connected || disconnected.Version != 6 || len(disconnected.Repositories) != 0 ||
		disconnected.WebhookSecretConfigured || disconnected.AppId != nil {
		t.Fatalf("disconnect failed: %+v", disconnected)
	}
	s.check(`SELECT count(*)=1 FROM github_connections WHERE workspace_id=$1 AND app_id IS NULL AND version=6`, s.ws)
	s.check(`SELECT count(*)=0 FROM github_repositories WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT count(*)=1 FROM github_rules WHERE project_id=$1`, project.id)
	s.check(`SELECT count(*)=1 FROM audit_log WHERE workspace_id=$1 AND category='workspace' AND action='github.disconnected'`, s.ws)
	replayDelete := send("admin", "DELETE", "/admin/github", "disconnect", api.GithubVersionInput{ExpectedVersion: 5})
	if again := routeTestDecode[api.GithubConnection](t, replayDelete, 200); !reflect.DeepEqual(again, disconnected) {
		t.Fatalf("delete replay differs: %+v", again)
	}
	if s.connectionVersion() != 6 {
		t.Fatal("delete replay changed the version")
	}

	reconnect := send("admin", "PUT", "/admin/github", "reconnect", api.SaveGithubConnectionInput{
		AppId: fake2.AppID, PrivateKey: routeTestPtr(string(fake2.PrivateKeyPEM)), ExpectedVersion: 6,
	})
	reconnected := routeTestDecode[api.GithubConnection](t, reconnect, 200)
	if !reconnected.Connected || reconnected.Version != 7 || len(reconnected.Repositories) != 1 ||
		reconnected.Repositories[0].FullName != "acme/new" || reconnected.WebhookSecretConfigured {
		t.Fatalf("reconnect failed: %+v", reconnected)
	}

	secrets := []string{secret, "new-secret", "BEGIN PRIVATE KEY", "PRIVATE KEY"}
	for i, response := range responses {
		for _, needle := range secrets {
			if strings.Contains(response.body, needle) {
				t.Fatalf("response %d exposed %q: %.300s", i, needle, response.body)
			}
		}
	}
	for _, table := range []string{"audit_log", "idempotency_keys"} {
		for _, needle := range secrets {
			s.check(`SELECT count(*)=0 FROM `+table+` x WHERE strpos(to_jsonb(x)::text,$1)>0`, needle)
		}
	}
	if logs.Len() != 0 {
		for _, needle := range secrets {
			if strings.Contains(logs.String(), needle) {
				t.Fatalf("log exposed %q", needle)
			}
		}
	}
}

func TestRouteConnectionVersionConflictsAndReplayConflict(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	secret := "secret"
	connect := api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), WebhookSecret: &secret, ExpectedVersion: 1,
	}
	first := s.send("admin", "PUT", "/admin/github", "connect", connect)
	saved := routeTestDecode[api.GithubConnection](t, first, 200)
	if saved.Version != 2 {
		t.Fatalf("unexpected version: %+v", saved)
	}
	replay := routeTestDecode[api.GithubConnection](t, s.send("admin", "PUT", "/admin/github", "connect", connect), 200)
	if !reflect.DeepEqual(replay, saved) {
		t.Fatalf("replay mismatch: %+v vs %+v", replay, saved)
	}
	other := connect
	other.WebhookSecret = routeTestPtr("different")
	reuse := routeTestDecode[api.APIError](t, s.send("admin", "PUT", "/admin/github", "connect", other), 409)
	if reuse.Code != "idempotency_conflict" {
		t.Fatalf("wrong reuse code: %+v", reuse)
	}

	stalePut := s.send("admin", "PUT", "/admin/github", "stale-put", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), ExpectedVersion: 1,
	})
	if err := routeTestDecode[api.APIError](t, stalePut, 409); err.Code != "version_conflict" {
		t.Fatalf("wrong stale put: %+v", err)
	}
	staleDelete := s.send("admin", "DELETE", "/admin/github", "stale-delete", api.GithubVersionInput{ExpectedVersion: 1})
	if err := routeTestDecode[api.APIError](t, staleDelete, 409); err.Code != "version_conflict" {
		t.Fatalf("wrong stale delete: %+v", err)
	}
	staleSync := s.send("admin", "POST", "/admin/github/sync", "stale-sync", api.GithubVersionInput{ExpectedVersion: 1})
	if err := routeTestDecode[api.APIError](t, staleSync, 409); err.Code != "version_conflict" {
		t.Fatalf("wrong stale sync: %+v", err)
	}
	s.check(`SELECT count(*)=1 AND bool_and(version=2 AND app_id IS NOT NULL) FROM github_connections WHERE workspace_id=$1`, s.ws)
}

func TestRouteConnectionWrongCredentialsMissingKeyAndAppTaken(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	s.fake.FailNext(githubtest.RouteApp, 401, "")
	bad := s.send("admin", "PUT", "/admin/github", "bad", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), ExpectedVersion: 1,
	})
	if err := routeTestDecode[api.APIError](t, bad, 400); err.Code != "invalid_request" {
		t.Fatalf("wrong bad credential response: %+v", err)
	}
	s.check(`SELECT count(*)=0 FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT count(*)=0 FROM audit_log WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT count(*)=0 FROM idempotency_keys WHERE workspace_id=$1`, s.ws)

	mismatch := s.send("admin", "PUT", "/admin/github", "mismatch", api.SaveGithubConnectionInput{
		AppId: 999999, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), ExpectedVersion: 1,
	})
	if err := routeTestDecode[api.APIError](t, mismatch, 400); err.Code != "invalid_request" {
		t.Fatalf("wrong app mismatch response: %+v", err)
	}
	s.check(`SELECT count(*)=0 FROM github_connections WHERE workspace_id=$1`, s.ws)

	t.Setenv("STILL_TOTP_KEY", "")
	noKey := s.send("admin", "PUT", "/admin/github", "no-key", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: routeTestPtr(string(s.fake.PrivateKeyPEM)), ExpectedVersion: 1,
	})
	if err := routeTestDecode[api.APIError](t, noKey, 409); err.Code != "encryption_key_required" {
		t.Fatalf("wrong missing key response: %+v", err)
	}
	s.check(`SELECT count(*)=0 FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT count(*)=0 FROM audit_log WHERE workspace_id=$1`, s.ws)

	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	routeTestExpect(t, s.connect("ok", 1, ""), 200)
	t.Setenv("STILL_TOTP_KEY", "")
	noKeyKeep := s.send("admin", "PUT", "/admin/github", "no-key-keep", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, ExpectedVersion: 2,
	})
	if err := routeTestDecode[api.APIError](t, noKeyKeep, 409); err.Code != "encryption_key_required" {
		t.Fatalf("wrong missing key keep response: %+v", err)
	}
	s.check(`SELECT count(*)=1 AND bool_and(version=2) FROM github_connections WHERE workspace_id=$1`, s.ws)

	t.Setenv("STILL_TOTP_KEY", strings.Repeat("ab", 32))
	pem := string(s.fake.PrivateKeyPEM)
	taken := s.send("outside", "PUT", "/admin/github", "outside-connect", api.SaveGithubConnectionInput{
		AppId: s.fake.AppID, PrivateKey: &pem, ExpectedVersion: 1,
	})
	if err := routeTestDecode[api.APIError](t, taken, 409); err.Code != "app_id_taken" {
		t.Fatalf("wrong app taken response: %+v", err)
	}
	s.check(`SELECT count(*)=0 FROM github_connections WHERE workspace_id=$1`, s.otherWS)
}

func routeTestPtr[T any](v T) *T { return &v }

func (s *routeTestSite) bytesValue(sql string, args ...any) []byte {
	s.t.Helper()
	var out []byte
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}
