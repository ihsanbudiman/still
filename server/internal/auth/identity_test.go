package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp/totp"

	"still/internal/access"
	"still/internal/api"
	"still/internal/metrics"
	"still/internal/testdb"
)

const newPassword = "different-synthetic-password"

func testCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, at)
	if err != nil {
		t.Fatal("cannot generate test code")
	}
	return code
}

func TestTOTPWindowAndScope(t *testing.T) {
	for _, bad := range []string{"", strings.Repeat("1", 32), strings.Repeat("z", 64)} {
		if totpKey(bad) != nil {
			t.Fatal("malformed key accepted")
		}
	}
	h := handlers{key: totpKey(strings.Repeat("ab", 32))}
	a := access.Actor{WorkspaceID: "work", UserID: "one"}
	scope := seedScope(a, "setup", []byte("cookie"))
	setup, sealed, err := h.newSetup("test@example.invalid", scope)
	if err != nil || setup.Secret == "" || !strings.HasPrefix(setup.Uri, "otpauth://totp/") || !strings.Contains(setup.Uri, setup.Secret) || bytes.Contains(sealed, []byte(setup.Secret)) {
		t.Fatal("setup or seed protection failed")
	}
	if seed, err := h.openSeed(sealed, scope); err != nil || seed != setup.Secret {
		t.Fatal("unable to open setup")
	}
	for _, other := range [][]byte{
		seedScope(a, "factor", nil), seedScope(a, "setup", []byte("other")),
		seedScope(access.Actor{WorkspaceID: "different", UserID: "one"}, "setup", []byte("cookie")),
		seedScope(access.Actor{WorkspaceID: "work", UserID: "two"}, "setup", []byte("cookie")),
	} {
		if _, err := h.openSeed(sealed, other); !errors.Is(err, errUnavailable) {
			t.Fatal("seed was transferable")
		}
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := h.openSeed(sealed, scope); !errors.Is(err, errUnavailable) {
		t.Fatal("corrupt seed accepted")
	}

	// Fixed synthetic test vector: tolerate one step of drift but do not
	// accept an older step after a newer one, even when the clock moves back.
	secret := "JBSWY3DPEHPK3PXP"
	now := time.Unix(1800000000, 0)
	for _, offset := range []int64{-2, -1, 0, 1, 2} {
		at := now.Add(time.Duration(offset) * 30 * time.Second)
		code := testCode(t, secret, at)
		step, ok := acceptedStep(secret, code, now, 0)
		if ok != (offset >= -1 && offset <= 1) || (ok && step != at.Unix()/30) {
			t.Fatalf("unexpected skew acceptance at %d", offset)
		}
		if _, again := acceptedStep(secret, code, now, now.Unix()/30+1); again {
			t.Fatal("accepted a spent or lost step")
		}
	}
}

type identitySite struct {
	t    *testing.T
	pool *pgxpool.Pool
	mux  *http.ServeMux
}

func newIdentitySite(t *testing.T) *identitySite {
	t.Helper()
	s := &identitySite{t: t, pool: testdb.New(t)}
	if err := Bootstrap(t.Context(), s.pool, "Example", "Admin", "admin@test.invalid", testPassword); err != nil {
		t.Fatal(err)
	}
	s.register(strings.Repeat("cd", 32))
	return s
}

func (s *identitySite) register(key string) {
	s.t.Setenv("STILL_TOTP_KEY", key)
	s.mux = http.NewServeMux()
	Register(s.mux, s.pool, true)
}

func (s *identitySite) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.t.Context(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *identitySite) check(sql string, args ...any) {
	s.t.Helper()
	var ok bool
	if err := s.pool.QueryRow(s.t.Context(), sql, args...).Scan(&ok); err != nil || !ok {
		s.t.Fatalf("database invariant failed: %v", err)
	}
}

func (s *identitySite) post(path, body string, c *http.Cookie, status int) *httptest.ResponseRecorder {
	s.t.Helper()
	w := call(s.t, s.mux, "POST", path, body, c, status)
	if (status >= 400 || status == 202) && len(w.Result().Cookies()) != 0 {
		s.t.Fatal("cookie before complete verification")
	}
	if strings.Contains(w.Body.String(), newPassword) {
		s.t.Fatal("password exposed")
	}
	return w
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal("unexpected response type")
	}
	return out
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cs := w.Result().Cookies()
	if len(cs) != 1 || cs[0].Name != CookieName || !cs[0].HttpOnly || !cs[0].Secure || cs[0].Value == "" {
		t.Fatal("missing session cookie")
	}
	return cs[0]
}

func (s *identitySite) pending() api.LoginChallenge {
	s.t.Helper()
	challenge := decodeBody[api.LoginChallenge](s.t, s.post("auth/login", loginJSON, nil, 202))
	if !validToken(&challenge.Challenge) || !challenge.ExpiresAt.After(time.Now()) {
		s.t.Fatal("invalid challenge")
	}
	return challenge
}

func answer(c api.LoginChallenge, code string) string {
	return `{"challenge":"` + c.Challenge + `","code":"` + code + `"}`
}

func factorProof(code string) string {
	return `{"password":"` + testPassword + `","code":"` + code + `"}`
}

func (s *identitySite) required() (api.LoginChallenge, []string, *http.Cookie) {
	s.t.Helper()
	s.exec(`UPDATE workspaces SET require_totp=true`)
	c := s.pending()
	if c.Enrollment == nil || c.Enrollment.Secret == "" || c.Enrollment.SessionTag != nil {
		s.t.Fatal("missing required enrollment")
	}
	s.check(`SELECT NOT EXISTS(SELECT FROM sessions) AND NOT EXISTS(SELECT FROM totp_factors)
		AND EXISTS(SELECT FROM login_challenges WHERE token_hash=$1 AND enrollment_ciphertext IS NOT NULL)`, tokenHash(c.Challenge))
	w := s.post("auth/challenge", answer(c, testCode(s.t, c.Enrollment.Secret, time.Now())), nil, 200)
	result := decodeBody[api.ChallengeResult](s.t, w)
	if result.Me.Role != "admin" || result.Me.SessionTag == nil || result.RecoveryCodes == nil || len(*result.RecoveryCodes) != 10 {
		s.t.Fatal("required enrollment did not return a recovery kit")
	}
	return c, *result.RecoveryCodes, sessionCookie(s.t, w)
}

func (s *identitySite) noLeaks(values ...string) {
	s.t.Helper()
	var audit string
	err := s.pool.QueryRow(s.t.Context(), `SELECT json_agg(a)::text FROM audit_log a`).Scan(&audit)
	if err != nil {
		s.t.Fatal("missing audit")
	}
	for _, value := range append(values, testPassword, newPassword, "$argon2", "otpauth:") {
		if strings.Contains(audit, value) {
			s.t.Fatal("audit disclosed a credential")
		}
	}
	s.check(`SELECT NOT EXISTS(SELECT FROM idempotency_keys) AND NOT EXISTS(
		SELECT FROM audit_log WHERE project_id IS NOT NULL OR category NOT IN ('security','people') OR after_state IS NULL)`)
}

// Race through the actual HTTP handlers. A losing request cannot publish a
// second session or handoff response even if both started with valid proof.
func (s *identitySite) once(path, left, right string, status int) {
	s.t.Helper()
	start := make(chan struct{})
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, body := range []string{left, right} {
		go func() {
			r := httptest.NewRequest("POST", "/api/v1/"+path, strings.NewReader(body))
			w := httptest.NewRecorder()
			<-start
			s.mux.ServeHTTP(w, r)
			done <- w
		}()
	}
	close(start)
	first, second := <-done, <-done
	if second.Code == status {
		first, second = second, first
	}
	if first.Code != status || second.Code != 400 || len(second.Result().Cookies()) != 0 || second.Header().Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%s: concurrent statuses %d and %d", path, first.Code, second.Code)
	}
}

func TestIdentityReadsRejectPromotionAfterRequire(t *testing.T) {
	s := newIdentitySite(t)
	s.exec(`UPDATE memberships SET role='member'`)
	monitor := metrics.New()
	login := call(t, monitor.Wrap(s.mux), "POST", "auth/login", loginJSON, nil, 200)
	if locks := monitor.Snapshot().Locks; len(locks) == 0 || locks[0].Name != "Workspace" || locks[0].Count != 1 {
		t.Fatal("identity transaction did not record workspace lock")
	}
	cookie := sessionCookie(t, login)
	call(t, s.mux, "GET", "members", "", cookie, 403)

	// Pause exactly between Require and each read. All three handlers
	// resume with the same captured, now revoked, member session.
	var captured *http.Request
	pause := Require(s.pool, func(w http.ResponseWriter, r *http.Request) {
		captured = r
		noContent(w)
	})
	call(t, pause, "GET", "members", "", cookie, 204)
	if Actor(captured.Context()).Role != "member" {
		t.Fatal("wrong pre-promotion role")
	}
	s.exec(`WITH promoted AS (
		UPDATE memberships SET role='admin',auth_version=auth_version+1 RETURNING workspace_id,user_id)
		DELETE FROM sessions s USING promoted p WHERE s.workspace_id=p.workspace_id AND s.user_id=p.user_id`)
	h := handlers{pool: s.pool}
	for path, read := range map[string]http.HandlerFunc{"me": h.me, "members": h.members, "me/security": h.security} {
		resume := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			read(w, r.WithContext(captured.Context()))
		})
		call(t, resume, "GET", path, "", cookie, 401)
	}
}

func TestCurrentRechecksCapturedSession(t *testing.T) {
	s := newIdentitySite(t)
	s.exec(`UPDATE workspaces SET timezone='Pacific/Auckland',week_start='sunday'`)
	login := s.post("auth/login", loginJSON, nil, 200)
	me := decodeBody[api.Me](t, login)
	if me.Timezone == nil || *me.Timezone != "Pacific/Auckland" || me.WeekStart == nil || *me.WeekStart != "sunday" {
		t.Fatal("missing workspace defaults")
	}
	c := sessionCookie(t, login)
	s.mux.HandleFunc("GET /api/v1/probe", Require(s.pool, func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		for _, sql := range []string{
			`UPDATE memberships SET active=false`, `UPDATE memberships SET role='viewer'`,
			`UPDATE memberships SET auth_version=auth_version+1`, `UPDATE sessions SET expires_at=statement_timestamp()`,
			`WITH changed AS (UPDATE memberships SET auth_version=auth_version+1 RETURNING auth_version)
			UPDATE sessions SET auth_version=changed.auth_version FROM changed`,
			`UPDATE workspaces SET require_totp=true`, `DELETE FROM sessions`,
		} {
			tx, err := s.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if ok, err := Current(ctx, tx); err != nil || !ok {
				t.Fatal("current session denied")
			}
			if _, err := tx.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
			if ok, err := Current(ctx, tx); err != nil || ok {
				t.Fatalf("stale session after %s", sql)
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		noContent(w)
	}))
	call(t, s.mux, "GET", "probe", "", c, 204)
	var first time.Time
	if err := s.pool.QueryRow(t.Context(), `SELECT last_active_at FROM memberships`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	call(t, s.mux, "GET", "me", "", c, 200)
	s.check(`SELECT last_active_at=$1 AND version=1 FROM memberships`, first)
	s.exec(`WITH extra AS (INSERT INTO workspaces(name) VALUES('Other') RETURNING id)
		INSERT INTO memberships(workspace_id,user_id,role) SELECT extra.id,u.id,'viewer' FROM extra,users u`)
	s.post("auth/login", loginJSON, nil, 401)
	s.check(`SELECT count(*)=1 FROM sessions`)
}
