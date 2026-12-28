package github

import (
	"testing"

	"still/internal/api"
)

func routeTestRule(rules []api.GithubRule, event api.GithubRuleEvent) api.GithubRule {
	for _, rule := range rules {
		if rule.Event == event {
			return rule
		}
	}
	return api.GithubRule{}
}

func TestRouteProjectGithubRulesValidationVersionsAndColumnDeletion(t *testing.T) {
	s := routeTestSetup(t)
	s.addGithubRepo(9001, "acme/app")
	routeTestExpect(t, s.connect("connect", 1, ""), 200)
	project := s.project("PRJ", "workspace", s.viewer)
	other := s.project("OTH", "workspace", s.viewer)
	repo := s.repoID(9001)
	base := "main"
	routeTestExpect(t, s.send("admin", "PUT", "/admin/github/repositories/"+repo, "link",
		routeTestLinks(1, project.id, base)), 200)

	view := routeTestDecode[api.ProjectGithub](t, s.get("admin", "/projects/PRJ/github"), 200)
	if !view.Connected || len(view.Repositories) != 1 || view.Repositories[0].FullName != "acme/app" ||
		view.Repositories[0].BaseBranch != "main" || len(view.Columns) != 4 || view.Version != 1 || len(view.Rules) != 4 {
		t.Fatalf("wrong project github view: %+v", view)
	}
	wantOrder := []api.GithubRuleEvent{api.GithubBranchCreated, api.GithubPullOpened, api.GithubPullMerged, api.GithubPullClosed}
	for i, event := range wantOrder {
		if view.Rules[i].Event != event || view.Rules[i].ColumnId != nil || view.Rules[i].Enabled {
			t.Fatalf("wrong initial rule %d: %+v", i, view.Rules[i])
		}
	}

	c1, c2, c3 := project.columns[1], project.columns[2], project.columns[3]
	valid := []api.GithubRule{
		{Event: api.GithubBranchCreated, ColumnId: &c1, Enabled: true},
		{Event: api.GithubPullOpened, ColumnId: &c2, Enabled: true},
		{Event: api.GithubPullMerged, ColumnId: &c3, Enabled: false},
		{Event: api.GithubPullClosed, ColumnId: nil, Enabled: false},
	}
	invalidCases := []struct {
		name  string
		rules []api.GithubRule
	}{
		{"three", valid[:3]},
		{"duplicate", []api.GithubRule{valid[0], valid[0], valid[2], valid[3]}},
		{"bad-event", []api.GithubRule{{Event: "bogus", Enabled: false}, valid[1], valid[2], valid[3]}},
		{"enabled-no-column", []api.GithubRule{{Event: api.GithubBranchCreated, ColumnId: nil, Enabled: true}, valid[1], valid[2], valid[3]}},
		{"other-project-column", []api.GithubRule{{Event: api.GithubBranchCreated, ColumnId: &other.columns[1], Enabled: true}, valid[1], valid[2], valid[3]}},
		{"bad-column", []api.GithubRule{{Event: api.GithubBranchCreated, ColumnId: routeTestPtr("not-a-column"), Enabled: true}, valid[1], valid[2], valid[3]}},
	}
	for _, tc := range invalidCases {
		resp := s.send("admin", "PUT", "/projects/PRJ/github/rules", "invalid-"+tc.name, api.SaveGithubRulesInput{
			ExpectedVersion: 1, Rules: tc.rules,
		})
		if err := routeTestDecode[api.APIError](t, resp, 400); err.Code != "invalid_request" {
			t.Fatalf("%s: wrong error %+v", tc.name, err)
		}
	}
	s.check(`SELECT count(*)=0 FROM github_rule_settings WHERE project_id=$1`, project.id)

	saved := routeTestDecode[api.ProjectGithub](t, s.send("admin", "PUT", "/projects/PRJ/github/rules", "rules1",
		api.SaveGithubRulesInput{ExpectedVersion: 1, Rules: valid}), 200)
	s.check(`SELECT count(*)=1 FROM audit_log WHERE project_id=$1 AND category='project' AND action='github.rules.saved' AND actor_id=$2`, project.id, s.admin)
	if saved.Version != 2 || len(saved.Rules) != 4 {
		t.Fatalf("rules save wrong: %+v", saved)
	}
	for i, event := range wantOrder {
		if saved.Rules[i].Event != event {
			t.Fatalf("rule order changed: %+v", saved.Rules)
		}
	}
	if r := routeTestRule(saved.Rules, api.GithubBranchCreated); r.ColumnId == nil || *r.ColumnId != c1 || !r.Enabled {
		t.Fatalf("branch rule wrong: %+v", r)
	}
	if r := routeTestRule(saved.Rules, api.GithubPullOpened); r.ColumnId == nil || *r.ColumnId != c2 || !r.Enabled {
		t.Fatalf("opened rule wrong: %+v", r)
	}
	if r := routeTestRule(saved.Rules, api.GithubPullMerged); r.ColumnId == nil || *r.ColumnId != c3 || r.Enabled {
		t.Fatalf("disabled rule with column not kept: %+v", r)
	}
	if r := routeTestRule(saved.Rules, api.GithubPullClosed); r.ColumnId != nil || r.Enabled {
		t.Fatalf("nil column rule not deleted: %+v", r)
	}
	s.check(`SELECT count(*)=3 FROM github_rules WHERE project_id=$1`, project.id)
	s.check(`SELECT updated_by=$2 AND version=2 FROM github_rule_settings WHERE project_id=$1`, project.id, s.admin)

	stale := s.send("admin", "PUT", "/projects/PRJ/github/rules", "stale", api.SaveGithubRulesInput{
		ExpectedVersion: 1, Rules: valid,
	})
	if err := routeTestDecode[api.APIError](t, stale, 409); err.Code != "version_conflict" {
		t.Fatalf("wrong stale rules: %+v", err)
	}

	second := []api.GithubRule{
		{Event: api.GithubBranchCreated, ColumnId: &c1, Enabled: false},
		{Event: api.GithubPullOpened, ColumnId: nil, Enabled: false},
		{Event: api.GithubPullMerged, ColumnId: &c2, Enabled: true},
		{Event: api.GithubPullClosed, ColumnId: nil, Enabled: false},
	}
	next := routeTestDecode[api.ProjectGithub](t, s.send("admin", "PUT", "/projects/PRJ/github/rules", "rules2",
		api.SaveGithubRulesInput{ExpectedVersion: 2, Rules: second}), 200)
	if next.Version != 3 {
		t.Fatalf("rules version did not advance: %+v", next)
	}
	s.check(`SELECT count(*)=2 FROM github_rules WHERE project_id=$1`, project.id)
	s.check(`SELECT enabled=false FROM github_rules WHERE project_id=$1 AND event='branch_created'`, project.id)

	s.exec(`DELETE FROM columns WHERE project_id=$1 AND id=$2`, project.id, c2)
	afterDelete := routeTestDecode[api.ProjectGithub](t, s.get("admin", "/projects/PRJ/github"), 200)
	if afterDelete.Version != 3 {
		t.Fatalf("column deletion changed rule version: %+v", afterDelete)
	}
	if r := routeTestRule(afterDelete.Rules, api.GithubPullMerged); r.ColumnId != nil || r.Enabled {
		t.Fatalf("deleted column rule still present: %+v", r)
	}
	if r := routeTestRule(afterDelete.Rules, api.GithubBranchCreated); r.ColumnId == nil || *r.ColumnId != c1 || r.Enabled {
		t.Fatalf("other rule changed after column deletion: %+v", r)
	}
	s.check(`SELECT count(*)=1 FROM github_rules WHERE project_id=$1`, project.id)

	// Permissions: project.manage is required; hidden private projects are 404.
	routeTestExpect(t, s.get("member", "/projects/PRJ/github"), 403)
	routeTestExpect(t, s.get("viewer", "/projects/PRJ/github"), 403)
	routeTestExpect(t, s.send("member", "PUT", "/projects/PRJ/github/rules", "member-denied",
		api.SaveGithubRulesInput{ExpectedVersion: 3, Rules: second}), 403)
	routeTestExpect(t, s.send("viewer", "PUT", "/projects/PRJ/github/rules", "viewer-denied",
		api.SaveGithubRulesInput{ExpectedVersion: 3, Rules: second}), 403)
	private := s.project("PRIV", "private", s.viewer)
	routeTestExpect(t, s.get("admin2", "/projects/PRIV/github"), 404)
	routeTestExpect(t, s.send("admin2", "PUT", "/projects/PRIV/github/rules", "hidden",
		api.SaveGithubRulesInput{ExpectedVersion: 1, Rules: second}), 404)
	routeTestExpect(t, s.get("outside", "/projects/PRJ/github"), 404)
	_ = private
}

func TestRouteProjectGithubNotConnected(t *testing.T) {
	s := routeTestSetup(t)
	project := s.project("PRJ", "workspace", s.viewer)
	view := routeTestDecode[api.ProjectGithub](t, s.get("admin", "/projects/PRJ/github"), 200)
	if view.Connected || view.Version != 1 || len(view.Repositories) != 0 || len(view.Columns) != 4 || len(view.Rules) != 4 {
		t.Fatalf("wrong not connected view: %+v", view)
	}
	for _, rule := range view.Rules {
		if rule.ColumnId != nil || rule.Enabled {
			t.Fatalf("unexpected rule when not connected: %+v", rule)
		}
	}
	_ = project
}
