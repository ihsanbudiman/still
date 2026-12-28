package github

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

var routeRuleOrder = []api.GithubRuleEvent{
	api.GithubBranchCreated,
	api.GithubPullOpened,
	api.GithubPullMerged,
	api.GithubPullClosed,
}

func routeProjectGithubView(ctx context.Context, tx *change.Tx, d routeDeps) (api.ProjectGithub, error) {
	out := api.ProjectGithub{
		Repositories: []api.ProjectGithubRepository{},
		Rules:        []api.GithubRule{},
		Columns:      []api.Column{},
		Version:      1,
	}
	if err := tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_connections
		WHERE workspace_id=$1 AND app_id IS NOT NULL)`, tx.Actor.WorkspaceID).Scan(&out.Connected); err != nil {
		return api.ProjectGithub{}, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT r.id, r.full_name, r.url, pr.base_branch, r.available, r.synced_at, r.error_code
		FROM github_project_repositories pr
		JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
		WHERE pr.workspace_id=$1 AND pr.project_id=$2
		ORDER BY lower(r.full_name), r.id`, tx.Actor.WorkspaceID, tx.ProjectID)
	if err != nil {
		return api.ProjectGithub{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item api.ProjectGithubRepository
		var code string
		if err := rows.Scan(&item.Id, &item.FullName, &item.Url, &item.BaseBranch, &item.Available, &item.SyncedAt, &code); err != nil {
			return api.ProjectGithub{}, err
		}
		if code != "" {
			message := Message(code)
			item.Error = &message
		}
		out.Repositories = append(out.Repositories, item)
	}
	if err := rows.Err(); err != nil {
		return api.ProjectGithub{}, err
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return api.ProjectGithub{}, err
	}
	out.Columns = routeColumns(columns)
	if err := tx.DB().QueryRow(ctx, `SELECT version FROM github_rule_settings WHERE project_id=$1`,
		tx.ProjectID).Scan(&out.Version); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return api.ProjectGithub{}, err
	}
	type savedRule struct {
		columnID string
		enabled  bool
	}
	saved := map[api.GithubRuleEvent]savedRule{}
	ruleRows, err := tx.DB().Query(ctx, `SELECT event, column_id, enabled FROM github_rules WHERE project_id=$1`,
		tx.ProjectID)
	if err != nil {
		return api.ProjectGithub{}, err
	}
	defer ruleRows.Close()
	for ruleRows.Next() {
		var event api.GithubRuleEvent
		var columnID string
		var enabled bool
		if err := ruleRows.Scan(&event, &columnID, &enabled); err != nil {
			return api.ProjectGithub{}, err
		}
		saved[event] = savedRule{columnID: columnID, enabled: enabled}
	}
	if err := ruleRows.Err(); err != nil {
		return api.ProjectGithub{}, err
	}
	for _, event := range routeRuleOrder {
		rule := api.GithubRule{Event: event}
		if current, ok := saved[event]; ok {
			columnID := current.columnID
			rule.ColumnId = &columnID
			rule.Enabled = current.enabled
		}
		out.Rules = append(out.Rules, rule)
	}
	return out, nil
}

func routeColumns(columns []store.Column) []api.Column {
	out := make([]api.Column, len(columns))
	for i, c := range columns {
		out[i] = api.Column{
			Id: c.ID, Name: c.Name, Category: api.ColumnCategory(c.Category),
			Color: c.Color, Position: int(c.Position),
		}
		if c.WipLimit.Valid {
			limit := int(c.WipLimit.Int32)
			out[i].WipLimit = &limit
		}
	}
	return out
}

func routeProjectGithubGet(d routeDeps) http.HandlerFunc {
	return auth.Require(d.pool, func(w http.ResponseWriter, r *http.Request) {
		change.Read(w, r, d.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			id, err := projects.ResolveByKey(r.PathValue("key"))(ctx, tx)
			if err != nil {
				return nil, err
			}
			if err := tx.Check(ctx, id, "project.manage"); err != nil {
				return nil, err
			}
			tx.ProjectID = id
			return routeProjectGithubView(ctx, tx, d)
		})
	})
}

func routeProjectRulesSave(d routeDeps) http.HandlerFunc {
	return auth.Require(d.pool, func(w http.ResponseWriter, r *http.Request) {
		var in api.SaveGithubRulesInput
		change.Write(w, r, d.pool, change.Mutation{
			Input: &in, Permission: "project.manage", Status: http.StatusOK,
			Nullable: []string{"rules.columnId"},
			Resolve:  projects.ResolveByKey(r.PathValue("key")),
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				return routeSaveRules(ctx, tx, d, in)
			},
		})
	})
}

func routeSaveRules(ctx context.Context, tx *change.Tx, d routeDeps, in api.SaveGithubRulesInput) (any, error) {
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the GitHub rules version.")
	}
	if len(in.Rules) != len(routeRuleOrder) {
		return nil, change.Invalid("Provide each GitHub rule event exactly once.")
	}
	byEvent := make(map[api.GithubRuleEvent]api.GithubRule, len(routeRuleOrder))
	for _, rule := range in.Rules {
		if !rule.Event.Valid() {
			return nil, change.Invalid("Choose a valid GitHub rule event.")
		}
		if _, duplicate := byEvent[rule.Event]; duplicate {
			return nil, change.Invalid("Provide each GitHub rule event exactly once.")
		}
		byEvent[rule.Event] = rule
	}
	if len(byEvent) != len(routeRuleOrder) {
		return nil, change.Invalid("Provide each GitHub rule event exactly once.")
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	columnIDs := make(map[string]bool, len(columns))
	for _, c := range columns {
		columnIDs[strings.ToLower(c.ID)] = true
	}
	type checkedRule struct {
		event    api.GithubRuleEvent
		columnID *string
		enabled  bool
	}
	checked := make([]checkedRule, 0, len(routeRuleOrder))
	for _, event := range routeRuleOrder {
		rule := byEvent[event]
		var columnID *string
		if rule.ColumnId != nil {
			id := strings.ToLower(strings.TrimSpace(*rule.ColumnId))
			if !change.ValidID(id) || !columnIDs[id] {
				return nil, change.Invalid("Choose a column from this project.")
			}
			columnID = &id
		} else if rule.Enabled {
			return nil, change.Invalid("Choose a column for an enabled GitHub rule.")
		}
		checked = append(checked, checkedRule{event: event, columnID: columnID, enabled: rule.Enabled})
	}
	var version int64
	exists := true
	err = tx.DB().QueryRow(ctx, `SELECT version FROM github_rule_settings WHERE project_id=$1`,
		tx.ProjectID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		exists = false
		version = 1
	} else if err != nil {
		return nil, err
	}
	if version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "The GitHub rules have changed. Refresh and try again.")
	}
	before, err := routeProjectGithubView(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	if !exists {
		if _, err := tx.DB().Exec(ctx, `INSERT INTO github_rule_settings(project_id, workspace_id, updated_by, version, updated_at)
			VALUES($1,$2,$3,2,statement_timestamp())`,
			tx.ProjectID, tx.Actor.WorkspaceID, tx.Actor.UserID); err != nil {
			return nil, err
		}
	} else {
		tag, err := tx.DB().Exec(ctx, `UPDATE github_rule_settings SET updated_by=$2,
			version=version+1, updated_at=statement_timestamp()
			WHERE project_id=$1 AND version=$3`, tx.ProjectID, tx.Actor.UserID, in.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, change.Conflict("version_conflict", "The GitHub rules have changed. Refresh and try again.")
		}
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM github_rules WHERE project_id=$1`, tx.ProjectID); err != nil {
		return nil, err
	}
	for _, rule := range checked {
		if rule.columnID == nil {
			continue
		}
		if _, err := tx.DB().Exec(ctx, `INSERT INTO github_rules(project_id, event, column_id, enabled)
			VALUES($1,$2,$3,$4)`, tx.ProjectID, rule.event, *rule.columnID, rule.enabled); err != nil {
			return nil, err
		}
	}
	saved, err := routeProjectGithubView(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, c := range saved.Columns {
		names[strings.ToLower(c.Id)] = c.Name
	}
	parts := []string{}
	for _, rule := range saved.Rules {
		if rule.Enabled && rule.ColumnId != nil {
			parts = append(parts, string(rule.Event)+" → "+names[strings.ToLower(*rule.ColumnId)])
		}
	}
	detail := "All GitHub rules are off"
	if len(parts) > 0 {
		detail = routeClip("Active rules: "+strings.Join(parts, ", "), 500)
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO audit_log(workspace_id,project_id,actor_id,source,category,action,subject,detail,before_state,after_state)
		VALUES($1,$2,$3,$4,'project','github.rules.saved','GitHub rules',$5,$6,$7)`,
		tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID, change.Source(ctx, "api"), detail,
		map[string]any{"rules": before.Rules}, map[string]any{"rules": saved.Rules})
	return saved, err
}
