// Package collab validates the live references used by rich issue, discussion and page bodies.
package collab

import (
	"context"
	"still/internal/api"
	"still/internal/change"
	"still/internal/richtext"
	"strings"
)

type Target struct {
	IssueID, DocID string
	CommentID      string // Only the authorized comment being edited can retain its own bindings.
	Document       bool
	AllowAgents    bool // Agents have no Inbox, so only issue comments give a mention a meaning.
	Previous       api.RichText
}

type Content = richtext.Content

type Binding struct {
	IssueID, CommentID, DocID string
	Version                   int64
}

func unique(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}

func delta(before, after []string) []string {
	old := make(map[string]bool, len(before))
	for _, id := range before {
		old[id] = true
	}
	var out []string
	for _, id := range after {
		if !old[id] {
			out = append(out, id)
		}
	}
	return unique(out)
}

func NewMentions(previous api.RichText, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	earlier, _ := richtext.Inspect(previous, 100000, true)
	return delta(earlier.Mentions, ids)
}

// Retained issue and person IDs are inert placeholders if no longer visible.
// An edit cannot introduce a new hidden target, or reuse an unrelated file.
func Validate(ctx context.Context, tx *change.Tx, body api.RichText, limit int, target Target) (Content, error) {
	c, err := richtext.Inspect(body, limit, target.Document)
	if err != nil {
		return Content{}, change.Invalid("This " + err.Error() + ".")
	}
	if len(c.Mentions)+len(c.Issues)+len(c.Images)+len(c.Files) == 0 {
		return c, nil
	}
	for _, ids := range [][]string{c.Mentions, c.Issues, c.Images, c.Files} {
		for _, id := range ids {
			if !change.ValidID(id) || strings.ToLower(id) != id {
				return Content{}, change.NotFound
			}
		}
	}
	c.Mentions, c.Issues, c.Images, c.Files = unique(c.Mentions), unique(c.Issues), unique(c.Images), unique(c.Files)
	var before richtext.Content
	if target.Previous != nil {
		before, _ = richtext.Inspect(target.Previous, 100000, true)
	}
	// An agent works only in the projects it was given, even open ones.
	access := `u.kind='person' AND (p.visibility='workspace' OR EXISTS(
      SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=m.user_id))`
	if target.AllowAgents {
		access += ` OR u.kind='agent' AND EXISTS(
      SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=m.user_id)
      AND EXISTS(SELECT FROM agent_profiles ap WHERE ap.id=u.id AND ap.workspace_id=m.workspace_id AND ap.deleted_at IS NULL)`
	}
	if err := check(ctx, tx, `SELECT count(*) FROM memberships m
    JOIN projects p ON p.workspace_id=m.workspace_id AND p.id=$1
    JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
    JOIN users u ON u.id=m.user_id
    WHERE m.active AND m.user_id=ANY($2::uuid[]) AND (`+access+`)`, delta(before.Mentions, c.Mentions)); err != nil {
		return Content{}, err
	}
	if err := check(ctx, tx, `SELECT count(*) FROM issues WHERE project_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, delta(before.Issues, c.Issues)); err != nil {
		return Content{}, err
	}
	for _, group := range []struct {
		ids       []string
		imageOnly bool
	}{{c.Images, true}, {c.Files, false}} {
		if len(group.ids) == 0 {
			continue
		}
		if target.IssueID == "" && target.DocID == "" {
			return Content{}, change.Invalid("Save the page or issue before inserting files.")
		}
		imageCond := ""
		if group.imageOnly {
			imageCond = " AND a.image"
		}
		var count int
		err = tx.DB().QueryRow(ctx, `SELECT count(*) FROM attachments a WHERE a.project_id=$1
    AND a.id=ANY($2::uuid[])`+imageCond+` AND a.state='ready'
    AND (a.issue_id=$3 OR a.doc_id=$4 OR EXISTS (
       SELECT FROM attachment_refs r WHERE r.project_id=a.project_id AND r.attachment_id=a.id AND (r.issue_id=$3 OR r.doc_id=$4 OR r.comment_id=$5)
    ))`, tx.ProjectID, group.ids, optional(target.IssueID), optional(target.DocID), optional(target.CommentID)).Scan(&count)
		if err != nil {
			return Content{}, err
		}
		if count != len(group.ids) {
			return Content{}, change.NotFound
		}
	}
	return c, nil
}

func check(ctx context.Context, tx *change.Tx, query string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var count int
	if err := tx.DB().QueryRow(ctx, query, tx.ProjectID, ids).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return change.NotFound
	}
	return nil
}

func optional(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

// Issue bodies and comments replace their bindings. Page versions are append-only.
func BindImages(ctx context.Context, tx *change.Tx, ids []string, target Binding) error {
	if target.IssueID != "" || target.CommentID != "" {
		_, err := tx.DB().Exec(ctx, `DELETE FROM attachment_refs WHERE project_id=$1 AND (issue_id=$2 OR comment_id=$3)`, tx.ProjectID, optional(target.IssueID), optional(target.CommentID))
		if err != nil {
			return err
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.DB().Exec(ctx, `INSERT INTO attachment_refs(project_id,attachment_id,issue_id,comment_id,doc_id,doc_version)
     SELECT $1,file_id,$3,$4,$5,nullif($6::bigint,0) FROM unnest($2::uuid[]) AS files(file_id)`,
		tx.ProjectID, unique(ids), optional(target.IssueID), optional(target.CommentID), optional(target.DocID), target.Version)
	return err
}
