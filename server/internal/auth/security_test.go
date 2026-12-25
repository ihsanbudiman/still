package auth

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

const setupProof = `{"password":"` + testPassword + `"}`

func TestOptionalEnrollmentAndFactorManagement(t *testing.T) {
	s := newIdentitySite(t)
	first := sessionCookie(t, s.post("auth/login", loginJSON, nil, 200))
	other := sessionCookie(t, s.post("auth/login", loginJSON, nil, 200))
	const setupPath = "me/security/setup"
	const confirmPath = "me/security/confirm"
	setup := decodeBody[api.TotpSetup](t, s.post(setupPath, setupProof, first, 200))
	proof := factorProof(testCode(t, setup.Secret, time.Now()))
	s.post(confirmPath, proof, other, 400)
	s.exec(`UPDATE totp_setups SET expires_at=statement_timestamp()`)
	s.post(confirmPath, proof, first, 400)
	setup = decodeBody[api.TotpSetup](t, s.post(setupPath, setupProof, first, 200))
	s.post(confirmPath, factorProof("wrong"), first, 400)
	s.check(`SELECT attempts=1 AND NOT EXISTS(SELECT FROM totp_factors) FROM totp_setups`)
	confirmed := s.post(confirmPath, factorProof(testCode(t, setup.Secret, time.Now())), first, 200)
	kit := decodeBody[api.RecoveryKit](t, confirmed)
	codes := kit.RecoveryCodes
	if len(codes) != 10 || setup.SessionTag == nil || kit.SessionTag == *setup.SessionTag {
		t.Fatal("missing recovery codes")
	}
	s.check(`SELECT count(*)=1 AND bool_and(second_factor) AND NOT EXISTS(SELECT FROM totp_setups)
		AND EXISTS(SELECT FROM recovery_codes WHERE code_hash=$1) FROM sessions`, tokenHash(codes[0]))
	for _, stale := range []*http.Cookie{first, other} {
		call(t, s.mux, "GET", "me", "", stale, 401)
	}
	current := sessionCookie(t, confirmed)
	security := call(t, s.mux, "GET", "me/security", "", current, 200)
	state := decodeBody[api.AccountSecurity](t, security)
	if state.SessionTag == "" || kit.SessionTag != state.SessionTag || state.ReplacementUntil != nil {
		t.Fatal("invalid session marker or recovery window after enrollment")
	}
	if !state.Enabled || !state.Available || state.Required || state.RecoveryCount != 10 || strings.Contains(security.Body.String(), setup.Secret) || strings.Contains(security.Body.String(), codes[0]) {
		t.Fatal("inaccurate or unsafe security summary")
	}
	s.exec(`UPDATE workspaces SET require_totp=true`)
	s.post("me/security/disable", factorProof(codes[0]), current, 409)
	s.exec(`UPDATE workspaces SET require_totp=false`)
	rotated := s.post("me/security/recovery-codes", factorProof(codes[0]), current, 200)
	next := decodeBody[api.RecoveryKit](t, rotated)
	fresh := next.RecoveryCodes
	if len(fresh) != 10 || next.SessionTag == kit.SessionTag {
		t.Fatal("missing rotated recovery kit")
	}
	call(t, s.mux, "GET", "me", "", current, 401)
	current = sessionCookie(t, rotated)
	if state := s.securityState(current); state.SessionTag != next.SessionTag || state.ReplacementUntil != nil {
		t.Fatal("rotated kit does not match session or granted a replacement window")
	}
	s.post("me/security/disable", factorProof(codes[1]), current, 400)
	disabled := s.post("me/security/disable", factorProof(fresh[0]), current, 204)
	s.check(`SELECT NOT EXISTS(SELECT FROM totp_factors) AND NOT EXISTS(SELECT FROM recovery_codes)
		AND (SELECT count(*)=1 AND NOT bool_or(second_factor) FROM sessions)`)
	call(t, s.mux, "GET", "me", "", sessionCookie(t, disabled), 200)
	s.post("auth/login", loginJSON, nil, 200)
	s.noLeaks(setup.Secret, codes[0], fresh[0], current.Value)
}

func (s *identitySite) securityState(cookie *http.Cookie) api.AccountSecurity {
	s.t.Helper()
	me := decodeBody[api.Me](s.t, call(s.t, s.mux, "GET", "me", "", cookie, 200))
	state := decodeBody[api.AccountSecurity](s.t, call(s.t, s.mux, "GET", "me/security", "", cookie, 200))
	if me.SessionTag == nil || *me.SessionTag == "" || *me.SessionTag != state.SessionTag {
		s.t.Fatal("missing or inconsistent session marker")
	}
	s.check(`SELECT session_tag=$2 FROM sessions WHERE token_hash=$1`, tokenHash(cookie.Value), state.SessionTag)
	return state
}

func TestReplaceRequiredFactorAfterLastRecoveryLogin(t *testing.T) {
	s := newIdentitySite(t)
	first, codes, original := s.required()
	s.exec(`DELETE FROM recovery_codes WHERE code_hash<>$1`, tokenHash(codes[0]))
	login := s.post("auth/challenge", answer(s.pending(), codes[0]), nil, 200)
	result := decodeBody[api.ChallengeResult](t, login)
	current := sessionCookie(t, login)
	state := s.securityState(current)
	if !state.Required || !state.Enabled || state.RecoveryCount != 0 || state.ReplacementUntil == nil ||
		result.Me.SessionTag == nil || *result.Me.SessionTag != state.SessionTag {
		t.Fatal("missing session-bound recovery window")
	}
	s.check(`SELECT recovery_verified_at+interval '5 minutes'=$2 FROM sessions WHERE token_hash=$1`,
		tokenHash(current.Value), *state.ReplacementUntil)
	if s.securityState(original).ReplacementUntil != nil {
		t.Fatal("recovery verification leaked to another session")
	}
	const start, confirm = "me/security/setup", "me/security/confirm"
	s.post(start, setupProof, original, 400)
	s.post(start, `{"password":"wrong"}`, current, 400)
	s.post("me/security/disable", factorProof(codes[0]), current, 409)
	setup := decodeBody[api.TotpSetup](t, s.post(start, setupProof, current, 200))
	if setup.SessionTag == nil || *setup.SessionTag != state.SessionTag || setup.Secret == first.Enrollment.Secret {
		t.Fatal("replacement not bound to the recovered session or seed not fresh")
	}
	proof := factorProof(testCode(t, setup.Secret, time.Now()))
	s.post(confirm, proof, original, 400)
	s.post(confirm, strings.Replace(proof, testPassword, "wrong", 1), current, 400)
	s.post(confirm, factorProof(codes[0]), current, 400)
	s.check(`SELECT replacing AND attempts=1 FROM totp_setups WHERE session_hash=$1`, tokenHash(current.Value))
	s.exec(`UPDATE totp_setups SET replacing=false`)
	s.post(confirm, proof, current, 400)
	s.exec(`UPDATE totp_setups SET replacing=true`)

	// The old authenticator still works until a valid confirmation commits.
	oldCode := testCode(t, first.Enrollment.Secret, time.Now().Add(30*time.Second))
	oldLogin := s.post("auth/challenge", answer(s.pending(), oldCode), nil, 200)
	other := sessionCookie(t, oldLogin)
	if s.securityState(other).ReplacementUntil != nil {
		t.Fatal("app login granted a recovery window")
	}
	pending := s.pending()
	w := s.post(confirm, factorProof(testCode(t, setup.Secret, time.Now())), current, 200)
	kit := decodeBody[api.RecoveryKit](t, w)
	next := s.securityState(sessionCookie(t, w))
	if !next.Enabled || !next.Required || next.ReplacementUntil != nil || next.RecoveryCount != 10 ||
		len(kit.RecoveryCodes) != 10 || next.SessionTag != kit.SessionTag || next.SessionTag == state.SessionTag {
		t.Fatal("replacement did not rotate the kit and session")
	}
	for _, stale := range []*http.Cookie{original, current, other} {
		call(t, s.mux, "GET", "me", "", stale, 401)
	}
	s.check(`SELECT (SELECT count(*)=1 FROM audit_log WHERE action='totp.replace')
		AND NOT EXISTS(SELECT FROM totp_setups) AND NOT EXISTS(SELECT FROM login_challenges)
		AND (SELECT count(*)=1 AND bool_and(second_factor) FROM sessions)`)
	s.post("auth/challenge", answer(pending, kit.RecoveryCodes[0]), nil, 400)
	fresh := testCode(t, setup.Secret, time.Now().Add(30*time.Second))
	s.post("auth/challenge", answer(s.pending(), fresh), nil, 200)
	s.noLeaks(first.Enrollment.Secret, setup.Secret, codes[0], kit.RecoveryCodes[0], current.Value)
}

func TestReplacementRecoveryRetryAndExpiry(t *testing.T) {
	s := newIdentitySite(t)
	_, codes, cookie := s.required()
	const start = "me/security/setup"
	s.post(start, `{"password":"`+testPassword+`","replacing":true}`, cookie, 400)
	s.post(start, factorProof("invalid"), cookie, 400)
	s.check(`SELECT NOT EXISTS(SELECT FROM totp_setups) AND (SELECT count(*)=10 FROM recovery_codes)`)
	s.post(start, factorProof(codes[0]), cookie, 200)
	before := s.securityState(cookie)
	if before.ReplacementUntil == nil || before.RecoveryCount != 9 {
		t.Fatal("successful recovery proof must allow retry")
	}
	s.post(start, setupProof, cookie, 200)
	after := s.securityState(cookie)
	if after.ReplacementUntil == nil || !after.ReplacementUntil.Equal(*before.ReplacementUntil) {
		t.Fatal("retry extended or removed the recovery window")
	}
	s.exec(`UPDATE sessions SET recovery_verified_at=statement_timestamp()-interval '5 minutes'`)
	if s.securityState(cookie).ReplacementUntil != nil {
		t.Fatal("expired verification still advertised")
	}
	s.post(start, setupProof, cookie, 400)
	s.post(start, factorProof(codes[0]), cookie, 400)
	setup := decodeBody[api.TotpSetup](t, s.post(start, factorProof(codes[1]), cookie, 200))
	w := s.post("me/security/confirm", factorProof(testCode(t, setup.Secret, time.Now())), cookie, 200)
	kit := decodeBody[api.RecoveryKit](t, w)
	c := s.pending()
	s.post("auth/challenge", answer(c, codes[2]), nil, 400)
	s.post("auth/challenge", answer(c, kit.RecoveryCodes[0]), nil, 200)
}

func TestReplacementAppProofAndAttemptLimit(t *testing.T) {
	s := newIdentitySite(t)
	first, _, cookie := s.required()
	const start, confirm = "me/security/setup", "me/security/confirm"
	code := testCode(t, first.Enrollment.Secret, time.Now().Add(30*time.Second))
	setup := decodeBody[api.TotpSetup](t, s.post(start, factorProof(code), cookie, 200))
	s.post(start, factorProof(code), cookie, 400)
	s.post(start, setupProof, cookie, 400)
	for range 5 {
		s.post(confirm, factorProof("incorrect"), cookie, 400)
	}
	s.post(confirm, factorProof(testCode(t, setup.Secret, time.Now())), cookie, 400)
	s.check(`SELECT replacing AND attempts=5 AND (SELECT count(*)=10 FROM recovery_codes)
		AND NOT EXISTS(SELECT FROM audit_log WHERE action='totp.replace') FROM totp_setups`)
	if s.securityState(cookie).ReplacementUntil != nil {
		t.Fatal("app proof granted a recovery window")
	}
}

func TestRequiredChallengeFreshnessAndThrottle(t *testing.T) {
	s := newIdentitySite(t)
	old := sessionCookie(t, s.post("auth/login", loginJSON, nil, 200))
	s.exec(`UPDATE workspaces SET require_totp=true`)
	call(t, s.mux, "GET", "me", "", old, 401)
	s.register("")
	s.post("auth/login", loginJSON, nil, 503)
	s.register(strings.Repeat("cd", 32))
	expired := s.pending()
	s.exec(`UPDATE login_challenges SET expires_at=statement_timestamp()`)
	s.post("auth/challenge", answer(expired, "123456"), nil, 400)
	stale := s.pending()
	if stale.Enrollment == nil {
		t.Fatal("missing setup")
	}
	s.exec(`UPDATE memberships SET auth_version=auth_version+1`)
	s.post("auth/challenge", answer(stale, testCode(t, stale.Enrollment.Secret, time.Now())), nil, 400)
	s.exec(`UPDATE memberships SET active=false`)
	s.post("auth/login", loginJSON, nil, 401)
	s.exec(`UPDATE memberships SET active=true`)
	// Multi-challenge attempts share an account limit. Each individual
	// token also stops accepting proofs once its five attempts are spent.
	s.register(strings.Repeat("cd", 32))
	for range 2 {
		c := s.pending()
		for range 5 {
			s.post("auth/challenge", answer(c, "not-a-code"), nil, 400)
		}
		s.check(`SELECT attempts=5 FROM login_challenges WHERE token_hash=$1`, tokenHash(c.Challenge))
		s.post("auth/challenge", answer(c, testCode(t, c.Enrollment.Secret, time.Now())), nil, 400)
	}
	c := s.pending()
	w := s.post("auth/challenge", answer(c, "invalid"), nil, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing throttle delay")
	}
	s.check(`SELECT NOT EXISTS(SELECT FROM totp_factors) AND (SELECT count(*)=1 FROM sessions)`)
}

func TestConcurrentFactorProofsAndMissingKey(t *testing.T) {
	s := newIdentitySite(t)
	first, codes, cookie := s.required()
	secret := first.Enrollment.Secret
	s.post("auth/challenge", answer(first, codes[0]), nil, 400)
	one, two := s.pending(), s.pending()
	if one.Enrollment != nil || two.Enrollment != nil {
		t.Fatal("existing seed reissued")
	}
	// Race another fresh time step across different valid challenges.
	code := testCode(t, secret, time.Now().Add(30*time.Second))
	s.once("auth/challenge", answer(one, code), answer(two, code), 200)
	a, b := s.pending(), s.pending()
	s.once("auth/challenge", answer(a, codes[0]), answer(b, codes[0]), 200)
	s.check(`SELECT (SELECT count(*)=9 FROM recovery_codes) AND (SELECT count(*)=3 AND bool_and(second_factor) FROM sessions)`)
	next := s.pending()
	s.post("auth/challenge", answer(next, codes[0]), nil, 400)
	// A disabled policy does not disable a previously enrolled factor.
	s.exec(`UPDATE workspaces SET require_totp=false`)
	s.register("")
	s.post("auth/login", loginJSON, nil, 503)
	s.post("auth/challenge", answer(next, codes[1]), nil, 503)
	state := decodeBody[api.AccountSecurity](t, call(t, s.mux, "GET", "me/security", "", cookie, 200))
	if state.Available || !state.Enabled {
		t.Fatal("missing key masked enrollment")
	}
	s.register(strings.Repeat("ab", 32))
	s.post("auth/challenge", answer(next, codes[1]), nil, 503)
	s.register(strings.Repeat("cd", 32))
	w := s.post("auth/challenge", answer(next, codes[1]), nil, 200)
	if strings.Contains(w.Body.String(), "recoveryCodes") || strings.Contains(w.Body.String(), secret) {
		t.Fatal("repeat login exposed enrollment material")
	}
	s.post("auth/challenge", answer(next, codes[2]), nil, 400)
	s.noLeaks(first.Challenge, secret, codes[0], codes[1], cookie.Value)
}

func TestPasswordChangeRevokesOldAuthority(t *testing.T) {
	s := newIdentitySite(t)
	_, codes, c := s.required()
	pending := s.pending()
	resetToken := s.resetLink()
	body := `{"currentPassword":"` + testPassword + `","password":"` + newPassword + `"`
	s.post("me/password", body+`}`, c, 400)
	proof := body + `,"code":"` + codes[0] + `"}`
	s.post("me/password", strings.Replace(proof, testPassword, "wrong", 1), c, 400)
	s.check(`SELECT count(*)=10 FROM recovery_codes`)
	s.exec(`INSERT INTO personal_tokens(workspace_id,user_id,name,prefix,hash,expires_at)
		SELECT workspace_id,user_id,'Before','still_pat_before',sha256('before'),now()+interval '1 day' FROM memberships`)
	w := s.post("me/password", proof, c, 204)
	s.check(`SELECT bool_and(revoked_at IS NOT NULL) FROM personal_tokens`)
	call(t, s.mux, "GET", "me", "", c, 401)
	call(t, s.mux, "GET", "me", "", sessionCookie(t, w), 200)
	s.post("auth/challenge", answer(pending, codes[1]), nil, 400)
	s.post("auth/password/reset", resetBody(resetToken), nil, 400)
	s.post("auth/login", loginJSON, nil, 401)
	s.post("auth/login", strings.Replace(loginJSON, testPassword, newPassword, 1), nil, 202)
	s.check(`SELECT count(*)=1 AND bool_and(second_factor) AND (SELECT count(*)=9 FROM recovery_codes) FROM sessions`)
	s.noLeaks(resetToken, codes[0], pending.Challenge)
}

func TestPasswordOnlyChangeWithoutMFAKey(t *testing.T) {
	s := newIdentitySite(t)
	s.register("")
	cookie := sessionCookie(t, s.post("auth/login", loginJSON, nil, 200))
	s.post("me/security/setup", setupProof, cookie, 503)
	s.post("me/password", `{"currentPassword":"`+testPassword+`","password":"short"}`, cookie, 400)
	w := s.post("me/password", `{"currentPassword":"`+testPassword+`","password":"`+newPassword+`"}`, cookie, 204)
	call(t, s.mux, "GET", "me", "", cookie, 401)
	call(t, s.mux, "GET", "me", "", sessionCookie(t, w), 200)
	s.post("auth/login", strings.Replace(loginJSON, testPassword, newPassword, 1), nil, 200)
}
