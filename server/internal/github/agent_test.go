package github

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"still/internal/github/githubtest"
)

func TestLinkedRepositories(t *testing.T) {
	f := newFixture(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO github_connections(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING`, f.ws)
	exec(`DELETE FROM github_repositories`)
	list := func(project string) string {
		t.Helper()
		repos, err := f.svc.LinkedRepositories(f.ctx, f.ws, project)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range repos {
			out = append(out, fmt.Sprintf("%d %d %s %s %q", r.ExternalID, r.InstallationID, r.FullName, r.BaseBranch, r.Notes))
		}
		return strings.Join(out, "; ")
	}
	if got := list(f.project); got != "" {
		t.Fatal(got)
	}
	exec(`INSERT INTO github_repositories(workspace_id,external_id,installation_id,full_name,url,default_branch,available) VALUES
		($1,1,7,'acme/zebra','https://github.example/z','main',true),
		($1,2,7,'Acme/bison','https://github.example/b','main',true),
		($1,3,7,'acme/ant','https://github.example/a','main',false),
		($1,4,7,'acme/aardvark','https://github.example/v','main',true)`, f.ws)
	exec(`INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
		SELECT workspace_id,$1,id,CASE external_id WHEN 2 THEN 'develop' ELSE 'main' END FROM github_repositories WHERE external_id<4`, f.project)
	other, _, _, _ := f.projectWithKey("OT")
	exec(`INSERT INTO github_project_repositories(workspace_id,project_id,repository_id,base_branch)
		SELECT workspace_id,$1,id,'release' FROM github_repositories WHERE external_id=2`, other)
	exec(`UPDATE github_project_repositories SET agent_notes='The API' WHERE project_id=$1 AND repository_id=(SELECT id FROM github_repositories WHERE external_id=2)`, f.project)
	// A shared repository has its own base branch and notes in each project.
	if got := list(other); got != `2 7 Acme/bison release ""` {
		t.Fatal(got)
	}
	// Neither the unavailable repository nor the unlinked one.
	if got := list(f.project); got != `2 7 Acme/bison develop "The API"; 1 7 acme/zebra main ""` {
		t.Fatal(got)
	}
}

func TestPublishFromAnEarlierCommit(t *testing.T) {
	fake := githubtest.New()
	defer fake.Close()
	fake.AddInstallation(77, false)
	repo := fake.AddRepository(77, 9001, "acme/widget", "main")
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{ExternalID: repo.ID, InstallationID: 77, FullName: repo.FullName, DefaultBranch: "main"}
	seen, err := client.PublishBase(t.Context(), r, "main")
	if err != nil || seen == "" {
		t.Fatal(seen, err)
	}
	var known *Error
	if _, err := client.PublishBase(t.Context(), r, "gone"); !errors.As(err, &known) || known.Code != "not_found" {
		t.Fatal(err)
	}
	fake.SetBranches(repo.FullName, githubtest.Branch{Name: "main", SHA: strings.Repeat("b2", 20)}, githubtest.Branch{Name: "old", SHA: seen})
	if _, err := client.PublishDraftPullFrom(t.Context(), r, "main", seen, "WR-1-agent", "t", "b", []Change{{Path: "a", Content: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	if _, parents := fake.Commit(repo.FullName, "WR-1-agent"); !slices.Equal(parents, []string{seen}) {
		t.Fatal("built on the wrong commit", parents)
	}
	// Without write access an agent must not start at all.
	fake.SetRouteStatus(githubtest.RouteToken, 422, "")
	fresh, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.PublishBase(t.Context(), r, "main"); !errors.As(err, &known) || known.Code != "auth" {
		t.Fatal(err)
	}
}

func TestPublishBaseInitializesEmptyRepo(t *testing.T) {
	fake := githubtest.New()
	defer fake.Close()
	fake.AddInstallation(77, false)
	repo := fake.AddRepository(77, 9002, "acme/empty", "main")
	fake.SetBranches(repo.FullName)
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{ExternalID: repo.ID, InstallationID: 77, FullName: repo.FullName, DefaultBranch: "main"}

	// Continuation checks treat an empty repository as having no prior branch.
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "HH-1-agent-12345678"); err != nil || ok || sha != "" {
		t.Fatalf("ContinuationBranch = %q %v %v, want empty false nil", sha, ok, err)
	}

	// PublishBase initializes the empty repo with an initial commit on main.
	baseSHA, err := client.PublishBase(t.Context(), r, "main")
	if err != nil || len(baseSHA) < 40 || len(baseSHA) > 64 {
		t.Fatalf("PublishBase = %q, %v", baseSHA, err)
	}

	// Subsequent PublishBase returns the same commit and PublishDraftPullFrom works.
	again, err := client.PublishBase(t.Context(), r, "main")
	if err != nil || again != baseSHA {
		t.Fatalf("PublishBase second call = %q, %v (want %q)", again, err, baseSHA)
	}
	pull, err := client.PublishDraftPullFrom(t.Context(), r, "main", baseSHA, "HH-1-agent-12345678", "Init app", "Body", []Change{{Path: "app.txt", Content: []byte("hello")}})
	if err != nil || pull.Number == 0 {
		t.Fatalf("PublishDraftPullFrom = %+v, %v", pull, err)
	}
}
