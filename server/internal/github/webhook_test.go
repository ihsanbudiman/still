package github

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"still/internal/api"
)

const routeTestWebhookSecret = "It's a Secret to Everybody"

func routeTestSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *routeTestSite) webhookConnection(appID int64, secret string) (string, string) {
	s.t.Helper()
	sealedKey, err := Seal(s.ws, "private-key", string(s.fake.PrivateKeyPEM))
	if err != nil {
		s.t.Fatal(err)
	}
	var sealedSecret []byte
	if secret != "" {
		sealedSecret, err = Seal(s.ws, "webhook-secret", secret)
		if err != nil {
			s.t.Fatal(err)
		}
	}
	s.exec(`INSERT INTO github_connections(workspace_id,app_id,app_name,app_url,private_key_ciphertext,
		webhook_secret_ciphertext,connected_by,connected_at)
		VALUES($1,$2,'Test App','https://github.example/app',$3,$4,$5,now())`,
		s.ws, appID, sealedKey, sealedSecret, s.admin)
	return s.ws, ""
}

func (s *routeTestSite) webhookSend(body []byte, headers map[string]string, origin string) routeTestResponse {
	s.t.Helper()
	r := httptest.NewRequest("POST", "/api/v1/github/webhook", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	for key, value := range headers {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return routeTestResponse{status: w.Code, body: w.Body.String(), header: w.Header()}
}

func (s *routeTestSite) webhookHeaders(delivery, event, signature string) map[string]string {
	headers := map[string]string{
		"X-GitHub-Delivery":                      delivery,
		"X-GitHub-Event":                         event,
		"X-GitHub-Hook-Installation-Target-Type": "integration",
		"X-GitHub-Hook-Installation-Target-ID":   strconv.FormatInt(s.fake.AppID, 10),
	}
	if signature != "" {
		headers["X-Hub-Signature-256"] = signature
	}
	return headers
}

func TestRouteWebhookOfficialSignatureVector(t *testing.T) {
	const want = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	body := []byte("Hello, World!")
	if got := routeTestSign("It's a Secret to Everybody", body); got != want {
		t.Fatalf("test vector signature %s", got)
	}
	if !routeVerifySignature(want, "It's a Secret to Everybody", body) {
		t.Fatal("official test vector did not verify")
	}
	if routeVerifySignature(want, "wrong", body) || routeVerifySignature("sha256=00", "It's a Secret to Everybody", body) {
		t.Fatal("invalid signatures verified")
	}
}

func TestRouteWebhookDeliverySchedulesOnly(t *testing.T) {
	s := routeTestSetup(t)
	project := s.project("WH", "workspace", s.viewer)
	issueID := s.issue(project, 1, "Webhook issue", "task", project.columns[0], s.member)
	s.webhookConnection(s.fake.AppID, routeTestWebhookSecret)
	repoID := s.value(`INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,
		default_branch) VALUES($1,9001,1001,'acme/app','https://github.example/acme/app','main') RETURNING id`, s.ws)
	s.exec(`INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch) VALUES($1,$2,$3,'main')`,
		s.ws, project.id, repoID)

	body := []byte(`{"repository":{"id":9001}}`)
	headers := s.webhookHeaders("delivery-1", "pull_request", routeTestSign(routeTestWebhookSecret, body))
	first := s.webhookSend(body, headers, "")
	if first.status != http.StatusAccepted || first.body != "" {
		t.Fatalf("valid webhook failed: %d %s", first.status, first.body)
	}
	s.check(`SELECT count(*)=1 FROM github_deliveries WHERE workspace_id=$1 AND delivery_id='delivery-1'`, s.ws)
	s.check(`SELECT last_delivery_at IS NOT NULL FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT requested_at IS NOT NULL FROM github_repositories WHERE id=$1`, repoID)
	s.check(`SELECT requested_at IS NULL FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issueID, project.columns[0])
	s.check(`SELECT count(*)=0 FROM github_branches WHERE repository_id=$1`, repoID)
	s.check(`SELECT count(*)=0 FROM github_pulls WHERE repository_id=$1`, repoID)

	s.exec(`UPDATE github_connections SET last_delivery_at='2020-01-01T00:00:00Z' WHERE workspace_id=$1`, s.ws)
	s.exec(`UPDATE github_repositories SET requested_at='2020-01-01T00:00:00Z' WHERE id=$1`, repoID)
	duplicate := s.webhookSend(body, headers, "")
	if duplicate.status != http.StatusAccepted || duplicate.body != "" {
		t.Fatalf("duplicate webhook failed: %d %s", duplicate.status, duplicate.body)
	}
	s.check(`SELECT count(*)=1 FROM github_deliveries WHERE workspace_id=$1 AND delivery_id='delivery-1'`, s.ws)
	s.check(`SELECT last_delivery_at='2020-01-01T00:00:00Z'::timestamptz FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT requested_at='2020-01-01T00:00:00Z'::timestamptz FROM github_repositories WHERE id=$1`, repoID)

	for i, event := range []string{"installation", "installation_repositories", "repository"} {
		s.exec(`UPDATE github_connections SET requested_at=NULL WHERE workspace_id=$1`, s.ws)
		delivery := fmt.Sprintf("event-%d", i)
		headers := s.webhookHeaders(delivery, event, routeTestSign(routeTestWebhookSecret, []byte(`{}`)))
		resp := s.webhookSend([]byte(`{}`), headers, "")
		if resp.status != http.StatusAccepted {
			t.Fatalf("%s failed: %d %s", event, resp.status, resp.body)
		}
		s.check(`SELECT requested_at IS NOT NULL FROM github_connections WHERE workspace_id=$1`, s.ws)
	}

	s.exec(`UPDATE github_connections SET requested_at=NULL WHERE workspace_id=$1`, s.ws)
	unknownBody := []byte(`{"zen":"keep it simple"}`)
	unknownHeaders := s.webhookHeaders("unknown-1", "ping", routeTestSign(routeTestWebhookSecret, unknownBody))
	unknown := s.webhookSend(unknownBody, unknownHeaders, "")
	if unknown.status != http.StatusAccepted || unknown.body != "" {
		t.Fatalf("unknown event failed: %d %s", unknown.status, unknown.body)
	}
	s.check(`SELECT count(*)=1 FROM github_deliveries WHERE workspace_id=$1 AND delivery_id='unknown-1'`, s.ws)
	s.check(`SELECT requested_at IS NULL FROM github_connections WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT column_id=$2 FROM issues WHERE id=$1`, issueID, project.columns[0])
}

func TestRouteWebhookAuthFailuresAndOrigin(t *testing.T) {
	s := routeTestSetup(t)
	project := s.project("WH", "workspace", s.viewer)
	s.webhookConnection(s.fake.AppID, routeTestWebhookSecret)
	s.exec(`WITH r AS (INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch)
		VALUES($1,9001,1001,'acme/app','https://github.example/acme/app','main') RETURNING id)
		INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch) SELECT $1,$2,id,'main' FROM r`,
		s.ws, project.id)
	body := []byte(`{"repository":{"id":9001}}`)

	validHeaders := s.webhookHeaders("ok-1", "pull_request", routeTestSign(routeTestWebhookSecret, body))
	valid := s.webhookSend(body, validHeaders, "")
	if valid.status != http.StatusAccepted {
		t.Fatalf("valid delivery failed: %d %s", valid.status, valid.body)
	}
	// Origin is ignored: both a browser origin and no Origin are accepted.
	if withOrigin := s.webhookSend(body, s.webhookHeaders("ok-2", "pull_request", routeTestSign(routeTestWebhookSecret, body)), "https://evil.example"); withOrigin.status != http.StatusAccepted {
		t.Fatalf("webhook with Origin rejected: %d %s", withOrigin.status, withOrigin.body)
	}

	missingSig := s.webhookSend(body, s.webhookHeaders("bad-1", "pull_request", ""), "")
	wrongSig := s.webhookSend(body, s.webhookHeaders("bad-2", "pull_request", routeTestSign("wrong-secret", body)), "")
	unknownAppHeaders := s.webhookHeaders("bad-3", "pull_request", routeTestSign(routeTestWebhookSecret, body))
	unknownAppHeaders["X-GitHub-Hook-Installation-Target-ID"] = "999999"
	unknownApp := s.webhookSend(body, unknownAppHeaders, "")

	// A connection with no webhook secret answers exactly like a bad signature.
	sealedKey, err := Seal(s.otherWS, "private-key", string(s.fake.PrivateKeyPEM))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`INSERT INTO github_connections(workspace_id,app_id,app_name,app_url,private_key_ciphertext,
		connected_by,connected_at) VALUES($1,7777,'No Secret','https://github.example/app',$2,$3,now())`,
		s.otherWS, sealedKey, s.outside)
	noSecretHeaders := s.webhookHeaders("bad-4", "pull_request", routeTestSign("anything", body))
	noSecretHeaders["X-GitHub-Hook-Installation-Target-ID"] = "7777"
	noSecret := s.webhookSend(body, noSecretHeaders, "")

	for name, resp := range map[string]routeTestResponse{
		"missing": missingSig, "wrong": wrongSig, "unknown": unknownApp, "no-secret": noSecret,
	} {
		errResp := routeTestDecode[api.APIError](t, resp, 401)
		if errResp.Code != "invalid_signature" || errResp.Message != "Invalid webhook signature." {
			t.Fatalf("%s: wrong 401 body: %+v", name, errResp)
		}
		if resp.body != missingSig.body {
			t.Fatalf("%s: response differs from missing signature: %s vs %s", name, resp.body, missingSig.body)
		}
	}
	s.check(`SELECT count(*)=2 FROM github_deliveries WHERE workspace_id=$1`, s.ws)
	s.check(`SELECT count(*)=0 FROM github_deliveries WHERE workspace_id=$1 AND delivery_id LIKE 'bad-%'`, s.ws)

	// Other required headers are validated after the signature header.
	badType := s.webhookHeaders("bad-5", "pull_request", routeTestSign(routeTestWebhookSecret, body))
	badType["X-GitHub-Hook-Installation-Target-Type"] = "app"
	routeTestExpect(t, s.webhookSend(body, badType, ""), 400)
	noDelivery := s.webhookHeaders("", "pull_request", routeTestSign(routeTestWebhookSecret, body))
	routeTestExpect(t, s.webhookSend(body, noDelivery, ""), 400)
}

func TestRouteWebhookOversizedAndBusy(t *testing.T) {
	s := routeTestSetup(t)
	s.webhookConnection(s.fake.AppID, routeTestWebhookSecret)
	big := make([]byte, routeWebhookMaxBody+1)
	r := httptest.NewRequest("POST", "/api/v1/github/webhook", bytes.NewReader(big))
	for key, value := range s.webhookHeaders("big", "push", "sha256=00") {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if errResp := routeTestDecode[api.APIError](t, routeTestResponse{status: w.Code, body: w.Body.String()}, 413); errResp.Code != "payload_too_large" {
		t.Fatalf("wrong oversized response: %+v", errResp)
	}
	// Unknown Content-Length takes the MaxBytesReader path too.
	r = httptest.NewRequest("POST", "/api/v1/github/webhook", bytes.NewReader(big))
	r.ContentLength = -1
	for key, value := range s.webhookHeaders("big", "push", "sha256=00") {
		r.Header.Set(key, value)
	}
	w = httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked oversized body: %d %s", w.Code, w.Body.String())
	}

	for i := 0; i < cap(routeWebhookSlots); i++ {
		routeWebhookSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(routeWebhookSlots); i++ {
			<-routeWebhookSlots
		}
	}()
	r = httptest.NewRequest("POST", "/api/v1/github/webhook", bytes.NewReader([]byte(`{}`)))
	w = httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy webhook: %d %s", w.Code, w.Body.String())
	}
}
