package admin_test

import (
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

func TestInvitationReviewRotationAndRevocation(t *testing.T) {
	s := setup(t)
	request := s.value(t, `INSERT INTO account_requests(workspace_id,email,kind) VALUES ($1,'new@example.test','join') RETURNING id`, s.ws)
	in := api.HandoffInput{Kind: "invite", Email: " New@Example.Test ", Role: "viewer", RequestId: &request, TokenDigest: strings.Repeat("ab", 32)}
	issue := func(key string) response { return s.send(s.owner, "POST", "/admin/handoffs", key, in) }
	expect(t, s.send(s.member, "POST", "/admin/handoffs", "denied", in), 403)
	expect(t, issue("disabled-domain"), 409)
	s.exec(t, `UPDATE workspaces SET join_domain='example.test'`)
	in.Role = "admin"
	expect(t, issue("elevate"), 400)
	in.Role = "viewer"
	in.Email = "else@example.test"
	expect(t, issue("mismatch"), 409)
	in.Email = "New@Example.Test"
	in.TokenDigest = strings.Repeat("AB", 32)
	expect(t, issue("invalid"), 400)
	in.TokenDigest = strings.ToLower(in.TokenDigest)
	s.check(t, `SELECT count(*)=1 AND NOT EXISTS(SELECT FROM account_handoffs) FROM account_requests`)
	invitation := decode[api.DirectoryEntry](t, issue("first"), 201)
	if invitation.Email != "new@example.test" || invitation.Active || invitation.Role != "viewer" || invitation.ExpiresAt.Sub(*invitation.RequestedAt) != 72*time.Hour {
		t.Fatal("incorrect invitation")
	}
	replay := issue("first")
	if decode[api.DirectoryEntry](t, replay, 201).Id != invitation.Id || strings.Contains(replay.body, in.TokenDigest) {
		t.Fatal("unsafe receipt")
	}
	s.check(t, `SELECT token_hash=decode($1,'hex') AND NOT EXISTS(SELECT FROM account_requests) FROM account_handoffs`, in.TokenDigest)
	s.check(t, `SELECT NOT EXISTS(SELECT FROM idempotency_keys WHERE strpos(response::text,$1)>0)
		AND NOT EXISTS(SELECT FROM audit_log a WHERE strpos(to_jsonb(a)::text,$1)>0)`, in.TokenDigest)
	expect(t, issue("consumed"), 409)
	in.RequestId = nil
	in.ReplacesId = &invitation.Id
	// Reusing the digest fails after the old row has been marked revoked;
	// both changes, including the key claim, must roll back together.
	expect(t, issue("rotate"), 409)
	s.check(t, `SELECT revoked_at IS NULL FROM account_handoffs WHERE id=$1`, invitation.Id)
	in.TokenDigest = strings.Repeat("cd", 32)
	rotated := decode[api.DirectoryEntry](t, issue("rotate"), 201)
	if rotated.Id == invitation.Id {
		t.Fatal("rotation kept stale identifier")
	}
	in.TokenDigest = strings.Repeat("ef", 32)
	expect(t, issue("stale"), 409)
	in.ReplacesId = nil
	expect(t, issue("duplicate"), 409)
	page := decode[api.PeoplePage](t, s.get(s.owner, "/admin/people?state=invited&q=NEW"), 200)
	if page.Total != 1 || page.Items[0].Id != rotated.Id {
		t.Fatal("stale invitation listed")
	}
	for range 2 {
		expect(t, s.send(s.owner, "DELETE", "/admin/handoffs/"+rotated.Id, "revoke", struct{}{}), 200)
	}
	s.check(t, `SELECT count(*)=2 AND bool_and(revoked_at IS NOT NULL) FROM account_handoffs`)
	expect(t, issue("fresh"), 201)
	s.exec(t, `UPDATE account_handoffs SET created_at=now()-interval '2 days',expires_at=now()-interval '1 day' WHERE revoked_at IS NULL`)
	in.TokenDigest = strings.Repeat("12", 32)
	expect(t, issue("after-expiry"), 201)
	s.check(t, `SELECT count(*)=1 FROM account_handoffs WHERE revoked_at IS NULL`)
}

func TestResetReviewDirectoryAndIssuerDemotion(t *testing.T) {
	s := setup(t)
	other := s.person(t, "other", "admin")
	reset := s.value(t, `INSERT INTO account_requests(workspace_id,email,kind) VALUES ($1,'member@example.test','reset') RETURNING id`, s.ws)
	join := s.value(t, `INSERT INTO account_requests(workspace_id,email,kind) VALUES ($1,'new@example.test','join') RETURNING id`, s.ws)
	first := decode[api.PeoplePage](t, s.get(s.owner, "/admin/people?state=requests&limit=1"), 200)
	second := decode[api.PeoplePage](t, s.get(s.owner, "/admin/people?state=requests&limit=1&page=2"), 200)
	if first.Total != 2 || first.PageCount != 2 || len(first.Items) != 1 || first.Items[0].Kind != "resetRequest" || *first.Items[0].UserId != s.member || second.Items[0].Kind != "joinRequest" {
		t.Fatal("incorrect review queue")
	}
	expect(t, s.get(s.owner, "/admin/people?state=other"), 400)
	expect(t, s.get(s.owner, "/admin/people?limit=101"), 400)
	for range 2 {
		expect(t, s.send(s.owner, "DELETE", "/admin/requests/"+join, "dismiss", struct{}{}), 200)
	}
	in := api.HandoffInput{Kind: "reset", RequestId: &reset, Email: "member@example.test", TokenDigest: strings.Repeat("34", 32)}
	issue := func() response { return s.send(other, "POST", "/admin/handoffs", "reset", in) }
	expect(t, issue(), 400)
	in.UserId = &s.viewer
	expect(t, issue(), 404)
	in.UserId = &s.member
	entry := decode[api.DirectoryEntry](t, issue(), 201)
	if entry.Kind != "reset" || entry.ExpiresAt.Sub(*entry.RequestedAt) != time.Hour || *entry.UserId != s.member {
		t.Fatal("incorrect reset")
	}
	s.check(t, `SELECT auth_version=1 AND user_id=$1 AND role IS NULL AND NOT EXISTS(SELECT FROM account_requests) FROM account_handoffs`, s.member)
	s.check(t, `SELECT password_hash='unused' AND EXISTS(SELECT FROM sessions WHERE user_id=$1) FROM users WHERE id=$1`, s.member)
	if page := decode[api.PeoplePage](t, s.get(s.owner, "/admin/people?state=resets"), 200); page.Total != 1 {
		t.Fatal("reset not listed")
	}
	expect(t, s.edit(s.owner, other, "demotion", "viewer", true, 1), 200)
	s.check(t, `SELECT revoked_at IS NOT NULL FROM account_handoffs WHERE id=$1`, entry.Id)
	expect(t, issue(), 401)
}
