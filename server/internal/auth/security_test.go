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
	codes := decodeBody[api.RecoveryKit](t, confirmed).RecoveryCodes
	if len(codes) != 10 {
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
	if !state.Enabled || !state.Available || state.Required || state.RecoveryCount != 10 || strings.Contains(security.Body.String(), setup.Secret) || strings.Contains(security.Body.String(), codes[0]) {
		t.Fatal("inaccurate or unsafe security summary")
	}
	s.exec(`UPDATE workspaces SET require_totp=true`)
	s.post("me/security/disable", factorProof(codes[0]), current, 409)
	s.exec(`UPDATE workspaces SET require_totp=false`)
	rotated := s.post("me/security/recovery-codes", factorProof(codes[0]), current, 200)
	fresh := decodeBody[api.RecoveryKit](t, rotated).RecoveryCodes
	if len(fresh) != 10 {
		t.Fatal("missing rotated recovery kit")
	}
	call(t, s.mux, "GET", "me", "", current, 401)
	current = sessionCookie(t, rotated)
	s.post("me/security/disable", factorProof(codes[1]), current, 400)
	disabled := s.post("me/security/disable", factorProof(fresh[0]), current, 204)
	s.check(`SELECT NOT EXISTS(SELECT FROM totp_factors) AND NOT EXISTS(SELECT FROM recovery_codes)
		AND (SELECT count(*)=1 AND NOT bool_or(second_factor) FROM sessions)`)
	call(t, s.mux, "GET", "me", "", sessionCookie(t, disabled), 200)
	s.post("auth/login", loginJSON, nil, 200)
	s.noLeaks(setup.Secret, codes[0], fresh[0], current.Value)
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
	w := s.post("me/password", proof, c, 204)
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
