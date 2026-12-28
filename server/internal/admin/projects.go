package admin

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

func listProjects(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	if err := tx.Check(ctx, "", "project.read"); err != nil {
		return nil, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT p.id,p.key,p.name,p.color,p.visibility,p.revision,b.id,u.id,u.name,
		(SELECT count(*) FROM issues i WHERE i.project_id=p.id AND i.deleted_at IS NULL)
		FROM projects p JOIN users u ON u.id=p.lead_id JOIN boards b ON b.project_id=p.id AND b.is_default
		WHERE p.workspace_id=$1 AND (p.visibility='workspace' OR EXISTS (
			SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))
		ORDER BY p.name,p.key`, tx.Actor.WorkspaceID, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.AdminProjects{Items: []api.AdminProject{}}
	for rows.Next() {
		var item api.AdminProject
		p := &item.Project
		if err := rows.Scan(&p.Id, &p.Key, &p.Name, &p.Color, &p.Visibility, &p.Revision, &p.DefaultBoardId, &p.Lead.Id, &p.Lead.Name, &item.IssueCount); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

func projectSettings(ctx context.Context, tx *change.Tx, _ *http.Request) (any, error) {
	p, err := projects.Get(ctx, tx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT u.id,u.name,m.role,a.user_id IS NOT NULL
		FROM memberships m JOIN users u ON u.id=m.user_id
		LEFT JOIN project_access a ON a.project_id=$2 AND a.user_id=m.user_id
		WHERE m.workspace_id=$1 AND m.active AND u.kind='person' ORDER BY u.name,u.id`, tx.Actor.WorkspaceID, p.Id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.ProjectSettings{Project: p, People: []api.ProjectGrant{}}
	for rows.Next() {
		var grant api.ProjectGrant
		if err := rows.Scan(&grant.Person.Id, &grant.Person.Name, &grant.Role, &grant.Granted); err != nil {
			return nil, err
		}
		out.People = append(out.People, grant)
	}
	return out, rows.Err()
}

func currentProject(ctx context.Context, tx *change.Tx, revision int64) (api.Project, error) {
	if revision < 1 {
		return api.Project{}, change.Invalid("Provide the project revision.")
	}
	p, err := projects.Get(ctx, tx, tx.ProjectID)
	if err == nil && p.Revision != revision {
		return p, change.Conflict("revision_conflict", "This project has changed. Refresh before editing it again.")
	}
	return p, err
}

func grant(ctx context.Context, tx *change.Tx, userID string) error {
	return tx.Q.GrantProject(ctx, store.GrantProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ProjectID: tx.ProjectID, UserID: userID})
}

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func updateProject(ctx context.Context, tx *change.Tx, in api.ProjectSettingsInput, _ string) (any, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !validName(in.Name) || !colorPattern.MatchString(in.Color) {
		return nil, change.Invalid("Enter a project name of 1–100 characters and a color like #465BC9.")
	}
	if !in.Visibility.Valid() || !change.ValidID(in.LeadId) {
		return nil, change.Invalid("Choose an active lead and project visibility.")
	}
	p, err := currentProject(ctx, tx, in.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	// Validate against the existing ACL: assignment is not a way to obtain
	// private access, even if the same edit changes visibility.
	leads, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: p.Id, UserID: &in.LeadId})
	if err != nil {
		return nil, err
	}
	if len(leads) == 0 {
		return nil, change.Conflict("lead_access", "Choose an active lead with project access.")
	}
	if p.Visibility == api.Workspace && in.Visibility == api.Private {
		for _, id := range []string{tx.Actor.UserID, in.LeadId} {
			if err := grant(ctx, tx, id); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.DB().Exec(ctx, `UPDATE projects SET name=$2,color=$3,lead_id=$4,visibility=$5 WHERE id=$1`, p.Id, in.Name, in.Color, in.LeadId, in.Visibility); err != nil {
		return nil, err
	}
	var fields []string
	if p.Name != in.Name {
		fields = append(fields, "name")
	}
	if p.Color != in.Color {
		fields = append(fields, "color")
	}
	if !strings.EqualFold(p.Lead.Id, in.LeadId) {
		fields = append(fields, "lead")
	}
	if p.Visibility != in.Visibility {
		fields = append(fields, "visibility: "+string(in.Visibility))
	}
	if err := record(ctx, tx, "project", "project.updated", p.Key, strings.Join(fields, ", ")); err != nil {
		return nil, err
	}
	updated, err := projects.Get(ctx, tx, p.Id)
	// change.Write advances the row once after Apply, before saving this receipt.
	updated.Revision++
	return updated, err
}

func setGrant(ctx context.Context, tx *change.Tx, in api.ProjectAccessInput, _ string) (any, error) {
	if !change.ValidID(in.UserId) {
		return nil, change.Invalid("Choose an active member.")
	}
	p, err := currentProject(ctx, tx, in.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	var id, email string
	err = tx.DB().QueryRow(ctx, `SELECT m.user_id,u.email FROM memberships m JOIN users u ON u.id=m.user_id
		WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active AND u.kind='person'`, tx.Actor.WorkspaceID, in.UserId).Scan(&id, &email)
	if err != nil {
		return nil, err
	}
	action := "project.granted"
	if in.Granted {
		err = grant(ctx, tx, id)
	} else {
		// The acting administrator always retains private access, so this
		// operation cannot remove the last private administrator.
		if p.Visibility == api.Private && (id == tx.Actor.UserID || id == p.Lead.Id) {
			return nil, change.Conflict("required_access", "A private project must retain your access and its lead's access.")
		}
		action = "project.revoked"
		_, err = tx.DB().Exec(ctx, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, p.Id, id)
	}
	if err != nil {
		return nil, err
	}
	if err := record(ctx, tx, "project", action, email, "Explicit project access"); err != nil {
		return nil, err
	}
	return api.BatchResult{AffectedCount: 1}, nil
}
