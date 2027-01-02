package agents

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// Settings is what a session runs with. A delegation stores a copy, so the
// JSON names are a stored format.
type Settings struct {
	Name         string        `json:"name"`
	Tool         api.AgentTool `json:"tool"`
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	KeyName      string        `json:"keyName"`
	Instructions string        `json:"instructions"`
	// ProjectInstructions are the project's, as they were at delegation.
	ProjectInstructions string `json:"projectInstructions,omitempty"`
	// Prompt is what the person asked for in this session only.
	Prompt         string `json:"prompt,omitempty"`
	MaxMinutes     int    `json:"maxMinutes"`
	MaxCostCents   int    `json:"maxCostCents"`
	ProfileVersion int64  `json:"profileVersion"`
	// Endpoint is nil if the workspace has no such provider.
	Endpoint *Endpoint `json:"endpoint,omitempty"`
}

const unfinished = `state IN ('queued','working','needs_reply')`

// Projects hidden from this administrator are counted, never named.
const profileQuery = `SELECT a.id,u.name,u.avatar_color,a.tool,a.provider,a.model,a.key_name,a.instructions,
	a.max_minutes,a.max_cost_cents,a.paused,a.version,a.created_at,a.updated_at,
	(SELECT count(*) FROM agent_sessions s WHERE s.agent_id=a.id AND s.` + unfinished + `),
	coalesce(jsonb_agg(jsonb_build_object('id',p.id,'key',p.key,'name',p.name) ORDER BY p.key)
		FILTER (WHERE p.visibility='workspace' OR mine.user_id IS NOT NULL),'[]'),
	count(p.id) FILTER (WHERE p.visibility<>'workspace' AND mine.user_id IS NULL)
	FROM agent_profiles a JOIN users u ON u.id=a.id
	LEFT JOIN project_access x ON x.workspace_id=a.workspace_id AND x.user_id=a.id
	LEFT JOIN projects p ON p.id=x.project_id
	LEFT JOIN project_access mine ON mine.project_id=p.id AND mine.user_id=$2
	WHERE a.workspace_id=$1 AND a.deleted_at IS NULL AND ($3::uuid IS NULL OR a.id=$3)
	GROUP BY a.id,u.id ORDER BY lower(u.name),a.id`

func loadProfiles(ctx context.Context, tx *change.Tx, id *string) ([]api.AgentProfile, error) {
	rows, err := tx.DB().Query(ctx, profileQuery, tx.Actor.WorkspaceID, tx.Actor.UserID, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.AgentProfile, error) {
		var p api.AgentProfile
		err := row.Scan(&p.Id, &p.Name, &p.AvatarColor, &p.Tool, &p.Provider, &p.Model, &p.KeyName, &p.Instructions,
			&p.MaxMinutes, &p.MaxCostCents, &p.Paused, &p.Version, &p.CreatedAt, &p.UpdatedAt,
			&p.UnfinishedSessions, &p.Projects, &p.RestrictedProjects)
		return p, err
	})
}

func loadProfile(ctx context.Context, tx *change.Tx, id string) (api.AgentProfile, error) {
	list, err := loadProfiles(ctx, tx, &id)
	if err != nil {
		return api.AgentProfile{}, err
	}
	if len(list) == 0 {
		return api.AgentProfile{}, change.NotFound
	}
	return list[0], nil
}

func profileForEdit(ctx context.Context, tx *change.Tx, id string, version int64) (api.AgentProfile, error) {
	if version < 1 {
		return api.AgentProfile{}, change.Invalid("Provide the agent version.")
	}
	p, err := loadProfile(ctx, tx, id)
	if err == nil && p.Version != version {
		err = change.Conflict("version_conflict", "This agent has changed. Refresh and try again.")
	}
	return p, err
}

func (s *Service) directory(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	if err := tx.Check(ctx, "", workspaceAdmin); err != nil {
		return nil, err
	}
	items, err := loadProfiles(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	providers, err := loadProviders(ctx, tx, "")
	return api.AgentDirectory{Items: items, Providers: providers, Available: s.available()}, err
}

var (
	colorPattern    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	providerPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	// It reaches a command line in the machine, so it may not look like a flag.
	modelPattern   = regexp.MustCompile(`^[A-Za-z0-9@~][A-Za-z0-9._:/@~+-]{0,199}$`)
	keyNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
)

func normalize(in *api.AgentInput) error {
	in.Name, in.Provider, in.Model, in.KeyName = strings.TrimSpace(in.Name), strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), strings.TrimSpace(in.KeyName)
	in.Instructions = strings.TrimSpace(in.Instructions)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || strings.ContainsFunc(in.Name, unicode.IsControl):
		return change.Invalid("Enter an agent name of 1–100 characters.")
	case !colorPattern.MatchString(in.AvatarColor):
		return change.Invalid("Choose an avatar color like #465BC9.")
	case !in.Tool.Valid():
		return change.Invalid("Choose Claude Code, Pi or OpenCode.")
	case !providerPattern.MatchString(in.Provider):
		return change.Invalid("Choose an AI provider.")
	case !modelPattern.MatchString(in.Model):
		return change.Invalid("Enter the model name used by the provider.")
	case in.KeyName == "": // Whether that is enough depends on the sandbox.
	case strings.HasPrefix(strings.ToLower(in.KeyName), "sk-"):
		return change.Invalid("Enter the name of the key saved in InstaBox, not the key itself.")
	case !keyNamePattern.MatchString(in.KeyName):
		return change.Invalid(needKeyName)
	}
	switch {
	case utf8.RuneCountInString(in.Instructions) > 10000 || strings.ContainsRune(in.Instructions, 0):
		return change.Invalid("Keep the instructions within 10,000 characters.")
	case in.MaxMinutes < 1 || in.MaxMinutes > 1440:
		return change.Invalid("Choose a time limit of 1–1440 minutes.")
	case in.MaxCostCents < 1 || in.MaxCostCents > 100000:
		return change.Invalid("Choose a cost limit of $0.01–$1,000 a session.")
	case len(in.ProjectIds) > 500:
		return change.Invalid("Choose at most 500 projects.")
	}
	ids := make([]string, len(in.ProjectIds))
	for i, id := range in.ProjectIds {
		if !change.ValidID(id) {
			return change.Invalid("Choose projects you have access to.")
		}
		ids[i] = strings.ToLower(id)
	}
	slices.Sort(ids)
	in.ProjectIds = slices.Compact(ids)
	return nil
}

const needKeyName = "Enter the name of a key saved in InstaBox, such as CALVIN_KEY."

func checkKeyName(ctx context.Context, tx *change.Tx, in api.AgentInput) error {
	if in.KeyName != "" {
		return nil
	}
	provider, err := activeSandbox(ctx, tx)
	if err != nil {
		return err
	}
	if sandbox, _ := SandboxFor(provider); sandbox.OrgSecrets {
		return change.Invalid(needKeyName)
	}
	return nil
}

func checkProvider(ctx context.Context, tx *change.Tx, in api.AgentInput) error {
	endpoint, err := loadEndpoint(ctx, tx, in.Provider, in.Model)
	if err != nil {
		return err
	}
	if problem := (Settings{Tool: in.Tool, Provider: in.Provider, Model: in.Model, Endpoint: endpoint}).providerProblem(); problem != "" {
		return change.Invalid(problem)
	}
	return nil
}

// Two agents with one name would be impossible to tell apart in a picker.
func checkName(ctx context.Context, tx *change.Tx, name, except string) error {
	var taken bool
	err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM agent_profiles a JOIN users u ON u.id=a.id
		WHERE a.workspace_id=$1 AND a.deleted_at IS NULL AND lower(u.name)=lower($2) AND a.id::text<>$3)`, tx.Actor.WorkspaceID, name, except).Scan(&taken)
	if err == nil && taken {
		return change.Conflict("agent_name_taken", "Another agent already has this name.")
	}
	return err
}

// Replace the projects this administrator can see. Administrators do not see
// every private project, so an edit must keep the ones it could not show.
func setProjects(ctx context.Context, tx *change.Tx, agent string, ids []string) error {
	var visible int
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM projects p WHERE p.workspace_id=$1 AND p.id=ANY($3::text[]::uuid[])
		AND (p.visibility='workspace' OR EXISTS(SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))`,
		tx.Actor.WorkspaceID, tx.Actor.UserID, ids).Scan(&visible)
	if err != nil {
		return err
	}
	if visible != len(ids) {
		return change.Invalid("Choose projects you have access to.")
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM project_access x USING projects p WHERE x.workspace_id=$1 AND x.user_id=$3
		AND p.id=x.project_id AND NOT p.id=ANY($4::text[]::uuid[])
		AND (p.visibility='workspace' OR EXISTS(SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))`,
		tx.Actor.WorkspaceID, tx.Actor.UserID, agent, ids); err != nil {
		return err
	}
	if err := releaseAutoPickup(ctx, tx, agent); err != nil {
		return err
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO project_access(workspace_id,project_id,user_id)
		SELECT $1,id,$2 FROM unnest($3::text[]::uuid[]) chosen(id) ON CONFLICT DO NOTHING`, tx.Actor.WorkspaceID, agent, ids)
	return err
}

func (s *Service) create(ctx context.Context, tx *change.Tx, in api.AgentInput, _ string) (any, error) {
	if err := normalize(&in); err != nil {
		return nil, err
	}
	if err := checkName(ctx, tx, in.Name, ""); err != nil {
		return nil, err
	}
	if err := checkProvider(ctx, tx, in); err != nil {
		return nil, err
	}
	if err := checkKeyName(ctx, tx, in); err != nil {
		return nil, err
	}
	// An agent needs the member role to work on issues. Which projects it may
	// touch still depends on its explicit grants.
	var id string
	err := tx.DB().QueryRow(ctx, `INSERT INTO users(kind,name,avatar_color) VALUES ('agent',$1,$2) RETURNING id`, in.Name, in.AvatarColor).Scan(&id)
	if err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `INSERT INTO memberships(workspace_id,user_id,role) VALUES ($1,$2,'member')`, tx.Actor.WorkspaceID, id); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `INSERT INTO agent_profiles(id,workspace_id,tool,provider,model,key_name,instructions,max_minutes,max_cost_cents,created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, tx.Actor.WorkspaceID, in.Tool, in.Provider, in.Model, in.KeyName, in.Instructions,
		in.MaxMinutes, in.MaxCostCents, tx.Actor.UserID); err != nil {
		return nil, err
	}
	if err := setProjects(ctx, tx, id, in.ProjectIds); err != nil {
		return nil, err
	}
	detail := fmt.Sprintf("%s with %s from %s; projects: %d", in.Tool, in.Model, in.Provider, len(in.ProjectIds))
	if err := record(ctx, tx, "agent.created", in.Name, detail); err != nil {
		return nil, err
	}
	return loadProfile(ctx, tx, id)
}

func (s *Service) update(ctx context.Context, tx *change.Tx, input api.UpdateAgentInput, id string) (any, error) {
	in := input.Agent
	if err := normalize(&in); err != nil {
		return nil, err
	}
	before, err := profileForEdit(ctx, tx, id, input.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if err := checkName(ctx, tx, in.Name, id); err != nil {
		return nil, err
	}
	if err := checkProvider(ctx, tx, in); err != nil {
		return nil, err
	}
	if err := checkKeyName(ctx, tx, in); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE users SET name=$2,avatar_color=$3 WHERE id=$1`, id, in.Name, in.AvatarColor); err != nil {
		return nil, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE agent_profiles SET tool=$2,provider=$3,model=$4,key_name=$5,instructions=$6,max_minutes=$7,
		max_cost_cents=$8,version=version+1,updated_at=statement_timestamp() WHERE id=$1`, id, in.Tool, in.Provider, in.Model, in.KeyName,
		in.Instructions, in.MaxMinutes, in.MaxCostCents); err != nil {
		return nil, err
	}
	if err := setProjects(ctx, tx, id, in.ProjectIds); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "agent.updated", in.Name, changedFields(before, in)); err != nil {
		return nil, err
	}
	return loadProfile(ctx, tx, id)
}

// Name the changed settings. Only values that are safe for every
// administrator to read later are included.
func changedFields(before api.AgentProfile, in api.AgentInput) string {
	old := make([]string, len(before.Projects))
	for i, p := range before.Projects {
		old[i] = p.Id
	}
	slices.Sort(old)
	var fields []string
	for _, f := range []struct {
		changed bool
		label   string
	}{
		{before.Name != in.Name, "name"},
		{before.AvatarColor != in.AvatarColor, "avatar"},
		{before.Tool != in.Tool, "tool: " + string(in.Tool)},
		{before.Provider != in.Provider, "provider: " + in.Provider},
		{before.Model != in.Model, "model: " + in.Model},
		{before.KeyName != in.KeyName, "key name"},
		{before.Instructions != in.Instructions, "instructions"},
		{before.MaxMinutes != in.MaxMinutes, fmt.Sprintf("time limit: %d minutes", in.MaxMinutes)},
		{before.MaxCostCents != in.MaxCostCents, fmt.Sprintf("cost limit: %d cents", in.MaxCostCents)},
		{!slices.Equal(old, in.ProjectIds), "projects"},
	} {
		if f.changed {
			fields = append(fields, f.label)
		}
	}
	return strings.Join(fields, ", ")
}

func (s *Service) pause(ctx context.Context, tx *change.Tx, in api.PauseAgentInput, id string) (any, error) {
	before, err := profileForEdit(ctx, tx, id, in.ExpectedVersion)
	if err != nil || before.Paused == in.Paused {
		return before, err
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE agent_profiles SET paused=$2,version=version+1,updated_at=statement_timestamp() WHERE id=$1`, id, in.Paused); err != nil {
		return nil, err
	}
	action, detail := "agent.resumed", "Accepts new work"
	if in.Paused {
		action, detail = "agent.paused", "Accepts no new work"
	}
	if err := record(ctx, tx, action, before.Name, detail); err != nil {
		return nil, err
	}
	return loadProfile(ctx, tx, id)
}

// remove stops the agent's work and takes away its access. The account stays,
// because issue history, audit entries and finished sessions name it.
func (s *Service) remove(ctx context.Context, tx *change.Tx, in api.ExpectedVersion, id string) (any, error) {
	before, err := profileForEdit(ctx, tx, id, in.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	// Project writes advance their own revision. This one spans projects.
	if _, err := tx.DB().Exec(ctx, `UPDATE projects SET revision=revision+1 WHERE workspace_id=$1
		AND id IN (SELECT project_id FROM agent_sessions WHERE agent_id=$2 AND `+unfinished+`)`, tx.Actor.WorkspaceID, id); err != nil {
		return nil, err
	}
	queued, err := stopWhereWithOptions(ctx, tx, `s.agent_id=$4 AND s.origin='auto' AND s.state='queued' AND s.started_at IS NULL`,
		before.Name+" was removed from the workspace.", id, true)
	if err != nil {
		return nil, err
	}
	stopped, err := stopWhere(ctx, tx, `s.agent_id=$4`, before.Name+" was removed from the workspace.", id)
	if err != nil {
		return nil, err
	}
	stopped += queued
	for _, sql := range []string{
		`UPDATE agent_profiles SET deleted_at=statement_timestamp(),updated_at=statement_timestamp(),version=version+1 WHERE workspace_id=$1 AND id=$2`,
		`UPDATE memberships SET active=false,version=version+1,auth_version=auth_version+1 WHERE workspace_id=$1 AND user_id=$2`,
		`DELETE FROM project_access WHERE workspace_id=$1 AND user_id=$2`,
	} {
		if _, err := tx.DB().Exec(ctx, sql, tx.Actor.WorkspaceID, id); err != nil {
			return nil, err
		}
	}
	if err := releaseAutoPickup(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "agent.deleted", before.Name, fmt.Sprintf("Sessions stopped: %d", stopped)); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: 1}, nil
}

// test asks the runner whether it could start this agent. It opens no session
// and spends nothing. The network call comes before the transaction, which holds
// the workspace lock.
func (s *Service) test(w http.ResponseWriter, r *http.Request) {
	var asked Connection
	var problem string
	value, err := change.ReadValue(r.Context(), s.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", workspaceAdmin); err != nil {
			return nil, err
		}
		return loadConnection(ctx, tx)
	})
	// Any error comes up again below, where it is answered.
	if err == nil && s.options.Runner == RunnerAuto {
		asked = value.(Connection)
		if sandbox, _ := SandboxFor(asked.Provider); !sandbox.OrgSecrets {
			problem = s.ping(r.Context(), asked)
		}
	}
	writeAdmin(w, r, s, http.StatusOK, func(ctx context.Context, tx *change.Tx, in api.ExpectedVersion, id string) (any, error) {
		p, err := profileForEdit(ctx, tx, id, in.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		var out api.AgentTestResult
		switch s.options.Runner {
		case RunnerAuto:
			out, err = sandboxTest(ctx, tx, p, asked, problem)
		case RunnerFake:
			out, err = fakeTest(ctx, tx, p)
		default:
			err = unavailable()
		}
		if err != nil {
			return nil, err
		}
		detail := "Passed"
		if !out.Ok {
			detail = "Failed"
		}
		return out, record(ctx, tx, "agent.tested", p.Name, detail)
	})
}
