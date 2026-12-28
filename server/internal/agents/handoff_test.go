package agents

import (
	"strings"
	"testing"

	"still/internal/testdb"
)

func TestParseHandoffBranches(t *testing.T) {
	md := `Original description about acme/ignored: main.

## Agent handoff

Session paused after hitting the time limit.

### Branches
- acme/widget: ` + "`WR-1-agent-11111111`" + ` (https://github.com/acme/widget/pull/1)
- beta/api -> ` + "`WR-1-agent-22222222`" + `

### What's done
- Fixed add()

## Other section
- acme/widget: other-branch
`
	got := ParseHandoffBranches(md)
	if got["acme/widget"] != "WR-1-agent-11111111" || got["beta/api"] != "WR-1-agent-22222222" {
		t.Fatalf("unexpected parsed branches: %+v", got)
	}
	if _, ok := got["acme/ignored"]; ok {
		t.Fatalf("parsed branch outside handoff section: %+v", got)
	}

	single := "## Agent handoff\n\nBranch: `WR-9-agent-abcdef01`\n"
	gotSingle := ParseHandoffBranches(single)
	if gotSingle[""] != "WR-9-agent-abcdef01" {
		t.Fatalf("unexpected single branch: %+v", gotSingle)
	}
}

func TestEnsureHandoffDescriptionPreservesOriginalAndIsIdempotent(t *testing.T) {
	ctx, db := t.Context(), testdb.New(t)
	s := NewService(db, Options{Runner: RunnerAuto})

	var ws, owner, agent, project, column, issue, session string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ('Handoff') RETURNING id`).Scan(&ws))
	must(db.QueryRow(ctx, `INSERT INTO users(name,email,password_hash) VALUES ('Owner','o@example.test','unused') RETURNING id`).Scan(&owner))
	must(db.QueryRow(ctx, `INSERT INTO users(kind,name,avatar_color) VALUES ('agent','Calvin','#465BC9') RETURNING id`).Scan(&agent))
	_, err := db.Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'admin'),($1,$3,'member')`, ws, owner, agent)
	must(err)
	_, err = db.Exec(ctx, `INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,max_minutes,max_cost_cents,created_by)
		VALUES ($1,$2,'claude-code','anthropic','m',60,500,$3)`, agent, ws, owner)
	must(err)
	must(db.QueryRow(ctx, `INSERT INTO projects(workspace_id,key,name,lead_id) VALUES ($1,'HF','Handoff',$2) RETURNING id`, ws, owner).Scan(&project))
	_, err = db.Exec(ctx, `INSERT INTO project_access(workspace_id,project_id,user_id) VALUES ($1,$2,$3)`, ws, project, agent)
	must(err)
	must(db.QueryRow(ctx, `INSERT INTO columns(project_id,name,category,color,position) VALUES ($1,'To do','todo','#000000',0) RETURNING id`, project).Scan(&column))
	must(db.QueryRow(ctx, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank,description,body)
		VALUES ($1,$2,1,'Build feature',$3,$4,100,'Original spec details.','{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Original spec details."}]}]}') RETURNING id`,
		ws, project, column, owner).Scan(&issue))
	must(db.QueryRow(ctx, `INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,state)
		VALUES ($1,$2,$3,$4,$5,'{}','working') RETURNING id`, ws, project, issue, agent, owner).Scan(&session))

	v1, err := s.IssueBodyVersion(ctx, project, issue)
	must(err)

	// 1. Runner fallback when agent did not update the description (also tests # heading sanitization).
	saved, err := s.EnsureHandoffDescription(ctx, session, HandoffInput{
		LimitReason:       "time",
		LimitMessage:      "time limit of 60 minutes",
		BeforeBodyVersion: v1,
		Branches:          []HandoffBranch{{Repository: "acme/widget", Branch: "HF-1-agent-11111111", PullURL: "https://github.com/acme/widget/pull/1", Pushed: true}},
		AgentSummary:      "# Raw H1 heading\nImplemented parser.",
		ChangedFiles:      map[string][]string{"acme/widget": {"src/parser.go"}},
	})
	must(err)
	if !saved {
		t.Fatal("expected handoff saved")
	}
	var desc string
	var v2 int64
	must(db.QueryRow(ctx, `SELECT description, body_version FROM issues WHERE id=$1`, issue).Scan(&desc, &v2))
	if v2 != v1+1 || !strings.Contains(desc, "Original spec details.") || !strings.Contains(desc, "HF-1-agent-11111111") ||
		!strings.Contains(desc, "https://github.com/acme/widget/pull/1") || !strings.Contains(desc, "Implemented parser.") {
		t.Fatalf("unexpected description after fallback (v=%d): %q", v2, desc)
	}

	// 2. Second fallback replaces "## Agent handoff" idempotently instead of duplicating it.
	saved, err = s.EnsureHandoffDescription(ctx, session, HandoffInput{
		LimitReason:       "cost",
		LimitMessage:      "cost limit of $5.00",
		BeforeBodyVersion: v2,
		Branches:          []HandoffBranch{{Repository: "acme/widget", Branch: "HF-1-agent-22222222", PullURL: "https://github.com/acme/widget/pull/2", Pushed: true}},
		ChangedFiles:      map[string][]string{"acme/widget": {"src/parser_test.go"}},
	})
	must(err)
	if !saved {
		t.Fatal("expected second handoff saved")
	}
	var v3 int64
	must(db.QueryRow(ctx, `SELECT description, body_version FROM issues WHERE id=$1`, issue).Scan(&desc, &v3))
	if strings.Count(desc, "Agent handoff") != 1 || !strings.Contains(desc, "Original spec details.") ||
		!strings.Contains(desc, "HF-1-agent-22222222") || strings.Contains(desc, "HF-1-agent-11111111") {
		t.Fatalf("expected idempotent replacement, got: %q", desc)
	}

	// 3. When agent already bumped body_version and included all branch names, leave it intact.
	saved, err = s.EnsureHandoffDescription(ctx, session, HandoffInput{
		LimitReason:       "time",
		LimitMessage:      "time limit of 60 minutes",
		BeforeBodyVersion: v2, // v3 > v2 simulates agent update during wrap-up
		Branches:          []HandoffBranch{{Repository: "acme/widget", Branch: "HF-1-agent-22222222", PullURL: "https://github.com/acme/widget/pull/2", Pushed: true}},
	})
	must(err)
	if !saved {
		t.Fatal("expected hasHandoff=true when agent already updated")
	}
	var v4 int64
	must(db.QueryRow(ctx, `SELECT body_version FROM issues WHERE id=$1`, issue).Scan(&v4))
	if v4 != v3 {
		t.Fatalf("body_version changed from %d to %d despite complete agent handoff", v3, v4)
	}

	// 4. When agent updated body_version but forgot a pushed branch, append only the missing branch.
	saved, err = s.EnsureHandoffDescription(ctx, session, HandoffInput{
		LimitReason:       "time",
		LimitMessage:      "time limit of 60 minutes",
		BeforeBodyVersion: v2,
		Branches: []HandoffBranch{
			{Repository: "acme/widget", Branch: "HF-1-agent-22222222", PullURL: "https://github.com/acme/widget/pull/2", Pushed: true},
			{Repository: "acme/api", Branch: "HF-1-agent-missing", PullURL: "https://github.com/acme/api/pull/3", Pushed: true},
		},
	})
	must(err)
	if !saved {
		t.Fatal("expected missing branch appended")
	}
	var v5 int64
	must(db.QueryRow(ctx, `SELECT description, body_version FROM issues WHERE id=$1`, issue).Scan(&desc, &v5))
	if v5 != v3+1 || !strings.Contains(desc, "HF-1-agent-22222222") || !strings.Contains(desc, "HF-1-agent-missing") {
		t.Fatalf("expected missing branch appended without clobbering, got (v=%d): %q", v5, desc)
	}
}
