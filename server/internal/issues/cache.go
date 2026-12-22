package issues

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

// Deliberately not IssueOptions: neither the project directory nor any
// membership-dependent or personal fields belong in the shared cache.
type projectConfig struct {
	Workspace string        `json:"workspace"`
	Project   string        `json:"project"`
	Revision  int64         `json:"revision"`
	Columns   []api.Column  `json:"columns"`
	Sprints   []api.Sprint  `json:"sprints"`
	Labels    []api.Label   `json:"labels"`
	Releases  []api.Release `json:"releases"`
}

// The caller has authorized p in this read-only repeatable-read snapshot.
func (h handler) configuration(ctx context.Context, tx *change.Tx, p api.Project) (projectConfig, error) {
	out := projectConfig{Workspace: tx.Actor.WorkspaceID, Project: p.Id, Revision: p.Revision}
	var key string
	if h.cache != nil {
		key = fmt.Sprintf("still:v1:w:%s:p:%s:r:%d:config", out.Workspace, p.Id, p.Revision)
		var hit projectConfig
		if h.cache.Get(ctx, key, &hit) && hit.Workspace == out.Workspace && hit.Project == p.Id && hit.Revision == p.Revision &&
			len(hit.Columns) > 0 && hit.Sprints != nil && hit.Labels != nil && hit.Releases != nil {
			return hit, nil
		}
	}

	cols, err := tx.Q.Columns(ctx, p.Id)
	if err != nil {
		return out, err
	}
	out.Columns = make([]api.Column, len(cols))
	for j, c := range cols {
		out.Columns[j] = boardColumn(c)
	}
	out.Sprints, err = sprintDirectory(ctx, tx, p.Id)
	if err != nil {
		return out, err
	}
	rows, err := tx.DB().Query(ctx, "SELECT id,name,color FROM labels WHERE project_id=$1 ORDER BY lower(name),id", p.Id)
	if err != nil {
		return out, err
	}
	out.Labels, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Label, error) {
		var item api.Label
		err := row.Scan(&item.Id, &item.Name, &item.Color)
		return item, err
	})
	if err != nil {
		return out, err
	}
	rows, err = tx.DB().Query(ctx, "SELECT id,name FROM releases WHERE project_id=$1 ORDER BY lower(name),id", p.Id)
	if err != nil {
		return out, err
	}
	out.Releases, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Release, error) {
		var item api.Release
		err := row.Scan(&item.Id, &item.Name)
		return item, err
	})
	if err == nil && h.cache != nil {
		h.cache.Set(ctx, key, out)
	}
	return out, err
}
