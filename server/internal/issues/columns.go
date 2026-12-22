package issues

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func columnSettings(name string, category api.ColumnCategory, wip *int) (string, error) {
	if !category.Valid() || wip != nil && (*wip < 1 || *wip > 1000000) {
		return "", change.Invalid("Choose a category and a WIP limit of 1–1,000,000 or no limit.")
	}
	return configurationName(name, 30)
}

func (f workflow) insertionPoint(after *string, category api.ColumnCategory) (int, error) {
	if after != nil {
		if !change.ValidID(*after) {
			return 0, change.Invalid("Choose a valid preceding column.")
		}
		j, err := f.index(*after)
		return j + 1, err
	}
	// After the last sibling. A missing category falls back to its
	// conventional location without reordering the existing workflow.
	for j := len(f.columns) - 1; j >= 0; j-- {
		if f.columns[j].Category == string(category) {
			return j + 1, nil
		}
	}
	if category == api.Todo {
		return 0, nil
	}
	for j, c := range f.columns {
		if c.Category == string(api.Done) {
			return j, nil
		}
	}
	return len(f.columns), nil
}

func (h handler) createColumn(w http.ResponseWriter, r *http.Request) {
	var in api.CreateColumnInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusCreated, Nullable: []string{"wipLimit"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			name, err := columnSettings(in.Name, in.Category, in.WipLimit)
			if err != nil {
				return nil, err
			}
			f, err := loadWorkflow(ctx, tx, in.ExpectedWorkflowVersion)
			if err != nil {
				return nil, err
			}
			index, err := f.insertionPoint(in.AfterId, in.Category)
			if err != nil {
				return nil, err
			}
			color := map[api.ColumnCategory]string{api.Todo: "#697586", api.Active: "#4079D4", api.Done: "#258368"}[in.Category]
			var id string
			err = tx.DB().QueryRow(ctx, `INSERT INTO columns(project_id,name,category,wip_limit,color,position)
				VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, tx.ProjectID, name, in.Category, in.WipLimit, color, index).Scan(&id)
			if err != nil {
				return nil, nameConflict(err)
			}
			if err := tx.Q.OrderColumns(ctx, store.OrderColumnsParams{ProjectID: tx.ProjectID, Ids: slices.Insert(f.ids(), index, id)}); err != nil {
				return nil, err
			}
			columns, err := f.finish(ctx, tx, "column.create", nil)
			if err != nil {
				return nil, err
			}
			return columns[index], nil
		},
	})
}

func (h handler) orderColumns(w http.ResponseWriter, r *http.Request) {
	var in api.OrderColumnsInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			f, err := loadWorkflow(ctx, tx, in.ExpectedWorkflowVersion)
			if err != nil {
				return nil, err
			}
			invalid := change.Invalid("Provide every column exactly once.")
			remaining := make(map[string]bool, len(f.columns))
			for _, col := range f.columns {
				remaining[col.ID] = true
			}
			for _, raw := range in.ColumnIds {
				id := strings.ToLower(raw)
				if !change.ValidID(id) {
					return nil, invalid
				}
				available, exists := remaining[id]
				if !exists {
					return nil, change.NotFound
				}
				if !available {
					return nil, invalid
				}
				remaining[id] = false
			}
			if len(in.ColumnIds) != len(f.columns) {
				return nil, invalid
			}
			if err := tx.Q.OrderColumns(ctx, store.OrderColumnsParams{ProjectID: tx.ProjectID, Ids: in.ColumnIds}); err != nil {
				return nil, err
			}
			return f.finish(ctx, tx, "column.order", nil)
		},
	})
}

func (h handler) updateColumn(w http.ResponseWriter, r *http.Request) {
	var in api.UpdateColumnInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK, Nullable: []string{"wipLimit"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			name, err := columnSettings(in.Name, in.Category, in.WipLimit)
			if err != nil {
				return nil, err
			}
			f, err := loadWorkflow(ctx, tx, in.ExpectedWorkflowVersion)
			if err != nil {
				return nil, err
			}
			index, err := f.index(r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			before := f.columns[index]
			recategorize := before.Category != string(in.Category)
			if recategorize || in.ExpectedProjectRevision != nil {
				if err := f.checkImpact(in.ExpectedProjectRevision, index, in.Category); err != nil {
					return nil, err
				}
			}
			if _, err := tx.DB().Exec(ctx, `UPDATE columns SET name=$3,category=$4,wip_limit=$5
				WHERE project_id=$1 AND id=$2`, tx.ProjectID, before.ID, name, in.Category, in.WipLimit); err != nil {
				return nil, nameConflict(err)
			}
			if recategorize {
				if _, err := transitionColumn(ctx, tx, before, before.ID, in.Category); err != nil {
					return nil, err
				}
			}
			columns, err := f.finish(ctx, tx, "column.update", nil)
			if err != nil {
				return nil, err
			}
			return columns[index], nil
		},
	})
}

func (h handler) deleteColumn(w http.ResponseWriter, r *http.Request) {
	var in api.DeleteColumnInput
	h.configure(w, r, change.Mutation{
		Input: &in, Status: http.StatusOK,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			f, err := loadWorkflow(ctx, tx, in.ExpectedWorkflowVersion)
			if err != nil {
				return nil, err
			}
			index, err := f.index(r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			if err := f.checkImpact(&in.ExpectedProjectRevision, index, ""); err != nil {
				return nil, err
			}
			var destination store.Column
			if in.DestinationId != nil {
				if !change.ValidID(*in.DestinationId) || strings.EqualFold(*in.DestinationId, f.columns[index].ID) {
					return nil, change.Invalid("Choose a different destination column.")
				}
				j, err := f.index(*in.DestinationId)
				if err != nil {
					return nil, err
				}
				destination = f.columns[j]
			}
			before := f.columns[index]
			count, err := transitionColumn(ctx, tx, before, destination.ID, api.ColumnCategory(destination.Category))
			if err != nil {
				return nil, err
			}
			if _, err := tx.DB().Exec(ctx, `DELETE FROM columns WHERE project_id=$1 AND id=$2`, tx.ProjectID, before.ID); err != nil {
				return nil, err
			}
			if err := tx.Q.OrderColumns(ctx, store.OrderColumnsParams{ProjectID: tx.ProjectID, Ids: slices.Delete(f.ids(), index, index+1)}); err != nil {
				return nil, err
			}
			_, err = f.finish(ctx, tx, "column.delete", in.DestinationId)
			return api.DeletedColumn{Id: before.ID, AffectedCount: count}, err
		},
	})
}
