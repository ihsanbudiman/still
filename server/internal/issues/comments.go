package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/richtext"
)

const commentProjection = `SELECT c.id,c.issue_id,u.id,u.name,c.body,c.version,c.created_at,c.edited_at
	FROM comments c JOIN users u ON u.id=c.author_id
	WHERE c.project_id=$1 AND c.deleted_at IS NULL`

func scanComment(row pgx.Row) (api.IssueComment, error) {
	var c api.IssueComment
	err := row.Scan(&c.Id, &c.IssueId, &c.Author.Id, &c.Author.Name, &c.Body, &c.Version, &c.CreatedAt, &c.EditedAt)
	return c, err
}

func (h handler) comments(w http.ResponseWriter, r *http.Request) {
	h.issueActivity(w, r, func(ctx context.Context, tx *change.Tx, page timelinePage) (any, error) {
		out := api.CommentPage{Page: page.number}
		err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM comments WHERE project_id=$1 AND issue_id=$2 AND deleted_at IS NULL`, tx.ProjectID, page.issue).Scan(&out.Total)
		if err != nil {
			return nil, err
		}
		out.PageCount = page.count(out.Total)
		rows, err := tx.DB().Query(ctx, commentProjection+` AND c.issue_id=$2 `+page.order, tx.ProjectID, page.issue, page.limit, page.offset)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.IssueComment, error) { return scanComment(row) })
		return out, err
	})
}

func validComment(body api.RichText) error {
	text, err := richtext.Validate(body, 10000)
	if err != nil {
		return change.Invalid("This " + err.Error() + ".")
	}
	if strings.TrimSpace(text) == "" {
		return change.Invalid("Write a comment before saving.")
	}
	return nil
}

func (h handler) addComment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var input api.CreateCommentInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "comment.write", Resolve: resolveIssue(id),
		Nullable: []string{"body.*"},
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			var saved api.IssueComment
			if err := json.Unmarshal(data, &saved); err != nil {
				return err
			}
			_, _, err := commentAccess(ctx, tx, saved.Id, false)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return nil, err
			}
			if err := validComment(input.Body); err != nil {
				return nil, err
			}
			var commentID string
			err := tx.DB().QueryRow(ctx, `INSERT INTO comments(workspace_id,project_id,issue_id,author_id,body)
				VALUES ($1,$2,$3,$4,$5) RETURNING id`, tx.Actor.WorkspaceID, tx.ProjectID, id, tx.Actor.UserID, input.Body).Scan(&commentID)
			if err != nil {
				return nil, err
			}
			if err := commentActivity(ctx, tx, id, "comment.create"); err != nil {
				return nil, err
			}
			return scanComment(tx.DB().QueryRow(ctx, commentProjection+` AND c.id=$2`, tx.ProjectID, commentID))
		},
	})
}

// Recheck both the parent issue and authorship under the lock. Use current
// membership, not the session's role from before a possible lock wait.
func commentAccess(ctx context.Context, tx *change.Tx, id string, allowDeleted bool) (string, int64, error) {
	var issue, author string
	var version int64
	err := tx.DB().QueryRow(ctx, `SELECT c.issue_id,c.author_id,c.version FROM comments c
		JOIN issues i ON i.project_id=c.project_id AND i.id=c.issue_id AND i.deleted_at IS NULL
		WHERE c.project_id=$1 AND c.id=$2 AND (c.deleted_at IS NULL OR $3)`, tx.ProjectID, id, allowDeleted).Scan(&issue, &author, &version)
	if err == nil && author != tx.Actor.UserID {
		err = tx.Check(ctx, tx.ProjectID, "workspace.admin")
	}
	return issue, version, err
}

func (h handler) editComment(w http.ResponseWriter, r *http.Request) {
	var input api.EditCommentInput
	h.changeComment(w, r, &input, &input.ExpectedVersion, &input.Body)
}

func (h handler) removeComment(w http.ResponseWriter, r *http.Request) {
	var input api.DeleteCommentInput
	h.changeComment(w, r, &input, &input.ExpectedVersion, nil)
}

func (h handler) changeComment(w http.ResponseWriter, r *http.Request, input any, expected *int64, body *api.RichText) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: input, Status: http.StatusOK, Permission: "comment.write",
		Nullable: []string{"body.*"},
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			var project, author string
			var deleted bool
			err := tx.DB().QueryRow(ctx, `SELECT c.project_id,c.author_id,c.deleted_at IS NOT NULL FROM comments c
				JOIN issues i ON i.project_id=c.project_id AND i.id=c.issue_id AND i.deleted_at IS NULL
				WHERE c.workspace_id=$1 AND c.id=$2 AND (c.deleted_at IS NULL OR $3)`,
				tx.Actor.WorkspaceID, id, body == nil).Scan(&project, &author, &deleted)
			if err == nil && deleted {
				err = resolveTombstone(ctx, tx, project)
			}
			if err == nil && author != tx.Actor.UserID {
				err = tx.Check(ctx, project, "workspace.admin")
			}
			return project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, _, err := commentAccess(ctx, tx, id, body == nil)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			issue, version, err := commentAccess(ctx, tx, id, false)
			if err != nil {
				return nil, err
			}
			if *expected < 1 {
				return nil, change.Invalid("Provide the current comment version.")
			}
			if *expected != version {
				return nil, change.Conflict("stale_comment", "This comment has changed. Refresh and try again.")
			}
			if body == nil {
				_, err := tx.DB().Exec(ctx, `UPDATE comments SET deleted_at=statement_timestamp(),version=version+1 WHERE project_id=$1 AND id=$2`, tx.ProjectID, id)
				if err != nil {
					return nil, err
				}
				return api.BatchResult{AffectedCount: 1}, commentActivity(ctx, tx, issue, "comment.delete")
			}
			if err := validComment(*body); err != nil {
				return nil, err
			}
			_, err = tx.DB().Exec(ctx, `UPDATE comments SET body=$3,edited_at=statement_timestamp(),version=version+1 WHERE project_id=$1 AND id=$2`, tx.ProjectID, id, *body)
			if err != nil {
				return nil, err
			}
			if err := commentActivity(ctx, tx, issue, "comment.edit"); err != nil {
				return nil, err
			}
			return scanComment(tx.DB().QueryRow(ctx, commentProjection+` AND c.id=$2`, tx.ProjectID, id))
		},
	})
}

// Never include comment text in issue history: moderation must remove all
// public access to the comment, including via earlier activity pages.
func commentActivity(ctx context.Context, tx *change.Tx, id, action string) error {
	before, err := live(ctx, tx, id)
	if err != nil {
		return err
	}
	after := before
	err = tx.DB().QueryRow(ctx, `UPDATE issues SET updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 RETURNING updated_at`, tx.ProjectID, id).Scan(&after.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Record(ctx, "api", action, change.Transition{Before: &before, After: after})
}
