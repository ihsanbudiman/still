package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
	"still/internal/docs"
	"still/internal/notify"
)

// Exactly one of issue and doc is populated. Replies are checked against the
// requested target, never just against a parent ID in the same project.
type discussion struct{ issue, doc string }

func (d discussion) resolve(ctx context.Context, tx *change.Tx) (string, error) {
	if d.issue != "" {
		return resolveIssue(d.issue)(ctx, tx)
	}
	if !change.ValidID(d.doc) {
		return "", change.NotFound
	}
	var project string
	err := tx.DB().QueryRow(ctx, `SELECT project_id FROM docs WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`, tx.Actor.WorkspaceID, d.doc).Scan(&project)
	return project, err
}

func (d discussion) live(ctx context.Context, tx *change.Tx) (string, error) {
	if d.issue != "" {
		return "", requireLive(ctx, tx, []string{d.issue})
	}
	if !change.ValidID(d.doc) {
		return "", change.NotFound
	}
	var creator string
	err := tx.DB().QueryRow(ctx, `SELECT created_by FROM docs WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL`, tx.ProjectID, d.doc).Scan(&creator)
	return creator, err
}

func (d discussion) activity(ctx context.Context, tx *change.Tx, action string) error {
	if d.issue == "" {
		return nil // A discussion never edits a page or its version metadata.
	}
	return recordActivity(ctx, tx, d.issue, action)
}

func (d discussion) validate(ctx context.Context, tx *change.Tx, commentID string, body, previous api.RichText) (collab.Content, error) {
	content, err := collab.Validate(ctx, tx, body, 10000, collab.Target{IssueID: d.issue, DocID: d.doc, CommentID: commentID, Previous: previous, AllowAgents: d.issue != ""})
	if err == nil && strings.TrimSpace(content.Text) == "" {
		err = change.Invalid("Write a comment before saving.")
	}
	return content, err
}

type commentState struct {
	discussion
	project, author string
	version         int64
	deleted, reply  bool
}

// Resolve before the lock without reading the body. Repeat under the lock for
// writes and receipts: the issue, page, author permission or comment may be gone.
func lookupComment(ctx context.Context, tx *change.Tx, id string) (commentState, error) {
	var c commentState
	if !change.ValidID(id) {
		return c, change.NotFound
	}
	err := tx.DB().QueryRow(ctx, `SELECT c.project_id,coalesce(i.id::text,''),coalesce(d.id::text,''),
		c.author_id,c.version,c.deleted_at IS NOT NULL,c.parent_id IS NOT NULL
		FROM comments c
		LEFT JOIN issues i ON i.project_id=c.project_id AND i.id=c.issue_id AND i.deleted_at IS NULL
		LEFT JOIN docs d ON d.project_id=c.project_id AND d.id=c.doc_id AND d.deleted_at IS NULL
		WHERE c.workspace_id=$1 AND c.id=$2 AND (i.id IS NOT NULL OR d.id IS NOT NULL)`,
		tx.Actor.WorkspaceID, id).Scan(&c.project, &c.issue, &c.doc, &c.author, &c.version, &c.deleted, &c.reply)
	if err == nil && tx.ProjectID != "" && c.project != tx.ProjectID {
		err = change.NotFound
	}
	return c, err
}

func managedComment(ctx context.Context, tx *change.Tx, id string, deletion bool) (commentState, error) {
	c, err := lookupComment(ctx, tx, id)
	if err == nil && c.deleted {
		if !deletion {
			return c, change.NotFound
		}
		err = resolveTombstone(ctx, tx, c.project)
	}
	if err == nil && c.author != tx.Actor.UserID {
		err = tx.Check(ctx, c.project, "workspace.admin")
	}
	return c, err
}

func (h handler) addComment(w http.ResponseWriter, r *http.Request) {
	h.createComment(w, r, discussion{issue: r.PathValue("id")}, nil)
}

func (h handler) addDocComment(w http.ResponseWriter, r *http.Request) {
	h.createComment(w, r, discussion{doc: r.PathValue("id")}, nil)
}

func (h handler) addInlineComment(w http.ResponseWriter, r *http.Request) {
	h.createComment(w, r, discussion{doc: r.PathValue("id")}, &api.InlineCommentInput{})
}

func (h handler) createComment(w http.ResponseWriter, r *http.Request, d discussion, inline *api.InlineCommentInput) {
	var in api.CreateCommentInput
	var input any = &in
	if inline != nil {
		input = inline
	}
	change.Write(w, r, h.pool, change.Mutation{
		Input: input, Status: http.StatusCreated, Permission: "comment.write", Resolve: d.resolve,
		Nullable: []string{"body.*"},
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			var saved api.IssueComment
			if err := json.Unmarshal(data, &saved); err != nil {
				return err
			}
			_, err := managedComment(ctx, tx, saved.Id, false)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			owner, err := d.live(ctx, tx)
			if err != nil {
				return nil, err
			}
			event := notify.Event{IssueID: d.issue, DocID: d.doc, OwnerID: owner, Kind: "comment", Watch: d.issue != ""}
			if inline != nil {
				in.Body = inline.Body
			}
			if in.ParentId != nil {
				parent, err := lookupComment(ctx, tx, *in.ParentId)
				if err != nil {
					return nil, err
				}
				if parent.deleted || parent.reply || !strings.EqualFold(parent.issue, d.issue) || !strings.EqualFold(parent.doc, d.doc) {
					return nil, change.NotFound
				}
				event.Kind, event.ReplyTo = "reply", parent.author
			}
			content, err := d.validate(ctx, tx, "", in.Body, nil)
			if err != nil {
				return nil, err
			}
			err = tx.DB().QueryRow(ctx, `INSERT INTO comments(workspace_id,project_id,issue_id,doc_id,parent_id,author_id,body)
				VALUES ($1,$2,nullif($3,'')::uuid,nullif($4,'')::uuid,$5,$6,$7) RETURNING id`,
				tx.Actor.WorkspaceID, tx.ProjectID, d.issue, d.doc, in.ParentId, tx.Actor.UserID, in.Body).Scan(&event.CommentID)
			if err != nil {
				return nil, err
			}
			if inline != nil {
				if err := docs.CreateAnchor(ctx, tx, d.doc, event.CommentID, *inline); err != nil {
					return nil, err
				}
			}
			if err := collab.BindImages(ctx, tx, content.Attachments(), collab.Binding{CommentID: event.CommentID}); err != nil {
				return nil, err
			}
			if err := d.activity(ctx, tx, "comment.create"); err != nil {
				return nil, err
			}
			event.Mentions = content.Mentions
			if err := notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event); err != nil {
				return nil, err
			}
			comment, err := loadComment(ctx, tx, event.CommentID)
			if err == nil && d.issue != "" && h.agents != nil {
				comment.AgentTrigger, err = h.agents.TriggerFromComment(ctx, tx, d.issue, content.Mentions, in.Body, content.Text)
			}
			return comment, err
		},
	})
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
			c, err := managedComment(ctx, tx, id, body == nil)
			return c.project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := managedComment(ctx, tx, id, body == nil)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			c, err := managedComment(ctx, tx, id, false)
			if err != nil {
				return nil, err
			}
			if *expected < 1 {
				return nil, change.Invalid("Provide the current comment version.")
			}
			if *expected != c.version {
				return nil, change.Conflict("stale_comment", "This comment has changed. Refresh and try again.")
			}
			if body == nil {
				_, err := tx.DB().Exec(ctx, `UPDATE comments SET deleted_at=statement_timestamp(),version=version+1,
					body='{"type":"doc","content":[{"type":"paragraph"}]}' WHERE project_id=$1 AND id=$2`, tx.ProjectID, id)
				if err != nil {
					return nil, err
				}
				if err := collab.BindImages(ctx, tx, nil, collab.Binding{CommentID: id}); err != nil {
					return nil, err
				}
				return api.BatchResult{AffectedCount: 1}, c.activity(ctx, tx, "comment.delete")
			}
			var previous api.RichText
			if err := tx.DB().QueryRow(ctx, `SELECT body FROM comments WHERE project_id=$1 AND id=$2`, tx.ProjectID, id).Scan(&previous); err != nil {
				return nil, err
			}
			content, err := c.validate(ctx, tx, id, *body, previous)
			if err != nil {
				return nil, err
			}
			_, err = tx.DB().Exec(ctx, `UPDATE comments SET body=$3,edited_at=statement_timestamp(),version=version+1 WHERE project_id=$1 AND id=$2`, tx.ProjectID, id, *body)
			if err != nil {
				return nil, err
			}
			if err := collab.BindImages(ctx, tx, content.Attachments(), collab.Binding{CommentID: id}); err != nil {
				return nil, err
			}
			if err := c.activity(ctx, tx, "comment.edit"); err != nil {
				return nil, err
			}
			if added := collab.NewMentions(previous, content.Mentions); len(added) != 0 {
				event := notify.Event{IssueID: c.issue, DocID: c.doc, CommentID: id, Kind: "mention", Mentions: added}
				if err := notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event); err != nil {
					return nil, err
				}
			}
			return loadComment(ctx, tx, id)
		},
	})
}

func (h handler) setReaction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in api.ReactionInput
	current := func(ctx context.Context, tx *change.Tx) (commentState, error) {
		c, err := lookupComment(ctx, tx, id)
		if err == nil && c.deleted {
			err = change.NotFound
		}
		return c, err
	}
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusOK, Permission: "comment.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			c, err := current(ctx, tx)
			return c.project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := current(ctx, tx)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			c, err := current(ctx, tx)
			if err != nil {
				return nil, err
			}
			switch in.Emoji {
			case "👍", "❤️", "🎉", "😄", "👀", "🚀":
			default:
				return nil, change.Invalid("Choose a supported reaction.")
			}
			query := `DELETE FROM reactions WHERE workspace_id=$1 AND project_id=$2 AND comment_id=$3 AND user_id=$4 AND emoji=$5`
			if in.Active {
				query = `INSERT INTO reactions(workspace_id,project_id,comment_id,user_id,emoji) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`
			}
			tag, err := tx.DB().Exec(ctx, query, tx.Actor.WorkspaceID, tx.ProjectID, id, tx.Actor.UserID, in.Emoji)
			if err == nil && in.Active && tag.RowsAffected() != 0 {
				event := notify.Event{IssueID: c.issue, DocID: c.doc, CommentID: id, OwnerID: c.author, Kind: "reaction"}
				err = notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event)
			}
			return api.BatchResult{AffectedCount: int(tag.RowsAffected())}, err
		},
	})
}
