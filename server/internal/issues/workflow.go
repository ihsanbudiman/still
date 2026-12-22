package issues

import (
	"context"
	"net/http"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

func (h handler) columnImpact(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := projects.ResolveByKey(r.PathValue("key"))(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "board.manage"); err != nil {
			return nil, err
		}
		id := strings.ToLower(r.PathValue("id"))
		if !change.ValidID(id) {
			return nil, change.NotFound
		}
		counts, err := tx.Q.ColumnImpact(ctx, store.ColumnImpactParams{ProjectID: project, ID: id})
		return api.ColumnImpact{ColumnId: id, WorkflowVersion: counts.WorkflowVersion, ProjectRevision: counts.Revision,
			LiveCount: int(counts.LiveCount), DeletedCount: int(counts.DeletedCount)}, err
	})
}

type workflow struct {
	columns  []store.Column
	version  int64
	revision int64
}

// The shared project lock is already held. Multiple board configurations
// can be edited independently, but every column edit shares this version.
func loadWorkflow(ctx context.Context, tx *change.Tx, expected int64) (workflow, error) {
	if expected < 1 {
		return workflow{}, change.Invalid("Provide a workflow version.")
	}
	versions, err := tx.Q.WorkflowVersions(ctx, tx.ProjectID)
	if err != nil {
		return workflow{}, err
	}
	if versions.WorkflowVersion != expected {
		return workflow{}, change.Conflict("workflow_changed", "The workflow changed. Refresh and try again.")
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	return workflow{columns, versions.WorkflowVersion, versions.Revision}, err
}

func (f workflow) index(id string) (int, error) {
	for j, c := range f.columns {
		if strings.EqualFold(c.ID, id) {
			return j, nil
		}
	}
	return -1, change.NotFound
}

func (f workflow) ids() []string {
	ids := make([]string, len(f.columns))
	for j, col := range f.columns {
		ids[j] = col.ID
	}
	return ids
}

// An impact is a confirmation against both versions, even if the last
// change didn't touch the workflow itself. An empty category means removal.
func (f workflow) checkImpact(revision *int64, source int, category api.ColumnCategory) error {
	if revision == nil || *revision < 0 {
		return change.Invalid("Review the column impact before confirming this change.")
	}
	if *revision != f.revision {
		return change.Conflict("impact_changed", "The project changed. Review the column impact again.")
	}
	var open, done bool
	for j, col := range f.columns {
		kind := api.ColumnCategory(col.Category)
		if j == source {
			kind = category
		}
		switch kind {
		case api.Done:
			done = true
		case api.Todo, api.Active:
			open = true
		}
	}
	if !done || !open {
		return change.Conflict("invalid_workflow", "Keep at least one done and one non-done column.")
	}
	return nil
}

func workflowColumns(columns []store.Column) []api.Column {
	out := make([]api.Column, len(columns))
	for j, c := range columns {
		out[j] = boardColumn(c)
	}
	return out
}

// Capture the complete ordered configuration, including incidental shifts
// of siblings. The enclosing mutation saves the receipt and project revision.
func (f workflow) finish(ctx context.Context, tx *change.Tx, action string, destination *string) ([]api.Column, error) {
	if err := tx.Q.AdvanceWorkflow(ctx, tx.ProjectID); err != nil {
		return nil, err
	}
	columns, err := tx.Q.Columns(ctx, tx.ProjectID)
	if err != nil {
		return nil, err
	}
	result := workflowColumns(columns)
	before := map[string]any{"workflowVersion": f.version, "columns": workflowColumns(f.columns)}
	after := map[string]any{"workflowVersion": f.version + 1, "columns": result}
	if destination != nil {
		after["destinationId"] = *destination
	}
	return result, auditConfiguration(ctx, tx, action, before, after)
}
