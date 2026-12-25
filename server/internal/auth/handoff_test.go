package auth

import (
	"strings"
	"testing"

	"still/internal/api"
)

func (s *identitySite) resetLink() string {
	s.t.Helper()
	token := randomToken()
	s.exec(`INSERT INTO account_handoffs(workspace_id,kind,email,user_id,auth_version,token_hash,issued_by,expires_at)
		SELECT m.workspace_id,'reset',u.email,u.id,m.auth_version,$1,u.id,now()+interval '10 minutes'
		FROM memberships m JOIN users u ON u.id=m.user_id WHERE u.email='admin@test.invalid'`, tokenHash(token))
	return token
}

func resetBody(token string) string {
	return `{"token":"` + token + `","password":"` + newPassword + `"}`
}

func (s *identitySite) invite(email, role string) string {
	s.t.Helper()
	token := randomToken()
	s.exec(`INSERT INTO account_handoffs(workspace_id,kind,email,role,token_hash,issued_by,expires_at)
		SELECT workspace_id,'invite',$1,$2,$3,user_id,now()+interval '1 hour' FROM memberships m
		JOIN users u ON u.id=m.user_id WHERE u.email='admin@test.invalid'`, email, role, tokenHash(token))
	return token
}

func invitationBody(token string) string {
	return `{"name":"Invitee","password":"` + newPassword + `","token":"` + token + `"}`
}

func TestRequestsDoNotRegisterOrDisclose(t *testing.T) {
	s := newIdentitySite(t)
	request := func(kind, email string) {
		t.Helper()
		w := s.post("auth/requests", `{"kind":"`+kind+`","email":"`+email+`"}`, nil, 204)
		if w.Body.Len() != 0 || len(w.Result().Cookies()) != 0 {
			t.Fatal("request exposed account state")
		}
	}
	request("join", "new@test.invalid")
	s.check(`SELECT NOT EXISTS(SELECT FROM account_requests)`)
	s.exec(`UPDATE workspaces SET join_domain='test.invalid'`)
	for _, email := range []string{"new@test.invalid.evil", "new@sub.test.invalid", "new@other.invalid", "new@othertest.invalid", "unknown", "admin@test.invalid", "x@example.invalid@test.invalid"} {
		request("join", email)
	}
	request("reset", "new@test.invalid")
	s.exec(`UPDATE memberships SET active=false`)
	request("reset", "admin@test.invalid")
	s.check(`SELECT NOT EXISTS(SELECT FROM account_requests)`)
	s.exec(`UPDATE memberships SET active=true`)
	for range 2 {
		request("join", "  New@TEST.invalid ")
		request("reset", "Admin@test.invalid")
	}
	s.check(`SELECT count(*)=2 AND bool_or(kind='join' AND email='new@test.invalid') AND bool_or(kind='reset' AND email='admin@test.invalid')
		AND (SELECT count(*)=1 FROM users) AND NOT EXISTS(SELECT FROM sessions) AND NOT EXISTS(SELECT FROM account_handoffs) FROM account_requests`)
	s.exec(`INSERT INTO workspaces(name,join_domain) VALUES('Ambiguous','test.invalid')`)
	request("join", "also@test.invalid")
	s.check(`SELECT count(*)=2 FROM account_requests`)
}

func TestInvitationAuthorityAndSingleUse(t *testing.T) {
	s := newIdentitySite(t)
	const path = "auth/invitations/accept"
	s.exec(`INSERT INTO projects(workspace_id,key,name,lead_id,visibility)
		SELECT workspace_id,p.key,p.key,user_id,p.visibility FROM memberships
		CROSS JOIN (VALUES ('AA','workspace'),('BB','private')) p(key,visibility)`)
	token := s.invite("new@test.invalid", "viewer")
	body := invitationBody(token)
	s.post("auth/password/reset", resetBody(token), nil, 400)
	s.exec(`UPDATE memberships SET role='member'`)
	s.post(path, body, nil, 400)
	s.exec(`UPDATE memberships SET role='admin',active=false`)
	s.post(path, body, nil, 400)
	s.exec(`UPDATE memberships SET active=true`)
	s.check(`SELECT used_at IS NULL AND (SELECT count(*)=1 FROM users) FROM account_handoffs`)
	s.once(path, body, body, 204)
	s.post(path, body, nil, 400)
	s.check(`SELECT used_at IS NOT NULL AND revoked_at IS NULL AND NOT EXISTS(SELECT FROM sessions) FROM account_handoffs`)
	s.check(`SELECT bool_and(revision=CASE visibility WHEN 'workspace' THEN 2 ELSE 1 END) FROM projects`)
	login := strings.NewReplacer("Admin@", "new@", testPassword, newPassword).Replace(loginJSON)
	w := s.post("auth/login", login, nil, 200)
	me := decodeBody[api.Me](t, w)
	if me.Role != "viewer" || me.User.Name != "Invitee" {
		t.Fatal("did not inherit authorized role")
	}
	call(t, s.mux, "GET", "members", "", sessionCookie(t, w), 403)
	s.noLeaks(token)
}

func TestHandoffExpiryRevocationAndState(t *testing.T) {
	s := newIdentitySite(t)
	const path = "auth/invitations/accept"
	expired := s.invite("old@test.invalid", "admin")
	s.exec(`UPDATE account_handoffs SET created_at=now()-interval '1 hour',expires_at=now()-interval '1 minute'`)
	s.post(path, invitationBody(expired), nil, 400)
	revoked := s.invite("revoked@test.invalid", "member")
	s.exec(`UPDATE account_handoffs SET revoked_at=now()`)
	s.post(path, invitationBody(revoked), nil, 400)
	existing := s.invite("admin@test.invalid", "viewer")
	s.post(path, invitationBody(existing), nil, 400)
	reset := s.resetLink()
	s.exec(`UPDATE memberships SET auth_version=auth_version+1`)
	s.post("auth/password/reset", resetBody(reset), nil, 400)
	s.check(`SELECT NOT EXISTS(SELECT FROM account_handoffs WHERE used_at IS NOT NULL) AND (SELECT count(*)=1 FROM users)`)
	s.post("auth/login", loginJSON, nil, 200)
}

func TestConcurrentResetRetainsFactorAndRevokesPreviousAuthority(t *testing.T) {
	s := newIdentitySite(t)
	_, codes, cookie := s.required()
	pending := s.pending()
	link := s.resetLink()
	body := resetBody(link)
	const path = "auth/password/reset"
	// Failure writing the append-only audit must not spend the handoff or
	// partially apply the credential change.
	s.exec(`INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,expires_at)
		SELECT workspace_id,user_id,'Before','still_pat_before',sha256('before'),now()+interval '1 day' FROM memberships`)
	s.exec(`ALTER TABLE audit_log ADD CONSTRAINT refuse_reset CHECK (action<>'password.reset')`)
	s.post(path, body, nil, 500)
	s.check(`SELECT used_at IS NULL AND EXISTS(SELECT FROM sessions) AND EXISTS(SELECT FROM login_challenges) FROM account_handoffs`)
	s.exec(`ALTER TABLE audit_log DROP CONSTRAINT refuse_reset`)
	s.check(`SELECT bool_and(revoked_at IS NULL) FROM personal_tokens`)
	s.once(path, body, body, 204)
	s.post(path, body, nil, 400)
	s.check(`SELECT bool_and(revoked_at IS NOT NULL) FROM personal_tokens`)
	s.check(`SELECT NOT EXISTS(SELECT FROM sessions) AND NOT EXISTS(SELECT FROM login_challenges)
		AND EXISTS(SELECT FROM totp_factors) AND (SELECT count(*)=10 FROM recovery_codes)`)
	call(t, s.mux, "GET", "me", "", cookie, 401)
	s.post("auth/challenge", answer(pending, codes[0]), nil, 400)
	s.post("auth/login", loginJSON, nil, 401)
	challenge := decodeBody[api.LoginChallenge](t, s.post("auth/login", strings.Replace(loginJSON, testPassword, newPassword, 1), nil, 202))
	if challenge.Enrollment != nil {
		t.Fatal("reset bypassed the existing factor")
	}
	s.post("auth/challenge", answer(challenge, codes[0]), nil, 200)
	s.noLeaks(link, pending.Challenge, codes[0])
}

func TestVerifyDeploymentKey(t *testing.T) {
	s := newIdentitySite(t)
	s.register("")
	if err := VerifyDeploymentKey(t.Context(), s.pool); err != nil {
		t.Fatal("required a key without factors")
	}
	correct := strings.Repeat("cd", 32)
	s.register(correct)
	first, _, _ := s.required()
	if err := VerifyDeploymentKey(t.Context(), s.pool); err != nil {
		t.Fatal("correct key failed")
	}
	for _, key := range []string{"", strings.Repeat("ef", 32)} {
		t.Setenv("STILL_TOTP_KEY", key)
		err := VerifyDeploymentKey(t.Context(), s.pool)
		if err == nil || !strings.Contains(err.Error(), "STILL_TOTP_KEY") || strings.Contains(err.Error(), first.Enrollment.Secret) || (key != "" && strings.Contains(err.Error(), key)) {
			t.Fatal("missing or unsafe deployment key diagnostic")
		}
	}
	t.Setenv("STILL_TOTP_KEY", correct)
	s.exec(`UPDATE totp_factors SET secret_ciphertext=set_byte(secret_ciphertext,0,get_byte(secret_ciphertext,0)#1)`)
	if err := VerifyDeploymentKey(t.Context(), s.pool); err == nil {
		t.Fatal("corrupt backup accepted")
	}
}
