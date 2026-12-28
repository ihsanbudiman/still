package github

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still/internal/github/githubtest"
)

func testRSAKey(t *testing.T) (*rsa.PrivateKey, []byte, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return key, pkcs1, pkcs8
}

func TestNewClientKeyFormats(t *testing.T) {
	_, pkcs1, pkcs8 := testRSAKey(t)
	if _, err := NewClient(1, pkcs1, Options{}); err != nil {
		t.Fatalf("PKCS#1 rejected: %v", err)
	}
	if _, err := NewClient(1, pkcs8, Options{}); err != nil {
		t.Fatalf("PKCS#8 rejected: %v", err)
	}
	if _, err := NewClient(1, []byte("not a key"), Options{}); !errors.Is(err, ErrBadKey) {
		t.Fatalf("garbage key: %v", err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER})
	if _, err := NewClient(1, ecPEM, Options{}); !errors.Is(err, ErrBadKey) {
		t.Fatalf("EC key accepted: %v", err)
	}
}

func TestClientAppJWTAndRepositories(t *testing.T) {
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(10, false)
	fake.AddInstallation(20, true)
	fake.AddInstallation(30, false)
	for i := 0; i < 105; i++ {
		fake.AddRepository(10, int64(1000+i), "owner/repo"+strings.Repeat("x", i%3)+itoa(i), "main")
	}
	for i := 0; i < 101; i++ {
		fake.AddRepository(30, int64(3000+i), "other/repo"+itoa(i), "main")
	}
	fake.AddRepository(20, 2000, "suspended/repo", "main")

	// Use the fake's key with both encodings; the fake verifies the signature.
	pkcs1 := fake.PKCS1PEM()
	pkcs8 := fake.PrivateKeyPEM
	for name, pemBytes := range map[string][]byte{"pkcs1": pkcs1, "pkcs8": pkcs8} {
		client, err := NewClient(fake.AppID, pemBytes, Options{BaseURL: fake.URL()})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		app, err := client.App(t.Context())
		if err != nil {
			t.Fatalf("%s App: %v", name, err)
		}
		if app.ID != fake.AppID || app.Name != fake.AppName || app.URL != fake.AppURL {
			t.Fatalf("%s App = %+v", name, app)
		}
	}
	client, err := NewClient(fake.AppID, pkcs8, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	repos, err := client.Repositories(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 206 {
		t.Fatalf("got %d repos, want 206", len(repos))
	}
	counts := map[int64]int{}
	for _, r := range repos {
		if r.ExternalID >= 2000 && r.ExternalID < 3000 {
			t.Fatalf("suspended repo included: %+v", r)
		}
		counts[r.InstallationID]++
	}
	if counts[10] != 105 || counts[30] != 101 {
		t.Fatalf("paging counts = %v", counts)
	}
	if fake.Calls(githubtest.RouteToken) != 2 {
		t.Fatalf("installation token not cached per installation: %d token calls", fake.Calls(githubtest.RouteToken))
	}
	// Expiring the server-side tokens triggers one refresh per installation.
	fake.ExpireTokens()
	if _, err := client.Repositories(t.Context()); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if fake.Calls(githubtest.RouteToken) != 4 {
		t.Fatalf("expected token refresh, got %d token calls", fake.Calls(githubtest.RouteToken))
	}
	// Wrong app id fails JWT verification.
	bad, err := NewClient(fake.AppID+1, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	var ge *Error
	if _, err := bad.App(t.Context()); !errors.As(err, &ge) || ge.Code != "auth" {
		t.Fatalf("wrong app id error = %v", err)
	}
}

func TestClientShortLivedTokenNotCached(t *testing.T) {
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.TokenTTL = 4 * time.Minute
	fake.AddInstallation(10, false)
	fake.AddRepository(10, 1001, "owner/repo", "main")
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Repositories(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Repositories(t.Context()); err != nil {
		t.Fatal(err)
	}
	if fake.Calls(githubtest.RouteToken) != 2 {
		t.Fatalf("short-lived token cached: %d token calls", fake.Calls(githubtest.RouteToken))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestClientCreateBranchAndChecks(t *testing.T) {
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(10, false)
	repoData := fake.AddRepository(10, 1001, "owner/repo", "main")
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	repo := Repo{ExternalID: repoData.ID, InstallationID: 10, FullName: "owner/repo", URL: repoData.URL, DefaultBranch: "main"}
	created, err := client.CreateBranch(t.Context(), repo, "main", "feature/WR-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "feature/WR-1" || created.SHA == "" || !strings.Contains(created.URL, "feature/WR-1") {
		t.Fatalf("created = %+v", created)
	}
	if names := fake.BranchNames("owner/repo"); !strings.Contains(strings.Join(names, ","), "feature/WR-1") {
		t.Fatalf("fake branches = %v", names)
	}
	if _, err := client.CreateBranch(t.Context(), repo, "main", "feature/WR-1"); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate branch error = %v", err)
	}
	var ge *Error
	if _, err := client.CreateBranch(t.Context(), repo, "missing", "feature/x"); !errors.As(err, &ge) || ge.Code != "not_found" {
		t.Fatalf("missing base error = %v", err)
	}

	sha := created.SHA
	cases := []struct {
		name  string
		setup func()
		want  string
	}{
		{"none", func() { fake.SetCheckRuns("owner/repo", sha); fake.SetStatus("owner/repo", sha, "pending", 0) }, "none"},
		{"success", func() {
			fake.SetCheckRuns("owner/repo", sha, githubtest.CheckRun{Status: "completed", Conclusion: "success"})
			fake.SetStatus("owner/repo", sha, "pending", 0)
		}, "passed"},
		{"running", func() {
			fake.SetCheckRuns("owner/repo", sha, githubtest.CheckRun{Status: "in_progress"})
			fake.SetStatus("owner/repo", sha, "pending", 0)
		}, "running"},
		{"failed", func() {
			fake.SetCheckRuns("owner/repo", sha, githubtest.CheckRun{Status: "completed", Conclusion: "failure"})
			fake.SetStatus("owner/repo", sha, "pending", 0)
		}, "failed"},
		{"status error", func() {
			fake.SetCheckRuns("owner/repo", sha)
			fake.SetStatus("owner/repo", sha, "error", 1)
		}, "failed"},
		{"status pending", func() {
			fake.SetCheckRuns("owner/repo", sha)
			fake.SetStatus("owner/repo", sha, "pending", 2)
		}, "running"},
		{"status success", func() {
			fake.SetCheckRuns("owner/repo", sha)
			fake.SetStatus("owner/repo", sha, "success", 1)
		}, "passed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup()
			got, err := client.Checks(t.Context(), repo, sha)
			if err != nil || got != tc.want {
				t.Fatalf("Checks = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestClientETag304(t *testing.T) {
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(10, false)
	repoData := fake.AddRepository(10, 1001, "owner/repo", "main")
	fake.AddBranch("owner/repo", "WR-1", "abc")
	now := time.Now().UTC()
	fake.SetPulls("owner/repo", githubtest.Pull{Number: 1, Title: "WR-1: x", State: "open", HeadBranch: "WR-1", HeadSHA: "abc", BaseBranch: "main", UpdatedAt: now})
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	repo := Repo{ExternalID: repoData.ID, InstallationID: 10, FullName: "owner/repo", URL: repoData.URL, DefaultBranch: "main"}
	branches, etag, complete, notModified, err := client.Branches(t.Context(), repo, "")
	if err != nil || notModified || !complete || etag == "" || len(branches) != 2 {
		t.Fatalf("first branches = %v etag=%q complete=%v notModified=%v err=%v", branches, etag, complete, notModified, err)
	}
	branches, _, _, notModified, err = client.Branches(t.Context(), repo, etag)
	if err != nil || !notModified || branches != nil {
		t.Fatalf("second branches notModified=%v branches=%v err=%v", notModified, branches, err)
	}
	pulls, petag, notModified, err := client.Pulls(t.Context(), repo, "", nil, false)
	if err != nil || notModified || petag == "" || len(pulls) != 1 || pulls[0].State != "open" {
		t.Fatalf("first pulls = %+v etag=%q notModified=%v err=%v", pulls, petag, notModified, err)
	}
	pulls, _, notModified, err = client.Pulls(t.Context(), repo, petag, nil, false)
	if err != nil || !notModified || pulls != nil {
		t.Fatalf("second pulls notModified=%v pulls=%v err=%v", notModified, pulls, err)
	}
	// 304 does not consume rate budget.
	fake.SetRateLimit(1, time.Now().Add(time.Minute))
	if _, _, _, notModified, err := client.Branches(t.Context(), repo, etag); err != nil || !notModified {
		t.Fatalf("304 under budget: %v %v", notModified, err)
	}
	if _, err := client.App(t.Context()); err != nil {
		t.Fatalf("304 consumed budget: %v", err)
	}
}

func TestClientSafetyAndErrors(t *testing.T) {
	// Redirects are never followed.
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)
	_, _, pkcs8 := testRSAKey(t)
	client, err := NewClient(1, pkcs8, Options{BaseURL: redirector.URL})
	if err != nil {
		t.Fatal(err)
	}
	var ge *Error
	if _, err = client.App(t.Context()); !errors.As(err, &ge) || ge.Code != "bad_response" {
		t.Fatalf("redirect error = %v", err)
	}
	if followed.Load() != 0 {
		t.Fatal("redirect was followed")
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), redirector.URL) {
		t.Fatalf("redirect error leaked detail: %v", err)
	}

	// Oversized response bodies are rejected without decoding.
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	client, err = NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	fake.SetLargeResponse(githubtest.RouteApp, (8<<20)+1)
	if _, err := client.App(t.Context()); !errors.As(err, &ge) || ge.Code != "bad_response" {
		t.Fatalf("body cap error = %v", err)
	}
	fake.SetLargeResponse(githubtest.RouteApp, 0)

	// Upstream bodies and secrets never reach error strings.
	sentinel := "UPSTREAM-SECRET-12345"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, sentinel+" "+string(pkcs8))
	}))
	t.Cleanup(srv.Close)
	client, err = NewClient(1, pkcs8, Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.App(t.Context())
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), sentinel) || strings.Contains(err.Error(), "PRIVATE KEY") || strings.Contains(err.Error(), "upstream") {
		t.Fatalf("error leaked upstream/secret text: %v", err)
	}
	if err.Error() != Message("unavailable") {
		t.Fatalf("unexpected safe error: %q", err.Error())
	}
}

func TestClientRateLimitAndStatusErrors(t *testing.T) {
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	var ge *Error
	// 429 with Retry-After seconds.
	fake.FailNext(githubtest.RouteApp, http.StatusTooManyRequests, "120")
	before := time.Now()
	_, err = client.App(t.Context())
	if !errors.As(err, &ge) || ge.Code != "rate_limited" {
		t.Fatalf("429 error = %v", err)
	}
	if ge.RetryAt.Before(before.Add(110*time.Second)) || ge.RetryAt.After(before.Add(130*time.Second)) {
		t.Fatalf("Retry-After not honored: %v", ge.RetryAt)
	}
	// 403 with x-ratelimit-remaining 0 + reset.
	reset := time.Now().Add(3 * time.Minute).Truncate(time.Second)
	fake.SetRateLimit(0, reset)
	_, err = client.App(t.Context())
	if !errors.As(err, &ge) || ge.Code != "rate_limited" || !ge.RetryAt.Equal(reset) {
		t.Fatalf("rate limit reset error = %#v", err)
	}
	fake.SetRateLimit(-1, time.Time{})
	// 401, 404 and 5xx map to fixed codes.
	for _, tc := range []struct {
		status int
		code   string
	}{
		{401, "auth"}, {404, "not_found"}, {500, "unavailable"}, {503, "unavailable"},
	} {
		fake.FailNext(githubtest.RouteApp, tc.status, "")
		_, err := client.App(t.Context())
		if !errors.As(err, &ge) || ge.Code != tc.code {
			t.Fatalf("status %d error = %#v", tc.status, err)
		}
	}
}

func TestClientOptionsHTTPIsHardened(t *testing.T) {
	var hits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "http://127.0.0.1:1/other", http.StatusFound)
	}))
	t.Cleanup(first.Close)
	_, _, pkcs8 := testRSAKey(t)
	custom := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	client, err := NewClient(1, pkcs8, Options{BaseURL: first.URL, HTTP: custom})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.App(t.Context()); err == nil || hits.Load() != 1 {
		t.Fatalf("custom HTTP client followed redirect or did not request: hits=%d err=%v", hits.Load(), err)
	}
}
