package admin_test

import (
	"strings"
	"testing"

	"still/internal/api"
)

func TestProjectVisibilityGrantsAndReceiptScope(t *testing.T) {
	s := setup(t)
	other := s.person(t, "other", "admin")
	hidden := s.person(t, "hidden", "admin")
	p := s.project(t, "AA", api.Workspace)
	const path = "/projects/AA/settings"
	settings := api.ProjectSettingsInput{Name: "Changed", Color: "#ABCDEF", Visibility: api.Private, LeadId: s.member, ExpectedRevision: p.Revision}
	edit := func(actor, key string) response { return s.send(actor, "PATCH", path, key, settings) }
	grant := func(actor, id, key string, granted bool, version int64) response {
		return s.send(actor, "PUT", "/projects/AA/access", key, api.ProjectAccessInput{UserId: id, Granted: granted, ExpectedRevision: version})
	}
	for _, user := range []string{s.viewer, s.member} {
		expect(t, s.get(user, path), 403)
		expect(t, edit(user, "denied"), 403)
		expect(t, grant(user, user, "deny-grant", true, p.Revision), 403)
	}
	// Neither the acting administrator nor the new lead has a grant yet.
	updated := decode[api.Project](t, edit(other, "settings"), 200)
	if updated.Revision != p.Revision+1 || updated.Key != p.Key || updated.Lead.Id != s.member || updated.Visibility != api.Private {
		t.Fatalf("wrong revision or transition: %+v", updated)
	}
	replay := decode[api.Project](t, edit(other, "settings"), 200)
	if replay != updated {
		t.Fatal("settings retried more than once")
	}
	expect(t, edit(other, "stale"), 409)
	expect(t, s.get(s.member, path), 403)
	expect(t, s.get(hidden, path), 404)
	expect(t, edit(hidden, "hidden"), 404)
	expect(t, grant(hidden, hidden, "hidden-grant", true, updated.Revision), 404)
	if list := decode[api.AdminProjects](t, s.get(hidden, "/admin/projects"), 200); len(list.Items) != 0 {
		t.Fatal("private project disclosed")
	}
	if list := decode[api.AdminProjects](t, s.get(other, "/admin/projects"), 200); len(list.Items) != 1 || list.Items[0].Project != updated {
		t.Fatal("visible project missing or wrong revision")
	}
	page := decode[api.ProjectSettings](t, s.get(s.owner, path), 200)
	if len(page.People) != 5 {
		t.Fatal("missing candidate")
	}
	for _, person := range page.People {
		if person.Granted != (person.Person.Id != hidden) {
			t.Fatal("explicit grants not preserved")
		}
	}
	settings.LeadId, settings.ExpectedRevision = hidden, updated.Revision
	expect(t, edit(other, "invalid-lead"), 409)
	expect(t, grant(other, s.member, "remove-lead", false, updated.Revision), 409)
	expect(t, grant(other, other, "self", false, updated.Revision), 409)
	expect(t, grant(other, hidden, "old", true, p.Revision), 409)
	expect(t, grant(other, hidden, "allow", true, updated.Revision), 200)
	expect(t, grant(other, hidden, "allow", true, updated.Revision), 200)
	expect(t, s.get(hidden, path), 200)
	expect(t, grant(s.owner, other, "remove", false, updated.Revision+1), 200)
	settings.LeadId, settings.ExpectedRevision = s.member, p.Revision
	expect(t, edit(other, "settings"), 404)
	expect(t, grant(other, hidden, "allow", true, updated.Revision), 404)
	expect(t, s.get(other, path), 404)
	s.check(t, `SELECT revision=$2 FROM projects WHERE id=$1`, p.Id, p.Revision+3)
}

func TestMemberLifecyclePreservesHistoryNotGrants(t *testing.T) {
	s := setup(t)
	other := s.person(t, "other", "admin")
	private := s.project(t, "AA", api.Private)
	public := s.project(t, "BB", api.Workspace)
	expect(t, s.edit(s.owner, s.viewer, "lead", "viewer", false, 1), 409)
	denial := s.edit(other, s.owner, "demote", "viewer", true, 1)
	expect(t, denial, 409)
	if strings.Contains(denial.body, private.Id) || strings.Contains(denial.body, private.Key) {
		t.Fatal("conflict disclosed hidden project")
	}
	s.exec(t, `INSERT INTO project_access(workspace_id,project_id,user_id) VALUES ($1,$2,$3)`, s.ws, private.Id, other)
	s.exec(t, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,action,after_state) VALUES ($1,$2,$3,'api','legacy','{}')`, s.ws, private.Id, other)
	s.exec(t, `INSERT INTO login_challenges(token_hash,workspace_id,user_id,auth_version,expires_at) SELECT token_hash,workspace_id,user_id,auth_version,expires_at FROM sessions WHERE user_id=$1`, other)
	expect(t, s.send(other, "POST", "/admin/handoffs", "invite", api.HandoffInput{Kind: "invite", Role: "member", Email: "new@example.test", TokenDigest: strings.Repeat("ab", 32)}), 201)
	expect(t, s.send(s.owner, "POST", "/admin/handoffs", "reset", api.HandoffInput{Kind: "reset", UserId: &other, Email: "other@example.test", TokenDigest: strings.Repeat("bc", 32)}), 201)
	entry := decode[api.DirectoryEntry](t, s.edit(s.owner, other, "deactivate", "admin", false, 1), 200)
	if entry.Active || entry.Version != 2 {
		t.Fatal("deactivation failed")
	}
	expect(t, s.edit(s.owner, other, "deactivate", "admin", false, 1), 200)
	expect(t, s.edit(s.owner, other, "stale", "admin", true, 1), 409)
	expect(t, s.get(other, "/admin/people"), 401)
	s.check(t, `SELECT auth_version=2 AND NOT active AND NOT EXISTS (SELECT FROM sessions WHERE user_id=$1)
		AND NOT EXISTS (SELECT FROM login_challenges) AND NOT EXISTS (SELECT FROM account_handoffs WHERE revoked_at IS NULL)
		AND NOT EXISTS (SELECT FROM project_access WHERE user_id=$1) FROM memberships WHERE user_id=$1`, other)
	s.check(t, `SELECT count(*)=2 AND bool_and(revision=2) FROM projects WHERE id IN ($1,$2)`, private.Id, public.Id)
	page := decode[api.PeoplePage](t, s.get(s.owner, "/admin/people?state=inactive&q=OthER"), 200)
	if page.Total != 1 || page.Items[0].Id != other {
		t.Fatal("inactive member missing")
	}
	s.check(t, `SELECT count(*)=1 FROM audit_log WHERE actor_id=$1 AND action='legacy'`, other)
	expect(t, s.edit(s.owner, other, "reactivate", "admin", true, 2), 200)
	s.login(t, other, "new-session")
	expect(t, s.get("new-session", "/projects/AA/settings"), 404)
	expect(t, s.get("new-session", "/projects/BB/settings"), 200)
	s.check(t, `SELECT revision=3 FROM projects WHERE id=$1`, public.Id)
}

func TestConcurrentLastAdminChecks(t *testing.T) {
	for _, scope := range []string{"workspace", "private"} {
		t.Run(scope, func(t *testing.T) {
			s := setup(t)
			other := s.person(t, "other", "admin")
			if scope == "private" {
				s.person(t, "outside", "admin")
				p := s.project(t, "AA", api.Private)
				s.exec(t, `INSERT INTO project_access(workspace_id,project_id,user_id) VALUES ($1,$2,$3)`, s.ws, p.Id, other)
			}
			start := make(chan struct{})
			results := make(chan response, 2)
			for _, user := range []string{s.owner, other} {
				go func() { <-start; results <- s.edit(user, user, "demote", "member", true, 1) }()
			}
			close(start)
			a, b := <-results, <-results
			if a.status == 409 {
				a, b = b, a
			}
			expect(t, a, 200)
			expect(t, b, 409)
			s.check(t, `SELECT count(*)=1 FROM memberships WHERE user_id IN ($1,$2) AND active AND role='admin'`, s.owner, other)
			s.check(t, `SELECT count(*)=1 FROM audit_log WHERE action='member.updated'`)
		})
	}
}

func TestAuditChecksVisibilityBeforeKeysetPagination(t *testing.T) {
	s := setup(t)
	other := s.person(t, "other", "admin")
	visible := s.project(t, "AA", api.Workspace)
	hidden := s.project(t, "BB", api.Private)
	// A timestamp tie, a hidden event ahead of both and deliberately
	// sensitive legacy snapshots. Only the explicit metadata may escape.
	for _, p := range []api.Project{visible, hidden} {
		s.exec(t, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,action,category,after_state,created_at)
			SELECT $1,$2,$3,'api','legacy','transfer','{"body":"never-show"}',$4::text::timestamptz FROM generate_series(1,2)`, s.ws, p.Id, s.viewer,
			map[string]string{"AA": "2025-01-01T00:00:00Z", "BB": "2025-01-02T00:00:00Z"}[p.Key])
	}
	const path = "/admin/audit?category=transfer&limit=1"
	first := decode[api.AuditPage](t, s.get(other, path), 200)
	if first.NextBefore == nil || len(first.Items) != 1 {
		t.Fatal("missing visible page")
	}
	second := decode[api.AuditPage](t, s.get(other, path+"&before="+*first.NextBefore), 200)
	if second.NextBefore != nil || len(second.Items) != 1 || first.Items[0].Id == second.Items[0].Id {
		t.Fatal("keyset pagination skipped or repeated a row")
	}
	for _, page := range []api.AuditPage{first, second} {
		item := page.Items[0]
		if item.Detail != "" || item.Subject != "" || item.Actor.Id != s.viewer || item.ProjectKey == nil || *item.ProjectKey != visible.Key {
			t.Fatal("unsafe audit projection")
		}
	}
	all := s.get(other, "/admin/audit")
	expect(t, all, 200)
	if strings.Contains(all.body, "never-show") || strings.Contains(all.body, hidden.Key) {
		t.Fatal("leaked legacy content or private activity")
	}
	expect(t, s.get(other, path+"&before=bogus"), 400)
}
