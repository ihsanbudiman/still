package issues

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/docs"
)

// Only project the selected page. Counts use the live reply index, reactions
// are aggregated in SQL, and selectors are loaded in one batch per page.
const commentProjection = `SELECT c.id,coalesce(c.issue_id::text,''),c.doc_id,c.parent_id,u.id,u.name,
	CASE WHEN c.deleted_at IS NULL THEN c.body ELSE '{"type":"doc","content":[{"type":"paragraph"}]}'::jsonb END,
	c.version,c.created_at,c.edited_at,c.deleted_at IS NOT NULL,
	(SELECT count(*) FROM comments r WHERE r.project_id=c.project_id AND r.parent_id=c.id AND r.deleted_at IS NULL),
	coalesce((SELECT jsonb_agg(to_jsonb(g) ORDER BY g.emoji) FROM (
		SELECT emoji,count(*) AS count,bool_or(user_id=@actor) AS mine FROM reactions
		WHERE project_id=c.project_id AND comment_id=c.id AND c.deleted_at IS NULL GROUP BY emoji
	) g),'[]'::jsonb)
	FROM comments c JOIN users u ON u.id=c.author_id `

func scanComment(row pgx.CollectableRow) (api.IssueComment, error) {
	var c api.IssueComment
	var reactions []api.Reaction
	err := row.Scan(&c.Id, &c.IssueId, &c.DocId, &c.ParentId, &c.Author.Id, &c.Author.Name,
		&c.Body, &c.Version, &c.CreatedAt, &c.EditedAt, &c.Deleted, &c.ReplyCount, &reactions)
	c.Reactions = &reactions
	return c, err
}

func loadComment(ctx context.Context, tx *change.Tx, id string) (api.IssueComment, error) {
	rows, err := tx.DB().Query(ctx, commentProjection+`WHERE c.project_id=@project AND c.id=@id AND c.deleted_at IS NULL`,
		pgx.NamedArgs{"project": tx.ProjectID, "id": id, "actor": tx.Actor.UserID})
	if err != nil {
		return api.IssueComment{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanComment)
	if err != nil || c.DocId == nil || c.ParentId != nil {
		return c, err
	}
	items := []api.IssueComment{c}
	err = docs.LoadAnchors(ctx, tx, *c.DocId, items)
	return items[0], err
}

func (h handler) comments(w http.ResponseWriter, r *http.Request) {
	h.readCommentPage(w, r, discussion{issue: r.PathValue("id")}, "")
}

func (h handler) docComments(w http.ResponseWriter, r *http.Request) {
	h.readCommentPage(w, r, discussion{doc: r.PathValue("id")}, "")
}

func (h handler) replies(w http.ResponseWriter, r *http.Request) {
	h.readCommentPage(w, r, discussion{}, r.PathValue("id"))
}

func (h handler) readCommentPage(w http.ResponseWriter, r *http.Request, d discussion, parent string) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		var deleted bool
		if parent != "" {
			root, err := lookupComment(ctx, tx, parent)
			if err != nil {
				return nil, err
			}
			if root.reply {
				return nil, change.NotFound
			}
			tx.ProjectID, deleted = root.project, root.deleted
		} else {
			project, err := d.resolve(ctx, tx)
			if err != nil {
				return nil, err
			}
			tx.ProjectID = project
		}
		if err := tx.Check(ctx, tx.ProjectID, "project.read"); err != nil {
			return nil, err
		}
		page, v, err := collaborationPage(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		if len(v["direction"]) > 1 || v.Has("direction") && (!api.GetCommentsParamsDirection(v.Get("direction")).Valid() || parent != "") ||
			len(v["kind"]) > 1 || v.Has("kind") && (d.doc == "" || v.Get("kind") != "page" && v.Get("kind") != "inline") ||
			len(v["around"]) > 1 || v.Has("around") && !change.ValidID(v.Get("around")) {
			return nil, change.Invalid("Choose a valid comment direction, kind and target.")
		}
		order := ` ORDER BY c.created_at DESC,c.id DESC`
		if parent != "" || v.Get("direction") == "asc" {
			order = ` ORDER BY c.created_at,c.id`
		}
		args := pgx.NamedArgs{"project": tx.ProjectID, "actor": tx.Actor.UserID}
		where := ` FROM comments c WHERE c.project_id=@project `
		if parent != "" {
			args["parent"] = parent
			where += `AND c.parent_id=@parent AND c.deleted_at IS NULL`
		} else {
			where += `AND c.parent_id IS NULL AND (c.deleted_at IS NULL OR EXISTS (
				SELECT FROM comments r WHERE r.project_id=c.project_id AND r.parent_id=c.id AND r.deleted_at IS NULL))`
			if d.doc == "" {
				args["issue"] = d.issue
				where += ` AND c.issue_id=@issue`
			} else {
				args["doc"] = d.doc
				where += ` AND c.doc_id=@doc`
				if v.Has("kind") {
					where += ` AND EXISTS(SELECT FROM comment_anchors a WHERE a.project_id=c.project_id AND a.comment_id=c.id)=@inline`
					args["inline"] = v.Get("kind") == "inline"
				}
			}
		}
		var out api.CommentPage
		if around := v.Get("around"); around != "" {
			// Rank only IDs, within the same visibility and kind filters used for
			// the page. A reply deep link first locates the enclosing root.
			args["around"] = around
			target := `@around`
			if parent == "" {
				target = `coalesce((SELECT parent_id FROM comments WHERE project_id=@project AND id=@around AND deleted_at IS NULL),@around)`
			}
			var index int
			err = tx.DB().QueryRow(ctx, `SELECT count(*),coalesce(max(n) FILTER (WHERE id=`+target+`),0)
				FROM (SELECT c.id,row_number() OVER (`+order+`) AS n`+where+`) ranked`, args).Scan(&out.Total, &index)
			if err == nil && index == 0 {
				return nil, change.NotFound
			}
			page.number = (index-1)/page.limit + 1
			page.offset = (page.number - 1) * page.limit
		} else {
			err = tx.DB().QueryRow(ctx, `SELECT count(*)`+where, args).Scan(&out.Total)
		}
		if err != nil {
			return nil, err
		}
		if deleted && out.Total == 0 {
			return nil, change.NotFound
		}
		out.Page, out.PageCount = page.number, page.count(out.Total)
		args["limit"], args["offset"] = page.limit, page.offset
		rows, err := tx.DB().Query(ctx, `WITH selected AS (SELECT c.id`+where+order+` LIMIT @limit OFFSET @offset) `+
			commentProjection+`JOIN selected s ON s.id=c.id`+order, args)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, scanComment)
		if err == nil && d.doc != "" && len(out.Items) != 0 && v.Get("kind") != "page" {
			err = docs.LoadAnchors(ctx, tx, d.doc, out.Items)
		}
		return out, err
	})
}
