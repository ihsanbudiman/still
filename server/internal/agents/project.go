package agents

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
)

const (
	projectInstructionsLimit = 10000
	repositoryNotesLimit     = 500
)

var (
	unsafeDirRune = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	// Only dots, or Git's own folder, would not be a folder for a repository.
	reservedDir = regexp.MustCompile(`(?i)^(\.*|\.git)$`)
)

func dirSegment(name string) string {
	name = strings.TrimLeft(unsafeDirRune.ReplaceAllString(name, "-"), "-")
	if reservedDir.MatchString(name) {
		return "repository"
	}
	return name
}

// DirNames gives each repository its folder in an agent's workspace. The names
// are "owner/name", in the order of github.Service.LinkedRepositories. A single
// repository is the workspace itself. Otherwise the folder is the short name,
// with the owner only where two short names are the same. Every result is one
// safe path segment, and no two differ only in case.
func DirNames(fullNames []string) []string {
	if len(fullNames) == 1 {
		return []string{"."}
	}
	short, long := make([]string, len(fullNames)), make([]string, len(fullNames))
	count := map[string]int{}
	for i, full := range fullNames {
		owner, name, ok := strings.Cut(full, "/")
		if !ok {
			owner, name = "", full
		}
		short[i], long[i] = dirSegment(name), dirSegment(owner+"--"+name)
		count[strings.ToLower(short[i])]++
	}
	out, taken := make([]string, len(fullNames)), map[string]bool{}
	take := func(i int, base string) {
		name := base
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		taken[strings.ToLower(name)], out[i] = true, name
	}
	// Unique short names come first, so that no other repository can take one.
	for i, name := range short {
		if count[strings.ToLower(name)] == 1 {
			take(i, name)
		}
	}
	for i := range out {
		if out[i] == "" {
			take(i, long[i])
		}
	}
	return out
}

func registerProject(mux *http.ServeMux, s *Service) {
	const path = "/api/v1/projects/{key}/agents"
	mux.HandleFunc("GET "+path, auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, s.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := authorizeRead(ctx, tx, projects.ResolveByKey(r.PathValue("key"))); err != nil {
				return nil, err
			}
			return s.loadProjectAgents(ctx, tx)
		})
	}))
	mux.HandleFunc("PUT "+path, auth.RequireBrowser(s.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.UpdateProjectAgentsInput
		change.Write(w, r, s.pool, change.Mutation{
			Input: &in, Permission: issueWrite, Status: http.StatusOK, Resolve: projects.ResolveByKey(r.PathValue("key")),
			Nullable: []string{
				"autoPickup.agentId",
				"autoPickup.columnId",
				"autoPickup.inProgressColumnId",
				"autoPickup.reviewColumnId",
				"autoPickup.doneColumnId",
				"autoPickup.reviewerAgentId",
			},
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) { return s.updateProjectAgents(ctx, tx, in) },
		})
	}))
}

// loadProjectAgents is for everyone in the project. The administrators' own
// instructions, limits and keys are in the agent profiles and never part of it.
func (s *Service) loadProjectAgents(ctx context.Context, tx *change.Tx) (api.ProjectAgentSettings, error) {
	out := api.ProjectAgentSettings{Available: s.available()}
	err := tx.DB().QueryRow(ctx, `SELECT agent_instructions,agent_instructions_version,
		EXISTS(SELECT FROM github_connections WHERE workspace_id=$1 AND app_id IS NOT NULL) FROM projects WHERE workspace_id=$1 AND id=$2`,
		tx.Actor.WorkspaceID, tx.ProjectID).Scan(&out.Instructions, &out.Version, &out.GithubConnected)
	if err != nil {
		return out, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT r.id,r.full_name,pr.base_branch,pr.agent_notes,r.available FROM github_project_repositories pr
		JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
		WHERE pr.workspace_id=$1 AND pr.project_id=$2 ORDER BY lower(r.full_name),r.id`, tx.Actor.WorkspaceID, tx.ProjectID)
	if err != nil {
		return out, err
	}
	out.Repositories, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.ProjectAgentRepository, error) {
		var r api.ProjectAgentRepository
		return r, row.Scan(&r.Id, &r.FullName, &r.BaseBranch, &r.Notes, &r.Available)
	})
	if err != nil {
		return out, err
	}
	// Agents only get what GitHub offers now, so only that has a folder.
	var names []string
	for _, r := range out.Repositories {
		if r.Available {
			names = append(names, r.FullName)
		}
	}
	dirs := DirNames(names)
	for i := range out.Repositories {
		if out.Repositories[i].Available {
			out.Repositories[i].DirName, dirs = dirs[0], dirs[1:]
		}
	}
	if out.Agents, err = ForProject(ctx, tx, tx.ProjectID); err != nil {
		return out, err
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return out, err
	}
	out.Columns = make([]api.Column, len(columns))
	for i, c := range columns {
		out.Columns[i] = api.Column{Id: c.ID, Name: c.Name, Category: api.ColumnCategory(c.Category), Color: c.Color, Position: int(c.Position)}
		if c.WipLimit.Valid {
			limit := int(c.WipLimit.Int32)
			out.Columns[i].WipLimit = &limit
		}
	}
	out.AutoPickup, err = loadAutoPickup(ctx, tx)
	return out, err
}

func (s *Service) updateProjectAgents(ctx context.Context, tx *change.Tx, in api.UpdateProjectAgentsInput) (any, error) {
	instructions := strings.TrimSpace(in.Instructions)
	switch {
	case in.ExpectedVersion < 1:
		return nil, change.Invalid("Provide the version of the agent instructions.")
	case utf8.RuneCountInString(instructions) > projectInstructionsLimit || strings.ContainsRune(instructions, 0):
		return nil, change.Invalid("Keep the project instructions within 10,000 characters.")
	case in.Repositories == nil || len(in.Repositories) > 500:
		return nil, change.Invalid("Provide the descriptions of at most 500 repositories.")
	}
	notes := map[string]string{}
	for _, r := range in.Repositories {
		id := strings.ToLower(r.Id)
		if _, twice := notes[id]; twice || !change.ValidID(id) {
			return nil, change.Invalid("List each linked repository at most once.")
		}
		// One line, so that it cannot look like another part of the prompt.
		text := strings.Join(strings.Fields(r.Notes), " ")
		if utf8.RuneCountInString(text) > repositoryNotesLimit || strings.ContainsRune(text, 0) {
			return nil, change.Invalid("Keep each repository description within 500 characters.")
		}
		notes[id] = text
	}
	before, err := s.loadProjectAgents(ctx, tx)
	if err != nil {
		return nil, err
	}
	if before.Version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "These instructions have changed. Refresh and try again.")
	}
	described := 0
	for _, r := range before.Repositories {
		text, given := notes[r.Id]
		delete(notes, r.Id)
		if !given || text == r.Notes {
			continue
		}
		described++
		if _, err := tx.DB().Exec(ctx, `UPDATE github_project_repositories SET agent_notes=$4,updated_at=statement_timestamp()
			WHERE workspace_id=$1 AND project_id=$2 AND repository_id=$3`, tx.Actor.WorkspaceID, tx.ProjectID, r.Id, text); err != nil {
			return nil, err
		}
	}
	if len(notes) > 0 {
		return nil, change.Conflict("repositories_changed", "The linked repositories have changed. Refresh and try again.")
	}
	pickup := ""
	if in.AutoPickup != nil {
		if pickup, err = saveAutoPickup(ctx, tx, *in.AutoPickup, before); err != nil {
			return nil, err
		}
	}
	// The version covers everything on this page, so it moves with each save.
	if _, err := tx.DB().Exec(ctx, `UPDATE projects SET agent_instructions=$2,agent_instructions_version=agent_instructions_version+1 WHERE id=$1`,
		tx.ProjectID, instructions); err != nil {
		return nil, err
	}
	// The audit log says that they changed, not what they say.
	var parts []string
	if instructions != before.Instructions {
		parts = append(parts, fmt.Sprintf("Project instructions: %d characters", utf8.RuneCountInString(instructions)))
	}
	if described > 0 {
		parts = append(parts, fmt.Sprintf("Repository descriptions changed: %d", described))
	}
	if pickup != "" {
		parts = append(parts, pickup)
	}
	if len(parts) == 0 {
		parts = []string{"Saved without changes"}
	}
	if err := record(ctx, tx, "project.agents.updated", "Agent instructions", strings.Join(parts, ". ")); err != nil {
		return nil, err
	}
	return s.loadProjectAgents(ctx, tx)
}
