package issues

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
)

var labelColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func nameConflict(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return change.Conflict("name_taken", "That name is already in use in this project.")
	}
	return err
}

func (h handler) label(w http.ResponseWriter, r *http.Request) {
	var input api.CreateLabelInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "issue.write", Resolve: projects.ResolveByKey(r.PathValue("key")),
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			name, color := strings.TrimSpace(input.Name), valueOr(input.Color, "#465BC9")
			if !validName(name, 60) || !labelColor.MatchString(color) {
				return nil, change.Invalid("Use a label name of 1–60 characters and a #RRGGBB color.")
			}
			var l api.Label
			err := tx.DB().QueryRow(ctx, `INSERT INTO labels (workspace_id,project_id,name,color,created_by)
				VALUES ($1,$2,$3,$4,$5) RETURNING id,name,color`, tx.Actor.WorkspaceID, tx.ProjectID, name, color, tx.Actor.UserID).Scan(&l.Id, &l.Name, &l.Color)
			return l, nameConflict(err)
		},
	})
}

func (h handler) removeLabel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusOK, Permission: "issue.write",
		Resolve: projects.ResolveByKey(r.PathValue("key")),
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if !change.ValidID(id) {
				return nil, change.NotFound
			}
			var present, usedByIssues, usedByBoards bool
			err := tx.DB().QueryRow(ctx, `SELECT
				EXISTS(SELECT FROM labels WHERE project_id=$1 AND id=$2),
				EXISTS(SELECT FROM issue_labels WHERE project_id=$1 AND label_id=$2),
				EXISTS(SELECT FROM boards WHERE project_id=$1 AND scope_label_id=$2)`, tx.ProjectID, id).Scan(&present, &usedByIssues, &usedByBoards)
			if err != nil {
				return nil, err
			}
			if !present {
				return nil, change.NotFound
			}
			if usedByIssues {
				return nil, change.Conflict("label_in_use", "This label is still used by issues. Remove it from them and save before deleting it.")
			}
			if usedByBoards {
				return nil, change.Conflict("label_in_use", "This label is used by a board. Change the board before deleting it.")
			}
			if _, err := tx.DB().Exec(ctx, `DELETE FROM labels WHERE project_id=$1 AND id=$2`, tx.ProjectID, id); err != nil {
				return nil, err
			}
			return api.DeletedLabel{Id: id}, nil
		},
	})
}

func (h handler) release(w http.ResponseWriter, r *http.Request) {
	var input api.CreateReleaseInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "issue.write", Resolve: projects.ResolveByKey(r.PathValue("key")),
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			name := strings.TrimSpace(input.Name)
			if !validName(name, 100) {
				return nil, change.Invalid("Use a release name of 1–100 characters.")
			}
			var rel api.Release
			err := tx.DB().QueryRow(ctx, `INSERT INTO releases (workspace_id,project_id,name,created_by)
				VALUES ($1,$2,$3,$4) RETURNING id,name`, tx.Actor.WorkspaceID, tx.ProjectID, name, tx.Actor.UserID).Scan(&rel.Id, &rel.Name)
			return rel, nameConflict(err)
		},
	})
}

// Label edits are set operations, not replacement snapshots. Resolve all
// label IDs in the project, including IDs requested only for removal.
type labelEdit struct {
	Issue  string   `json:"issue_id"`
	Add    []string `json:"added"`
	Remove []string `json:"removed"`
}

func updateLabels(ctx context.Context, tx *change.Tx, events []change.Transition, edits []labelEdit) error {
	if len(edits) == 0 {
		return nil
	}
	for _, edit := range edits {
		seen := make(map[string]bool)
		for _, ids := range [][]string{edit.Add, edit.Remove} {
			for _, id := range ids {
				id = strings.ToLower(id)
				if !change.ValidID(id) || seen[id] {
					return change.Invalid("Provide each label once, either to add or to remove.")
				}
				seen[id] = true
			}
		}
	}
	// All subqueries in this statement observe the same pre-write snapshot.
	// Return the old and requested sets of names alongside the validity check.
	rows, err := tx.DB().Query(ctx, `WITH edits AS (
		SELECT issue_id,coalesce(added,'{}') AS added,coalesce(removed,'{}') AS removed
		FROM jsonb_to_recordset($2::jsonb) AS e(issue_id uuid,added uuid[],removed uuid[])
	), additions AS (
		INSERT INTO issue_labels(project_id,issue_id,label_id)
		SELECT $1,e.issue_id,l.id FROM edits e JOIN labels l ON l.project_id=$1 AND l.id=ANY(e.added)
		ON CONFLICT DO NOTHING
	), removals AS (
		DELETE FROM issue_labels il USING edits e
		WHERE il.project_id=$1 AND il.issue_id=e.issue_id AND il.label_id=ANY(e.removed)
	)
	SELECT e.issue_id,
		(SELECT count(*) FROM labels l WHERE l.project_id=$1 AND l.id=ANY(e.added||e.removed))=cardinality(e.added||e.removed),
		ARRAY(SELECT l.name FROM labels l JOIN issue_labels il ON il.project_id=l.project_id AND il.label_id=l.id
			WHERE il.project_id=$1 AND il.issue_id=e.issue_id ORDER BY lower(l.name),l.id),
		ARRAY(SELECT l.name FROM labels l WHERE l.project_id=$1 AND l.id=ANY(e.added || ARRAY(
			SELECT il.label_id FROM issue_labels il WHERE il.project_id=$1 AND il.issue_id=e.issue_id AND NOT il.label_id=ANY(e.removed)
		)) ORDER BY lower(l.name),l.id)
	FROM edits e`, tx.ProjectID, edits)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := make(map[string]*change.Transition, len(events))
	for j, event := range events {
		index[event.After.ID] = &events[j]
	}
	for rows.Next() {
		var id string
		var valid bool
		var before, after []string
		if err := rows.Scan(&id, &valid, &before, &after); err != nil {
			return err
		}
		if !valid {
			return change.NotFound
		}
		index[id].LabelsBefore, index[id].LabelsAfter = before, after
	}
	return rows.Err()
}
