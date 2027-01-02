// Package githubtest provides a synthetic GitHub API over httptest for tests.
// It never contacts GitHub. Keys and installation tokens are generated at run
// time and every request verifies the expected credential.
package githubtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Route names used for call counters, failures and rate limits.
const (
	RouteApp           = "app"
	RouteInstallations = "installations"
	RouteRepositories  = "repositories"
	RouteToken         = "token"
	RouteBranches      = "branches"
	RouteRef           = "ref"
	RouteCreateRef     = "create-ref"
	RoutePulls         = "pulls"
	RouteChecks        = "checks"
	RouteStatuses      = "statuses"
	RouteTarball       = "tarball"
	RouteBlob          = "blob"
	RouteTree          = "tree"
	RouteCommit        = "commit"
	RouteUpdateRef     = "update-ref"
	RouteCreatePull    = "create-pull"
	RoutePullComments  = "pull-comments"
	RouteMergePull     = "merge-pull"
)

type Installation struct {
	ID        int64
	Suspended bool
}

type Repository struct {
	ID             int64
	InstallationID int64
	FullName       string
	URL            string
	DefaultBranch  string
}

type Branch struct {
	Name string
	SHA  string
}

type Pull struct {
	Number         int64
	Title          string
	URL            string
	State          string // open, closed or merged
	Draft          bool
	HeadBranch     string
	HeadSHA        string
	BaseBranch     string
	Fork           bool
	HeadRepoNull   bool
	UpdatedAt      time.Time
	MergedAt       *time.Time
	Body           string
	Mergeable      *bool
	MergeableState string
}

// TreeEntry is one path written through the tree endpoint.
type TreeEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	SHA  *string `json:"sha"` // nil deletes the path, unless Text is set
	Text *string `json:"content"`
	// Content is filled in by Commit.
	Content []byte `json:"-"`
}

type CheckRun struct {
	Name       string
	Status     string // queued, in_progress, completed, ...
	Conclusion string // empty means JSON null
}

type Status struct {
	State      string
	TotalCount int
}

type issuedToken struct {
	installation  int64
	expires       time.Time
	repositoryIDs []int64
}

type failure struct {
	status     int
	retryAfter string
}

type fakeCommit struct {
	Tree    string
	Parents []string
	Message string
}

// Fake is a concurrency-safe synthetic GitHub API. Configure it with the
// methods below, then point github.Options.BaseURL at URL().
type Fake struct {
	AppID         int64
	AppName       string
	AppURL        string
	TokenTTL      time.Duration
	PrivateKey    *rsa.PrivateKey
	PrivateKeyPEM []byte // PKCS#8 PEM

	server *httptest.Server

	mu            sync.Mutex
	installations []Installation
	repositories  []Repository
	branches      map[string]map[string]string
	pulls         map[string][]Pull
	checks        map[string][]CheckRun
	statuses      map[string]Status
	tokens        map[string]issuedToken
	calls         map[string]int
	failures      map[string][]failure
	routeStatus   map[string]failure
	large         map[string]int
	hooks         map[string]func()
	blobs         map[string][]byte
	commits       map[string]fakeCommit
	trees         map[string][]TreeEntry
	commitSeq     int
	tarball       []byte
	tarballs      map[string][]byte
	tarballsByRef map[string][]byte
	tarballRefs   map[string][]string
	pullComments  map[string][]string
	mergeFail     map[string]int
	mergeMethods  map[string]string
	rateRemaining int
	rateReset     time.Time
	tokenSequence int
}

func New() *Fake {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	f := &Fake{
		AppID: 4242, AppName: "Still Test App", AppURL: "https://github.example/apps/still-test",
		TokenTTL: time.Hour, PrivateKey: key, PrivateKeyPEM: pemBytes,
		branches: map[string]map[string]string{}, pulls: map[string][]Pull{},
		checks: map[string][]CheckRun{}, statuses: map[string]Status{},
		tokens: map[string]issuedToken{}, calls: map[string]int{},
		failures: map[string][]failure{}, routeStatus: map[string]failure{},
		large: map[string]int{}, hooks: map[string]func(){}, rateRemaining: -1,
		blobs: map[string][]byte{}, commits: map[string]fakeCommit{},
		tarball: []byte("synthetic tarball"),
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

func (f *Fake) URL() string { return f.server.URL }
func (f *Fake) Close()      { f.server.Close() }

// PKCS1PEM returns the same key encoded as a PKCS#1 RSA PRIVATE KEY block.
func (f *Fake) PKCS1PEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(f.PrivateKey)})
}

func (f *Fake) AddInstallation(id int64, suspended bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.installations {
		if f.installations[i].ID == id {
			f.installations[i].Suspended = suspended
			return
		}
	}
	f.installations = append(f.installations, Installation{ID: id, Suspended: suspended})
}

func (f *Fake) SetInstallationSuspended(id int64, suspended bool) {
	f.AddInstallation(id, suspended)
}

func (f *Fake) AddRepository(installationID, id int64, fullName, defaultBranch string) Repository {
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	repo := Repository{
		ID: id, InstallationID: installationID, FullName: fullName,
		URL: "https://github.com/" + fullName, DefaultBranch: defaultBranch,
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.repositories {
		if f.repositories[i].FullName == fullName {
			f.repositories[i] = repo
			return repo
		}
	}
	f.repositories = append(f.repositories, repo)
	if f.branches[fullName] == nil {
		f.branches[fullName] = map[string]string{}
	}
	if _, ok := f.branches[fullName][defaultBranch]; !ok {
		f.branches[fullName][defaultBranch] = syntheticSHA(fullName + "/" + defaultBranch)
	}
	return repo
}

func (f *Fake) RemoveRepository(fullName string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.repositories {
		if f.repositories[i].FullName == fullName {
			f.repositories = append(f.repositories[:i], f.repositories[i+1:]...)
			return
		}
	}
}

func (f *Fake) SetBranches(fullName string, branches ...Branch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := map[string]string{}
	for _, b := range branches {
		sha := b.SHA
		if sha == "" {
			sha = syntheticSHA(fullName + "/" + b.Name)
		}
		m[b.Name] = sha
	}
	f.branches[fullName] = m
}

func (f *Fake) AddBranch(fullName, name, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.branches[fullName] == nil {
		f.branches[fullName] = map[string]string{}
	}
	if sha == "" {
		sha = syntheticSHA(fullName + "/" + name)
	}
	f.branches[fullName][name] = sha
}

func (f *Fake) DeleteBranch(fullName, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.branches[fullName], name)
}

func (f *Fake) BranchNames(fullName string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.branches[fullName]))
	for name := range f.branches[fullName] {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// SetTarball sets the bytes returned by the repository tarball endpoint.
func (f *Fake) SetTarball(data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tarball = append([]byte(nil), data...)
}

// SetTarballFor does the same for one repository.
func (f *Fake) SetTarballFor(fullName string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tarballs == nil {
		f.tarballs = map[string][]byte{}
	}
	f.tarballs[fullName] = append([]byte(nil), data...)
}

// SetTarballForRef sets the tarball returned for a specific repository and ref.
func (f *Fake) SetTarballForRef(fullName, ref string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tarballsByRef == nil {
		f.tarballsByRef = map[string][]byte{}
	}
	f.tarballsByRef[fullName+"@"+ref] = append([]byte(nil), data...)
}

// TarballRefs returns the refs requested from the tarball endpoint for fullName.
func (f *Fake) TarballRefs(fullName string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tarballRefs[fullName]...)
}

// PullsFor returns a copy of the pulls stored for a repository.
func (f *Fake) PullsFor(fullName string) []Pull {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Pull(nil), f.pulls[fullName]...)
}

func (f *Fake) SetPulls(fullName string, pulls ...Pull) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls[fullName] = append([]Pull(nil), pulls...)
}

func (f *Fake) UpsertPull(fullName string, p Pull) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.pulls[fullName] {
		if f.pulls[fullName][i].Number == p.Number {
			f.pulls[fullName][i] = p
			return
		}
	}
	f.pulls[fullName] = append(f.pulls[fullName], p)
}

func (f *Fake) DeletePull(fullName string, number int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.pulls[fullName]
	for i := range list {
		if list[i].Number == number {
			f.pulls[fullName] = append(list[:i], list[i+1:]...)
			return
		}
	}
}

func (f *Fake) SetCheckRuns(fullName, sha string, runs ...CheckRun) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks[fullName+"@"+sha] = append([]CheckRun(nil), runs...)
}

func (f *Fake) SetStatus(fullName, sha, state string, totalCount int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses[fullName+"@"+sha] = Status{State: state, TotalCount: totalCount}
}

func (f *Fake) Calls(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[route]
}

func (f *Fake) CallCount(route string) int { return f.Calls(route) }

func (f *Fake) ResetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = map[string]int{}
}

func (f *Fake) FailNext(route string, status int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[route] = append(f.failures[route], failure{status: status, retryAfter: retryAfter})
}

func (f *Fake) SetRouteStatus(route string, status int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == 0 {
		delete(f.routeStatus, route)
		return
	}
	f.routeStatus[route] = failure{status: status, retryAfter: retryAfter}
}

func (f *Fake) ClearRouteStatus(route string) { f.SetRouteStatus(route, 0, "") }

// SetLargeResponse makes a route answer 200 with an oversized body. Useful
// for exercising the client body cap.
func (f *Fake) SetLargeResponse(route string, size int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if size <= 0 {
		delete(f.large, route)
		return
	}
	f.large[route] = size
}

// SetHook installs a callback run at the start of a route. Tests use it to
// pause a fetch while changing database state. Clear it with nil.
func (f *Fake) SetHook(route string, fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fn == nil {
		delete(f.hooks, route)
		return
	}
	f.hooks[route] = fn
}

// SetRateLimit sets the remaining request budget. A negative remaining means
// unlimited.
func (f *Fake) SetRateLimit(remaining int, reset time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateRemaining = remaining
	f.rateReset = reset
}

func (f *Fake) ExpireTokens() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = map[string]issuedToken{}
}

func syntheticSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (f *Fake) recordCall(route string) {
	f.mu.Lock()
	f.calls[route]++
	f.mu.Unlock()
}

func (f *Fake) takeFailure(route string) (failure, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if q := f.failures[route]; len(q) > 0 {
		item := q[0]
		if len(q) == 1 {
			delete(f.failures, route)
		} else {
			f.failures[route] = q[1:]
		}
		return item, true
	}
	if item, ok := f.routeStatus[route]; ok {
		return item, true
	}
	return failure{}, false
}

func (f *Fake) takeRate(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rateRemaining < 0 {
		return false
	}
	if f.rateRemaining == 0 {
		reset := f.rateReset
		if reset.IsZero() {
			reset = time.Now().Add(time.Minute)
		}
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "API rate limit exceeded"})
		return true
	}
	f.rateRemaining--
	return false
}

func (f *Fake) largeSize(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.large[route]
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeFailure(w http.ResponseWriter, item failure) {
	if item.retryAfter != "" {
		w.Header().Set("Retry-After", item.retryAfter)
	}
	if item.status == http.StatusTooManyRequests || item.status == http.StatusForbidden {
		w.Header().Set("X-RateLimit-Remaining", "0")
	}
	writeJSON(w, item.status, map[string]string{"message": "synthetic upstream detail never exposed"})
}

func (f *Fake) runHook(route string) {
	f.mu.Lock()
	hook := f.hooks[route]
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (f *Fake) preflight(route string, w http.ResponseWriter) bool {
	f.recordCall(route)
	if item, ok := f.takeFailure(route); ok {
		writeFailure(w, item)
		return false
	}
	if size := f.largeSize(route); size > 0 {
		w.WriteHeader(http.StatusOK)
		chunk := []byte(strings.Repeat("x", 4096))
		for left := size; left > 0; {
			n := min(left, len(chunk))
			if _, err := w.Write(chunk[:n]); err != nil {
				return false
			}
			left -= n
		}
		return false
	}
	f.runHook(route)
	return true
}

func bearer(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(auth, "Bearer ")
}

func (f *Fake) verifyJWT(r *http.Request) bool {
	token := bearer(r)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Alg != "RS256" {
		return false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Iss json.Number `json:"iss"`
		Iat json.Number `json:"iat"`
		Exp json.Number `json:"exp"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(payloadBytes)))
	decoder.UseNumber()
	if decoder.Decode(&claims) != nil {
		return false
	}
	iss, err := claims.Iss.Int64()
	if err != nil || iss != f.AppID {
		return false
	}
	exp, err := claims.Exp.Int64()
	if err != nil || exp <= time.Now().Unix() || exp > time.Now().Add(11*time.Minute).Unix() {
		return false
	}
	if iat, err := claims.Iat.Int64(); err != nil || iat > time.Now().Unix()+5 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return rsa.VerifyPKCS1v15(&f.PrivateKey.PublicKey, crypto.SHA256, sum[:], sig) == nil
}

func (f *Fake) verifyToken(r *http.Request) (issuedToken, bool) {
	token := bearer(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.tokens[token]
	if !ok || !entry.expires.After(time.Now()) {
		return issuedToken{}, false
	}
	return entry, true
}

func (f *Fake) repoByFullName(fullName string) (Repository, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, repo := range f.repositories {
		if repo.FullName == fullName {
			return repo, true
		}
	}
	return Repository{}, false
}

func (f *Fake) authorizeRepo(r *http.Request, fullName string) (Repository, issuedToken, bool) {
	token, ok := f.verifyToken(r)
	if !ok {
		return Repository{}, issuedToken{}, false
	}
	repo, ok := f.repoByFullName(fullName)
	if !ok || token.installation != repo.InstallationID {
		return Repository{}, issuedToken{}, false
	}
	if len(token.repositoryIDs) > 0 {
		found := false
		for _, id := range token.repositoryIDs {
			if id == repo.ID {
				found = true
				break
			}
		}
		if !found {
			return Repository{}, issuedToken{}, false
		}
	}
	return repo, token, true
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/app" && r.Method == http.MethodGet:
		f.handleApp(w, r)
		return
	case path == "/app/installations" && r.Method == http.MethodGet:
		f.handleInstallations(w, r)
		return
	case strings.HasPrefix(path, "/app/installations/") && strings.HasSuffix(path, "/access_tokens") && r.Method == http.MethodPost:
		idText := strings.TrimSuffix(strings.TrimPrefix(path, "/app/installations/"), "/access_tokens")
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		f.handleToken(w, r, id)
		return
	case path == "/installation/repositories" && r.Method == http.MethodGet:
		f.handleInstallationRepositories(w, r)
		return
	case path == "/graphql" && r.Method == http.MethodPost:
		f.handleGraphQL(w, r)
		return
	case strings.HasPrefix(path, "/repos/"):
		f.handleRepo(w, r)
		return
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	}
}

func (f *Fake) handleApp(w http.ResponseWriter, r *http.Request) {
	if !f.preflight(RouteApp, w) {
		return
	}
	if !f.verifyJWT(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": f.AppID, "name": f.AppName, "html_url": f.AppURL})
}

func (f *Fake) handleInstallations(w http.ResponseWriter, r *http.Request) {
	if !f.preflight(RouteInstallations, w) {
		return
	}
	if !f.verifyJWT(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	f.mu.Lock()
	installations := append([]Installation(nil), f.installations...)
	f.mu.Unlock()
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	start := min(max(page-1, 0)*100, len(installations))
	installations = installations[start:min(start+100, len(installations))]
	out := make([]map[string]any, 0, len(installations))
	for _, inst := range installations {
		item := map[string]any{"id": inst.ID}
		if inst.Suspended {
			item["suspended_at"] = time.Now().UTC().Format(time.RFC3339)
		} else {
			item["suspended_at"] = nil
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, out)
}

func (f *Fake) handleToken(w http.ResponseWriter, r *http.Request, installationID int64) {
	if !f.preflight(RouteToken, w) {
		return
	}
	if !f.verifyJWT(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	var body struct {
		RepositoryIDs []int64           `json:"repository_ids"`
		Permissions   map[string]string `json:"permissions"`
	}
	if r.Body != nil {
		data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if len(data) > 0 {
			_ = json.Unmarshal(data, &body)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	installed := false
	for _, inst := range f.installations {
		if inst.ID == installationID {
			if inst.Suspended {
				writeJSON(w, http.StatusForbidden, map[string]string{"message": "installation suspended"})
				return
			}
			installed = true
			break
		}
	}
	if !installed {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	f.tokenSequence++
	random := make([]byte, 18+int(f.tokenSequence%9))
	_, _ = rand.Read(random)
	token := fmt.Sprintf("ghs_%d_%s", f.tokenSequence, base64.RawURLEncoding.EncodeToString(random))
	expires := time.Now().Add(f.TokenTTL).UTC().Truncate(time.Second)
	f.tokens[token] = issuedToken{installation: installationID, expires: expires, repositoryIDs: body.RepositoryIDs}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "expires_at": expires.Format(time.RFC3339)})
}

func (f *Fake) handleInstallationRepositories(w http.ResponseWriter, r *http.Request) {
	if !f.preflight(RouteRepositories, w) {
		return
	}
	token, ok := f.verifyToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	f.mu.Lock()
	repos := make([]Repository, 0)
	for _, repo := range f.repositories {
		if repo.InstallationID != token.installation {
			continue
		}
		if len(token.repositoryIDs) > 0 {
			allowed := false
			for _, id := range token.repositoryIDs {
				if id == repo.ID {
					allowed = true
					break
				}
			}
			if !allowed {
				continue
			}
		}
		repos = append(repos, repo)
	}
	f.mu.Unlock()
	page, perPage := pageParams(r)
	start := (page - 1) * perPage
	if start > len(repos) {
		start = len(repos)
	}
	end := min(start+perPage, len(repos))
	out := make([]map[string]any, 0, end-start)
	for _, repo := range repos[start:end] {
		out = append(out, map[string]any{
			"id": repo.ID, "full_name": repo.FullName, "html_url": repo.URL, "default_branch": repo.DefaultBranch,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"total_count": len(repos), "repositories": out})
}

func pageParams(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if perPage < 1 {
		perPage = 100
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}

func (f *Fake) handleRepo(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/repos/")
	owner, afterOwner, ok := strings.Cut(rest, "/")
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	repoName, remainder, ok := strings.Cut(afterOwner, "/")
	if !ok || owner == "" || repoName == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	fullName := owner + "/" + repoName
	switch {
	case remainder == "branches" && r.Method == http.MethodGet:
		f.handleBranches(w, r, fullName)
	case strings.HasPrefix(remainder, "git/ref/heads/") && r.Method == http.MethodGet:
		f.handleRef(w, r, fullName, strings.TrimPrefix(remainder, "git/ref/heads/"))
	case strings.HasPrefix(remainder, "git/refs/heads/") && r.Method == http.MethodPatch:
		f.handleUpdateRef(w, r, fullName, strings.TrimPrefix(remainder, "git/refs/heads/"))
	case remainder == "git/refs" && r.Method == http.MethodPost:
		f.handleCreateRef(w, r, fullName)
	case remainder == "git/blobs" && r.Method == http.MethodPost:
		f.handleBlob(w, r, fullName)
	case remainder == "git/trees" && r.Method == http.MethodPost:
		f.handleTree(w, r, fullName)
	case remainder == "git/commits" && r.Method == http.MethodPost:
		f.handleCommit(w, r, fullName)
	case strings.HasPrefix(remainder, "git/commits/") && r.Method == http.MethodGet:
		f.handleCommitGet(w, r, fullName, strings.TrimPrefix(remainder, "git/commits/"))
	case remainder == "pulls" && r.Method == http.MethodGet:
		f.handlePulls(w, r, fullName)
	case remainder == "pulls" && r.Method == http.MethodPost:
		f.handleCreatePull(w, r, fullName)
	case strings.HasPrefix(remainder, "pulls/") && strings.HasSuffix(remainder, "/merge") && r.Method == http.MethodPut:
		numText := strings.TrimSuffix(strings.TrimPrefix(remainder, "pulls/"), "/merge")
		f.handleMergePull(w, r, fullName, numText)
	case strings.HasPrefix(remainder, "pulls/") && !strings.Contains(strings.TrimPrefix(remainder, "pulls/"), "/") && r.Method == http.MethodGet:
		f.handleGetPull(w, r, fullName, strings.TrimPrefix(remainder, "pulls/"))
	case strings.HasPrefix(remainder, "issues/") && strings.HasSuffix(remainder, "/comments") && r.Method == http.MethodGet:
		numText := strings.TrimSuffix(strings.TrimPrefix(remainder, "issues/"), "/comments")
		f.handlePullComments(w, r, fullName, numText)
	case strings.HasPrefix(remainder, "issues/") && strings.HasSuffix(remainder, "/comments") && r.Method == http.MethodPost:
		numText := strings.TrimSuffix(strings.TrimPrefix(remainder, "issues/"), "/comments")
		f.handleCreatePullComment(w, r, fullName, numText)
	case strings.HasPrefix(remainder, "contents/") && r.Method == http.MethodPut:
		f.handlePutContent(w, r, fullName, strings.TrimPrefix(remainder, "contents/"))
	case strings.HasPrefix(remainder, "tarball/") && r.Method == http.MethodGet:
		f.handleTarball(w, r, fullName)
	case strings.HasPrefix(remainder, "commits/") && strings.HasSuffix(remainder, "/check-runs") && r.Method == http.MethodGet:
		sha := strings.TrimSuffix(strings.TrimPrefix(remainder, "commits/"), "/check-runs")
		f.handleChecks(w, r, fullName, sha)
	case strings.HasPrefix(remainder, "commits/") && strings.HasSuffix(remainder, "/status") && r.Method == http.MethodGet:
		sha := strings.TrimSuffix(strings.TrimPrefix(remainder, "commits/"), "/status")
		f.handleStatus(w, r, fullName, sha)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	}
}

func ifNoneMatch(r *http.Request, etag string) bool {
	raw := strings.TrimSpace(r.Header.Get("If-None-Match"))
	if raw == "" || etag == "" {
		return false
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

func (f *Fake) handleBranches(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteBranches, w) {
		return
	}
	repo, _, ok := f.authorizeRepo(r, fullName)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	f.mu.Lock()
	names := make([]string, 0, len(f.branches[fullName]))
	for name := range f.branches[fullName] {
		names = append(names, name)
	}
	sort.Strings(names)
	branches := make([]Branch, 0, len(names))
	for _, name := range names {
		branches = append(branches, Branch{Name: name, SHA: f.branches[fullName][name]})
	}
	f.mu.Unlock()
	encoded, _ := json.Marshal(branches)
	sum := sha256.Sum256(encoded)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	if ifNoneMatch(r, etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if f.takeRate(w, r) {
		return
	}
	w.Header().Set("ETag", etag)
	page, perPage := pageParams(r)
	start := (page - 1) * perPage
	if start > len(branches) {
		start = len(branches)
	}
	end := min(start+perPage, len(branches))
	out := make([]map[string]any, 0, end-start)
	for _, b := range branches[start:end] {
		out = append(out, map[string]any{
			"name": b.Name, "commit": map[string]any{"sha": b.SHA},
			"_links": map[string]any{"html": repo.URL + "/tree/" + b.Name},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (f *Fake) handleRef(w http.ResponseWriter, r *http.Request, fullName, base string) {
	if !f.preflight(RouteRef, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	f.mu.Lock()
	empty := len(f.branches[fullName]) == 0
	sha, ok := f.branches[fullName][base]
	f.mu.Unlock()
	if empty {
		writeJSON(w, http.StatusConflict, map[string]string{"message": "Git Repository is empty."})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ref": "refs/heads/" + base, "object": map[string]any{"sha": sha},
	})
}

func (f *Fake) handlePutContent(w http.ResponseWriter, r *http.Request, fullName, filePath string) {
	if !f.preflight(RouteCommit, w) {
		return
	}
	repo, _, ok := f.authorizeRepo(r, fullName)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	var body struct {
		Message string `json:"message"`
		Content string `json:"content"`
		Branch  string `json:"branch"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.Message == "" || body.Content == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	branch := body.Branch
	if branch == "" {
		branch = repo.DefaultBranch
	}
	if branch == "" {
		branch = "main"
	}
	f.mu.Lock()
	if f.branches[fullName] == nil {
		f.branches[fullName] = map[string]string{}
	}
	f.commitSeq++
	sha := syntheticSHA(fmt.Sprintf("init:%s:%s:%s:%d", fullName, branch, filePath, f.commitSeq))
	f.branches[fullName][branch] = sha
	f.commits[sha] = fakeCommit{Tree: syntheticSHA("base-tree:" + sha), Message: body.Message}
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{
		"content": map[string]any{"path": filePath},
		"commit":  map[string]any{"sha": sha},
	})
}

func (f *Fake) handleCreateRef(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteCreateRef, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	var body struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	if !strings.HasPrefix(body.Ref, "refs/heads/") {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid ref"})
		return
	}
	name := strings.TrimPrefix(body.Ref, "refs/heads/")
	f.mu.Lock()
	if f.branches[fullName] == nil {
		f.branches[fullName] = map[string]string{}
	}
	if _, exists := f.branches[fullName][name]; exists {
		f.mu.Unlock()
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Reference already exists"})
		return
	}
	sha := body.SHA
	if sha == "" {
		sha = syntheticSHA(fullName + "/" + name)
	}
	f.branches[fullName][name] = sha
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{
		"ref": body.Ref, "object": map[string]any{"sha": sha},
	})
}

func (f *Fake) handleBlob(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteBlob, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var body struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	data := []byte(body.Content)
	if body.Encoding == "base64" {
		decoded, err := base64.StdEncoding.DecodeString(body.Content)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid base64"})
			return
		}
		data = decoded
	}
	sha := syntheticSHA("blob:" + string(data))
	f.mu.Lock()
	f.blobs[sha] = append([]byte(nil), data...)
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"sha": sha})
}

func (f *Fake) handleTree(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteTree, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var parsed struct {
		BaseTree string      `json:"base_tree"`
		Tree     []TreeEntry `json:"tree"`
	}
	_ = json.Unmarshal(body, &parsed)
	sha := syntheticSHA("tree:" + parsed.BaseTree + ":" + string(body))
	f.mu.Lock()
	if f.trees == nil {
		f.trees = map[string][]TreeEntry{}
	}
	for i, e := range parsed.Tree {
		if e.Text != nil {
			blob := syntheticSHA("blob:" + *e.Text)
			f.blobs[blob], parsed.Tree[i].SHA = []byte(*e.Text), &blob
		}
	}
	f.trees[sha] = parsed.Tree
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"sha": sha})
}

// Commit returns what the newest commit on a branch changed, and its parents.
func (f *Fake) Commit(fullName, branch string) (map[string]TreeEntry, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	commit := f.commits[f.branches[fullName][branch]]
	out := map[string]TreeEntry{}
	for _, e := range f.trees[commit.Tree] {
		if e.SHA != nil {
			e.Content = f.blobs[*e.SHA]
		}
		out[e.Path] = e
	}
	return out, commit.Parents
}

func (f *Fake) handleCommit(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteCommit, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var body struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.Tree == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	f.mu.Lock()
	f.commitSeq++
	sha := syntheticSHA(fmt.Sprintf("commit:%s:%s:%d", body.Tree, strings.Join(body.Parents, ","), f.commitSeq))
	f.commits[sha] = fakeCommit{Tree: body.Tree, Parents: append([]string(nil), body.Parents...), Message: body.Message}
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"sha": sha})
}

func (f *Fake) handleCommitGet(w http.ResponseWriter, r *http.Request, fullName, sha string) {
	if !f.preflight(RouteCommit, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	f.mu.Lock()
	commit, ok := f.commits[sha]
	f.mu.Unlock()
	if !ok {
		// Base commits are synthetic and exist only as ref targets.
		f.mu.Lock()
		exists := false
		for _, sha2 := range f.branches[fullName] {
			if sha2 == sha {
				exists = true
				break
			}
		}
		f.mu.Unlock()
		if !exists {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		commit = fakeCommit{Tree: syntheticSHA("base-tree:" + sha)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sha": sha, "tree": map[string]any{"sha": commit.Tree}})
}

func (f *Fake) handleUpdateRef(w http.ResponseWriter, r *http.Request, fullName, name string) {
	if !f.preflight(RouteUpdateRef, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var body struct {
		SHA   string `json:"sha"`
		Force bool   `json:"force"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.SHA == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.branches[fullName][name]; !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Reference does not exist"})
		return
	}
	f.branches[fullName][name] = body.SHA
	for i := range f.pulls[fullName] {
		if f.pulls[fullName][i].HeadBranch == name && (f.pulls[fullName][i].State == "" || f.pulls[fullName][i].State == "open") {
			f.pulls[fullName][i].HeadSHA = body.SHA
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ref": "refs/heads/" + name, "object": map[string]any{"sha": body.SHA}})
}

func (f *Fake) handleTarball(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteTarball, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	_, ref, _ := strings.Cut(r.URL.Path, "/tarball/")
	f.mu.Lock()
	if f.tarballRefs == nil {
		f.tarballRefs = map[string][]string{}
	}
	f.tarballRefs[fullName] = append(f.tarballRefs[fullName], ref)
	data, byRef := f.tarballsByRef[fullName+"@"+ref]
	if !byRef {
		var own bool
		data, own = f.tarballs[fullName]
		if !own {
			data = f.tarball
		}
	}
	data = append([]byte(nil), data...)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/gzip")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (f *Fake) handleCreatePull(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RouteCreatePull, w) {
		return
	}
	repo, _, ok := f.authorizeRepo(r, fullName)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var body struct {
		Title string `json:"title"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Body  string `json:"body"`
		Draft bool   `json:"draft"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.Head == "" || body.Base == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	f.mu.Lock()
	if _, exists := f.branches[fullName][body.Head]; !exists {
		f.mu.Unlock()
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Head branch does not exist"})
		return
	}
	for _, existing := range f.pulls[fullName] {
		if existing.HeadBranch == body.Head && existing.BaseBranch == body.Base && existing.State != "closed" && existing.State != "merged" {
			f.mu.Unlock()
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "A pull request already exists"})
			return
		}
	}
	var number int64 = 1
	for _, p := range f.pulls[fullName] {
		if p.Number >= number {
			number = p.Number + 1
		}
	}
	p := Pull{
		Number: number, Title: body.Title, URL: fmt.Sprintf("%s/pull/%d", repo.URL, number),
		State: "open", Draft: body.Draft, HeadBranch: body.Head, HeadSHA: f.branches[fullName][body.Head],
		BaseBranch: body.Base, UpdatedAt: time.Now().UTC(), Body: body.Body,
	}
	f.pulls[fullName] = append(f.pulls[fullName], p)
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, normalizePull(p, repo))
}

func normalizePull(p Pull, repo Repository) map[string]any {
	state := p.State
	if state == "" {
		state = "open"
	}
	updated := p.UpdatedAt
	if updated.IsZero() {
		updated = time.Now().UTC()
	}
	apiState := "open"
	var mergedAt any
	switch state {
	case "merged":
		apiState = "closed"
		merged := p.MergedAt
		if merged == nil {
			m := updated
			merged = &m
		}
		mergedAt = merged.UTC().Format(time.RFC3339)
	case "closed":
		apiState = "closed"
		mergedAt = nil
	case "open":
		mergedAt = nil
	default:
		apiState = state
	}
	url := p.URL
	if url == "" {
		url = fmt.Sprintf("%s/pull/%d", repo.URL, p.Number)
	}
	baseBranch := p.BaseBranch
	if baseBranch == "" {
		baseBranch = repo.DefaultBranch
	}
	var headRepo any
	if !p.HeadRepoNull {
		headRepo = map[string]any{"full_name": repo.FullName}
		if p.Fork {
			headRepo = map[string]any{"full_name": "fork/" + repo.FullName}
		}
	}
	mergeable := true
	if p.Mergeable != nil {
		mergeable = *p.Mergeable
	}
	mergeableState := p.MergeableState
	if mergeableState == "" {
		mergeableState = "clean"
	}
	return map[string]any{
		"number": p.Number, "title": p.Title, "html_url": url,
		"node_id": fmt.Sprintf("PR_%s_%d", repo.FullName, p.Number),
		"state":   apiState, "draft": p.Draft, "merged": state == "merged", "merged_at": mergedAt,
		"mergeable": mergeable, "mergeable_state": mergeableState,
		"updated_at": updated.UTC().Format(time.RFC3339),
		"head": map[string]any{
			"ref": p.HeadBranch, "sha": p.HeadSHA, "repo": headRepo,
		},
		"base": map[string]any{"ref": baseBranch},
	}
}

func (f *Fake) PullComments(fullName string, number int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := fmt.Sprintf("%s#%d", fullName, number)
	return append([]string(nil), f.pullComments[key]...)
}

func (f *Fake) SetMergeStatus(fullName string, number int64, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mergeFail == nil {
		f.mergeFail = map[string]int{}
	}
	key := fmt.Sprintf("%s#%d", fullName, number)
	if status == 0 {
		delete(f.mergeFail, key)
	} else {
		f.mergeFail[key] = status
	}
}

// LastMergeMethod returns the merge_method sent by the most recent merge call.
func (f *Fake) LastMergeMethod(fullName string, number int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mergeMethods[fmt.Sprintf("%s#%d", fullName, number)]
}

func (f *Fake) handleGetPull(w http.ResponseWriter, r *http.Request, fullName, numText string) {
	repo, _, ok := f.authorizeRepo(r, fullName)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	num, err := strconv.ParseInt(numText, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	f.mu.Lock()
	var found *Pull
	for i := range f.pulls[fullName] {
		if f.pulls[fullName][i].Number == num {
			p := f.pulls[fullName][i]
			found = &p
			break
		}
	}
	var diffText string
	if found != nil && strings.Contains(r.Header.Get("Accept"), "diff") {
		var b strings.Builder
		commit := f.commits[found.HeadSHA]
		for _, entry := range f.trees[commit.Tree] {
			content := entry.Content
			if len(content) == 0 && entry.SHA != nil {
				content = f.blobs[*entry.SHA]
			}
			fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", entry.Path, entry.Path, entry.Path, entry.Path)
			if entry.SHA == nil && entry.Text == nil {
				b.WriteString("-deleted\n")
			} else if len(content) > 0 {
				for _, line := range strings.Split(strings.TrimRight(string(content), "\n"), "\n") {
					b.WriteString("+" + line + "\n")
				}
			} else if entry.Text != nil {
				for _, line := range strings.Split(strings.TrimRight(*entry.Text, "\n"), "\n") {
					b.WriteString("+" + line + "\n")
				}
			}
		}
		diffText = b.String()
	}
	f.mu.Unlock()
	if found == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "diff") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(diffText))
		return
	}
	writeJSON(w, http.StatusOK, normalizePull(*found, repo))
}

func (f *Fake) handlePullComments(w http.ResponseWriter, r *http.Request, fullName, numText string) {
	if !f.preflight(RoutePullComments, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	num, err := strconv.ParseInt(numText, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	page, perPage := pageParams(r)
	f.mu.Lock()
	key := fmt.Sprintf("%s#%d", fullName, num)
	comments := f.pullComments[key]
	start := (page - 1) * perPage
	if start > len(comments) {
		start = len(comments)
	}
	end := min(start+perPage, len(comments))
	out := make([]map[string]any, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, map[string]any{"id": i + 1, "body": comments[i]})
	}
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (f *Fake) handleCreatePullComment(w http.ResponseWriter, r *http.Request, fullName, numText string) {
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	num, err := strconv.ParseInt(numText, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request"})
		return
	}
	f.mu.Lock()
	if f.pullComments == nil {
		f.pullComments = map[string][]string{}
	}
	key := fmt.Sprintf("%s#%d", fullName, num)
	f.pullComments[key] = append(f.pullComments[key], body.Body)
	id := len(f.pullComments[key])
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "body": body.Body})
}

func (f *Fake) handleGraphQL(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.verifyToken(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var body struct {
		Variables struct {
			ID string `json:"id"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Invalid request"})
		return
	}
	f.mu.Lock()
	if strings.HasPrefix(body.Variables.ID, "PR_") {
		rest := strings.TrimPrefix(body.Variables.ID, "PR_")
		if idx := strings.LastIndex(rest, "_"); idx > 0 {
			fullName := rest[:idx]
			if num, err := strconv.ParseInt(rest[idx+1:], 10, 64); err == nil {
				for i := range f.pulls[fullName] {
					if f.pulls[fullName][i].Number == num {
						f.pulls[fullName][i].Draft = false
					}
				}
			}
		}
	}
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"markPullRequestReadyForReview": map[string]any{"pullRequest": map[string]any{"isDraft": false}}}})
}

func (f *Fake) handleMergePull(w http.ResponseWriter, r *http.Request, fullName, numText string) {
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if !f.preflight(RouteMergePull, w) {
		return
	}
	var body struct {
		MergeMethod string `json:"merge_method"`
		SHA         string `json:"sha"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	}
	num, err := strconv.ParseInt(numText, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	f.mu.Lock()
	key := fmt.Sprintf("%s#%d", fullName, num)
	method := body.MergeMethod
	if method == "" {
		method = "merge"
	}
	if f.mergeMethods == nil {
		f.mergeMethods = map[string]string{}
	}
	f.mergeMethods[key] = method
	if code := f.mergeFail[key]; code != 0 {
		f.mu.Unlock()
		writeJSON(w, code, map[string]string{"message": "Pull Request is not mergeable"})
		return
	}
	for i := range f.pulls[fullName] {
		if f.pulls[fullName][i].Number == num {
			p := &f.pulls[fullName][i]
			if body.SHA != "" && p.HeadSHA != "" && !strings.EqualFold(body.SHA, p.HeadSHA) {
				f.mu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]string{"message": "Head branch was modified"})
				return
			}
			if p.Draft {
				f.mu.Unlock()
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"message": "Pull Request is still a draft"})
				return
			}
			now := time.Now().UTC()
			p.State = "merged"
			p.MergedAt = &now
			if p.BaseBranch != "" && p.HeadSHA != "" {
				if f.branches[fullName] == nil {
					f.branches[fullName] = map[string]string{}
				}
				f.branches[fullName][p.BaseBranch] = p.HeadSHA
			}
			sha := p.HeadSHA
			f.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"sha": sha, "merged": true, "message": "Pull Request successfully merged"})
			return
		}
	}
	f.mu.Unlock()
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (f *Fake) handlePulls(w http.ResponseWriter, r *http.Request, fullName string) {
	if !f.preflight(RoutePulls, w) {
		return
	}
	repo, _, ok := f.authorizeRepo(r, fullName)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	f.mu.Lock()
	pulls := append([]Pull(nil), f.pulls[fullName]...)
	f.mu.Unlock()
	if wantHead := r.URL.Query().Get("head"); wantHead != "" {
		filtered := pulls[:0]
		for _, p := range pulls {
			if strings.HasSuffix(wantHead, ":"+p.HeadBranch) {
				filtered = append(filtered, p)
			}
		}
		pulls = filtered
	}
	if wantBase := r.URL.Query().Get("base"); wantBase != "" {
		filtered := pulls[:0]
		for _, p := range pulls {
			if p.BaseBranch == wantBase || (p.BaseBranch == "" && wantBase == repo.DefaultBranch) {
				filtered = append(filtered, p)
			}
		}
		pulls = filtered
	}
	if wantState := r.URL.Query().Get("state"); wantState != "" && wantState != "all" {
		filtered := pulls[:0]
		for _, p := range pulls {
			state := p.State
			if state == "" {
				state = "open"
			}
			if state == wantState {
				filtered = append(filtered, p)
			}
		}
		pulls = filtered
	}
	sort.SliceStable(pulls, func(i, j int) bool {
		if pulls[i].UpdatedAt.Equal(pulls[j].UpdatedAt) {
			return pulls[i].Number > pulls[j].Number
		}
		return pulls[i].UpdatedAt.After(pulls[j].UpdatedAt)
	})
	items := make([]map[string]any, 0, len(pulls))
	for _, p := range pulls {
		items = append(items, normalizePull(p, repo))
	}
	encoded, _ := json.Marshal(items)
	sum := sha256.Sum256(encoded)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	page, _ := pageParams(r)
	if page == 1 && ifNoneMatch(r, etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if f.takeRate(w, r) {
		return
	}
	if page == 1 {
		w.Header().Set("ETag", etag)
	}
	perPage := 100
	if raw := r.URL.Query().Get("per_page"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 100 {
			perPage = n
		}
	}
	start := (page - 1) * perPage
	if start > len(items) {
		start = len(items)
	}
	end := min(start+perPage, len(items))
	writeJSON(w, http.StatusOK, items[start:end])
}

func (f *Fake) handleChecks(w http.ResponseWriter, r *http.Request, fullName, sha string) {
	if !f.preflight(RouteChecks, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	f.mu.Lock()
	runs := append([]CheckRun(nil), f.checks[fullName+"@"+sha]...)
	f.mu.Unlock()
	out := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		status := run.Status
		if status == "" {
			status = "completed"
		}
		var conclusion any
		if run.Conclusion != "" {
			conclusion = run.Conclusion
		}
		name := run.Name
		if name == "" {
			name = "check"
		}
		out = append(out, map[string]any{"name": name, "status": status, "conclusion": conclusion})
	}
	writeJSON(w, http.StatusOK, map[string]any{"total_count": len(out), "check_runs": out})
}

func (f *Fake) handleStatus(w http.ResponseWriter, r *http.Request, fullName, sha string) {
	if !f.preflight(RouteStatuses, w) {
		return
	}
	if _, _, ok := f.authorizeRepo(r, fullName); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	if f.takeRate(w, r) {
		return
	}
	f.mu.Lock()
	status, ok := f.statuses[fullName+"@"+sha]
	f.mu.Unlock()
	if !ok {
		status = Status{State: "pending", TotalCount: 0}
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": status.State, "total_count": status.TotalCount})
}
