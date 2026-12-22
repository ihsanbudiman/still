package httpserver

import (
	"strings"
	"time"

	"github.com/pquerna/otp/totp"

	"still/internal/api"
)

func (m *permissionMatrix) identity() {
	for _, id := range []string{"getHealth", "getReadiness", "getVersion"} {
		m.run(id, "", nil, nil)
	}
	// These public routes require a challenge or handoff instead of a session.
	// Well-formed but unissued tokens must not yield credentials.
	token, code, password := strings.Repeat("A", 43), "123456", matrixPassword
	for id, input := range map[string]any{
		"completeChallenge": api.CompleteChallengeInput{Challenge: &token, Code: &code},
		"acceptInvitation":  api.AcceptInvitationInput{Token: &token, Name: "Applicant", Password: &password},
		"resetPassword":     api.ResetPasswordInput{Token: &token, Password: &password},
	} {
		if permissionRoutes[id].scope != publicRoute {
			m.t.Fatalf("unexpected scope for %s", id)
		}
		m.send("", id, "", input, 400, nil)
		m.seen[id] = true
	}
	m.run("requestAccountAccess", "", api.AccountRequestInput{Email: "peer@example.test", Kind: "reset"}, nil)
	m.run("login", "", api.LoginInput{Email: m.role + "@example.test", Password: &password}, nil)
	var me api.Me
	m.run("getMe", "", nil, &me)
	if me.User.Name != m.role || string(me.Role) != m.role || me.Workspace.Name != "Home" {
		m.t.Fatal("incorrect session identity or role")
	}
}

func (m *permissionMatrix) administration() {
	m.run("getWorkspaceSettings", "", nil, nil)
	m.run("updateWorkspaceSettings", "", api.UpdateWorkspaceInput{Name: "Updated", Timezone: "UTC", WeekStart: "sunday", ExpectedVersion: 1}, nil)
	m.run("setSignInPolicy", "", api.SignInPolicyInput{PasswordEnabled: true, JoinDomain: "example.test", ExpectedVersion: 2}, nil)
	m.run("getRoleMatrix", "", nil, nil)
	m.run("listMembers", "", nil, nil)
	m.run("getPeople", "", nil, nil)
	requestID := m.value(`SELECT id FROM account_requests WHERE email='peer@example.test'`)
	m.run("dismissAccessRequest", requestID, struct{}{}, nil)
	m.run("updateMember", m.user("peer"), api.UpdateMemberInput{Active: true, Role: "member", ExpectedVersion: 1}, nil)
	var invitation api.DirectoryEntry
	m.run("issueHandoff", "", api.HandoffInput{Kind: "invite", Email: "new@example.test", Role: "viewer", TokenDigest: strings.Repeat("ab", 32)}, &invitation)
	m.run("revokeHandoff", invitation.Id, struct{}{}, nil)
	m.run("getOperations", "", nil, nil)

	var other api.WorkspaceSettings
	m.send("outside", "getWorkspaceSettings", "", nil, 200, &other)
	if other.Name != "Elsewhere" || other.JoinDomain != "" || other.Version != 1 {
		m.t.Fatal("workspace or sign-in changes crossed workspaces")
	}
	var people api.PeoplePage
	var members []api.Person
	m.send("outside", "getPeople", "", nil, 200, &people)
	m.send("outside", "listMembers", "", nil, 200, &members)
	if people.Total != 1 || len(members) != 1 || members[0].Name != "outside" {
		m.t.Fatal("directory crossed workspaces")
	}
}

func (m *permissionMatrix) project() api.Board {
	// The viewer is the lead, not an administrator. The second admin has no
	// grant. Grant member access before testing the project settings routes.
	lead := m.user("viewer")
	var p api.Project
	m.run("createProject", "", api.CreateProjectInput{Key: "PX", Name: "Private", LeadId: lead, Visibility: api.Private}, &p)
	m.exec(`INSERT INTO project_access(workspace_id,project_id,user_id) SELECT workspace_id,id,$1 FROM projects WHERE id=$2`, m.user("member"), p.Id)
	m.run("getProjectSettings", "", nil, nil)
	m.run("updateProjectSettings", "", api.ProjectSettingsInput{Name: "Changed", Color: "#123456", Visibility: api.Private, LeadId: lead, ExpectedRevision: p.Revision}, &p)
	m.run("setProjectGrant", "", api.ProjectAccessInput{UserId: m.user("peer"), Granted: true, ExpectedRevision: p.Revision}, nil)
	var projects []api.Project
	var managed api.AdminProjects
	var audit api.AuditPage
	m.run("listProjects", "", nil, &projects)
	m.run("getAdminProjects", "", nil, &managed)
	m.run("getAuditLog", "", nil, &audit)
	if len(projects) != 1 || len(managed.Items) != 1 || !hasProjectEvent(audit) {
		m.t.Fatal("visible project missing from list or audit")
	}
	for _, actor := range []string{"hidden", "outside"} {
		m.send(actor, "listProjects", "", nil, 200, &projects)
		m.send(actor, "getAdminProjects", "", nil, 200, &managed)
		m.send(actor, "getAuditLog", "", nil, 200, &audit)
		if len(projects) != 0 || len(managed.Items) != 0 || hasProjectEvent(audit) || (actor == "outside" && len(audit.Items) != 0) {
			m.t.Fatalf("project or audit disclosed to %s", actor)
		}
	}
	var board api.Board
	m.run("getProject", "", nil, &p)
	m.run("getBoard", p.DefaultBoardId, nil, &board)
	if len(board.Columns) != 4 {
		m.t.Fatal("missing initial columns")
	}
	return board
}

func hasProjectEvent(page api.AuditPage) bool {
	for _, event := range page.Items {
		if event.ProjectKey != nil {
			return true
		}
	}
	return false
}

func (m *permissionMatrix) account() {
	var state api.AccountSecurity
	m.run("getAccountSecurity", "", nil, &state)
	if state.Email != m.role+"@example.test" || !state.Available || state.Enabled {
		m.t.Fatal("wrong account security state")
	}
	password, next := matrixPassword, "changed-synthetic-password"
	var setup api.TotpSetup
	m.run("beginTotpSetup", "", api.PasswordProof{Password: &password}, &setup)
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		m.t.Fatal("cannot generate synthetic factor proof")
	}
	var kit api.RecoveryKit
	for _, id := range []string{"confirmTotp", "refreshRecoveryCodes"} {
		kit = api.RecoveryKit{}
		m.run(id, "", api.FactorProof{Password: &password, Code: &code}, &kit)
		if len(kit.RecoveryCodes) != 10 {
			m.t.Fatalf("%s: incomplete recovery kit", id)
		}
		code = kit.RecoveryCodes[0]
	}
	m.run("disableTotp", "", api.FactorProof{Password: &password, Code: &code}, nil)
	m.run("changePassword", "", api.ChangePasswordInput{CurrentPassword: &password, Password: &next}, nil)
	old := m.session
	m.run("logout", "", nil, nil)
	m.session = old
	m.send(m.role, "getMe", "", nil, 401, nil)
}
