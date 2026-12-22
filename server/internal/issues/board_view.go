package issues

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func boardColumn(c store.Column) api.Column {
	out := api.Column{Id: c.ID, Name: c.Name, Category: api.ColumnCategory(c.Category), Color: c.Color, Position: int(c.Position)}
	if c.WipLimit.Valid {
		limit := int(c.WipLimit.Int32)
		out.WipLimit = &limit
	}
	return out
}

func lookupBoardView(ctx context.Context, tx *change.Tx, projectID, boardID string) (api.BoardSummary, int64, error) {
	boards, workflow, err := boardDirectory(ctx, tx, projectID)
	if err != nil {
		return api.BoardSummary{}, 0, err
	}
	for _, b := range boards {
		if strings.EqualFold(b.Id, boardID) {
			return b, workflow, nil
		}
	}
	return api.BoardSummary{}, 0, change.NotFound
}

// Board reads and move preconditions use the same SQL predicate. A missing
// scope reference must never turn a saved filter into a project-wide view.
func boardSelection(view api.BoardSummary, args pgx.NamedArgs) string {
	if !view.ScopeAvailable {
		return " AND false"
	}
	const eligible = " AND i.type IN ('story','task','bug')"
	s := view.Scope
	switch s.Kind {
	case api.ScopeAll:
		return eligible
	case api.ScopeType:
		if s.Type != nil {
			args["scope"] = string(*s.Type)
			return eligible + " AND i.type=@scope"
		}
	case api.ScopeAssignee:
		if s.AssigneeId != nil {
			args["scope"] = *s.AssigneeId
			return eligible + " AND i.assignee_id=@scope"
		}
	case api.ScopeEpic:
		if s.EpicId != nil {
			args["scope"] = *s.EpicId
			return eligible + " AND i.parent_id=@scope"
		}
	case api.ScopeLabel:
		if s.LabelId != nil {
			args["scope"] = *s.LabelId
			return eligible + ` AND EXISTS (SELECT FROM issue_labels il
				WHERE il.project_id=i.project_id AND il.issue_id=i.id AND il.label_id=@scope)`
		}
	}
	return " AND false"
}
