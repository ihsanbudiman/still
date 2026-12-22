package issues_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"still/internal/api"
	"still/internal/cache"
	"still/internal/issues"
)

func optionsSite(s *site, c cache.Store) *site {
	mux := http.NewServeMux()
	issues.RegisterWithCache(mux, s.db, c)
	return &site{db: s.db, mux: mux, admin: s.admin}
}

type configStore struct {
	mu         sync.Mutex
	values     map[string][]byte
	gets, sets int
	pauseFirst func()
}

func (s *configStore) Get(_ context.Context, key string, dst any) bool {
	s.mu.Lock()
	s.gets++
	data := s.values[key]
	pause := s.pauseFirst
	s.pauseFirst = nil
	s.mu.Unlock()
	if pause != nil {
		pause()
	}
	return data != nil && json.Unmarshal(data, dst) == nil
}

func (s *configStore) Set(_ context.Context, key string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	if s.values == nil {
		s.values = make(map[string][]byte)
	}
	s.values[key] = data
}

func configKey(workspace string, p api.Project) string {
	return fmt.Sprintf("still:v1:w:%s:p:%s:r:%d:config", workspace, p.Id, p.Revision)
}

func TestConfigCacheIsolationAndRevocation(t *testing.T) {
	s := setup(t)
	admin := s.admin
	viewer := s.person(t, admin.workspace, "viewer")
	outsider := s.person(t, "", "admin")
	b := s.project(t, "CA", admin, api.Private)
	s.exec(t, "INSERT INTO project_access VALUES ($1,$2,$3)", admin.workspace, b.Project.Id, viewer.id)
	const path = "/projects/CA/issue-options"
	expect(t, s.request(admin, "/projects/CA/issues", "assigned", api.CreateIssueInput{
		Title: "My task", ColumnId: b.Columns[0].Id, AssigneeId: &admin.id,
	}), 201)
	expect(t, s.request(admin, "/projects/CA/labels", "label", api.CreateLabelInput{Name: "Local"}), 201)
	expect(t, s.request(admin, "/projects/CA/releases", "release", api.CreateReleaseInput{Name: "Release"}), 201)
	s.commandSprint(t, b, "Local")
	store := &configStore{}
	cached := optionsSite(s, store)
	read := func(a account) api.IssueOptions {
		t.Helper()
		want := s.request(a, path, "", nil)
		if got := cached.request(a, path, "", nil); got != want {
			t.Fatal("cached response differs from authoritative response")
		}
		return decode[api.IssueOptions](t, want, 200)
	}
	first := read(admin)
	if first.MyWorkCount != 1 || read(viewer).MyWorkCount != 0 || len(first.People) != 2 || store.gets != 2 || store.sets != 1 {
		t.Fatal("expected shared configuration but personal counts")
	}
	key := configKey(admin.workspace, first.Project)
	body := string(store.values[key])
	if body == "" {
		t.Fatal("missing scoped revision key")
	}
	for _, forbidden := range []string{admin.id, viewer.id, `"people"`, `"myWorkCount"`, `"boards"`, `"permissions"`} {
		if strings.Contains(body, forbidden) {
			t.Fatal("cache contains personal or access-dependent data")
		}
	}

	// Same project key in another workspace, different directory. Even if
	// the store misroutes a valid payload, authorization and identity hold.
	foreign := &site{db: s.db, mux: s.mux, admin: outsider}
	other := foreign.project(t, "CA", outsider, api.Private)
	foreign.commandSprint(t, other, "Foreign")
	second := read(outsider)
	otherKey := configKey(outsider.workspace, second.Project)
	if len(store.values[otherKey]) == 0 || second.Sprints[0].Name != "Foreign" || len(second.Labels) != 0 {
		t.Fatal("foreign configuration not isolated")
	}
	for _, invalid := range [][]byte{store.values[otherKey], []byte(`{}`), []byte(`{`)} {
		store.values[key] = invalid
		read(admin)
		if string(store.values[key]) != body {
			t.Fatal("damaged or misrouted configuration was not replaced")
		}
	}

	// Grants and membership are not versioned project configuration.
	s.exec(t, "DELETE FROM project_access WHERE project_id=$1 AND user_id=$2", b.Project.Id, viewer.id)
	gets, sets := store.gets, store.sets
	expect(t, cached.request(viewer, path, "", nil), 404)
	expect(t, cached.request(account{}, path, "", nil), 401)
	if gets != store.gets || sets != store.sets {
		t.Fatal("consulted cache before authorization")
	}
	if got := read(admin); len(got.People) != 1 || got.Project.Revision != first.Project.Revision || store.sets != sets {
		t.Fatal("grant revocation was not reflected on a warm read")
	}
}

func TestConfigLateFillUsesOriginalSnapshot(t *testing.T) {
	s := setup(t)
	s.project(t, "CF", s.admin, api.Workspace)
	const path = "/projects/CF/issue-options"
	before := s.request(s.admin, path, "", nil)
	started, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	store := &configStore{pauseFirst: func() { close(started); <-resume }}
	cached := optionsSite(s, store)
	old := make(chan response, 1)
	go func() { old <- cached.request(s.admin, path, "", nil) }()
	select {
	case <-started: // authorized and read revision, but not configuration yet
	case <-time.After(3 * time.Second):
		t.Fatal("cache read did not start")
	}
	expect(t, s.request(s.admin, "/projects/CF/labels", "add", api.CreateLabelInput{Name: "New"}), 201)
	after := s.request(s.admin, path, "", nil)
	if after == before || cached.request(s.admin, path, "", nil) != after {
		t.Fatal("new revision was not visible")
	}
	unblock()
	if <-old != before || cached.request(s.admin, path, "", nil) != after || len(store.values) != 2 || store.sets != 2 {
		t.Fatal("late fill mixed snapshots or polluted the newer revision")
	}
}

func TestUnavailableCacheFallsBackToPostgres(t *testing.T) {
	s := setup(t)
	b := s.project(t, "CU", s.admin, api.Workspace)
	sp := s.commandSprint(t, b, "Planned")
	c := cache.New(t.TempDir() + "/missing.sock")
	defer c.Close()
	cached := optionsSite(s, c)
	for _, path := range []string{"/projects/CU/issue-options", "/sprints/" + sp.Id + "/burndown"} {
		want := s.request(s.admin, path, "", nil)
		expect(t, want, 200)
		if cached.request(s.admin, path, "", nil) != want {
			t.Fatal("unavailable cache changed response")
		}
	}
	if m := c.Metrics(); m.Failures != 1 || !m.Open || m.Bypassed != 3 {
		t.Fatalf("did not bypass unavailable Valkey: %+v", m)
	}
}
