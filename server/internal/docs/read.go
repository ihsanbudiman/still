// Package docs serves project pages, their immutable revisions and inline selectors.
package docs

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/richtext"
)

type handler struct{ pool *pgxpool.Pool }

func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	h := handler{pool}
	mux.HandleFunc("GET /api/v1/projects/{key}/docs", auth.Require(pool, h.list))
	mux.HandleFunc("POST /api/v1/projects/{key}/docs", auth.Require(pool, h.create))
	mux.HandleFunc("GET /api/v1/docs/{id}", auth.Require(pool, h.get))
	mux.HandleFunc("GET /api/v1/docs/{id}/summary", auth.Require(pool, h.summary))
	mux.HandleFunc("PUT /api/v1/docs/{id}", auth.Require(pool, h.save))
	mux.HandleFunc("PATCH /api/v1/docs/{id}/parent", auth.Require(pool, h.move))
	mux.HandleFunc("POST /api/v1/docs/{id}/duplicate", auth.Require(pool, h.duplicate))
	mux.HandleFunc("DELETE /api/v1/docs/{id}", auth.Require(pool, h.remove))
	mux.HandleFunc("GET /api/v1/docs/{id}/versions", auth.Require(pool, h.versions))
	mux.HandleFunc("GET /api/v1/docs/{id}/version", auth.Require(pool, h.preview))
	mux.HandleFunc("POST /api/v1/docs/{id}/restore", auth.Require(pool, h.restore))
	mux.HandleFunc("PUT /api/v1/comments/{id}/resolution", auth.Require(pool, h.resolution))
}

func resolveDoc(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		var project string
		var deleted bool
		err := tx.DB().QueryRow(ctx, `SELECT project_id,deleted_at IS NOT NULL FROM docs
			WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, id).Scan(&project, &deleted)
		if err == nil && deleted {
			var replay bool
			replay, err = tx.DeleteReplay(ctx, project)
			if err == nil && !replay {
				return "", change.NotFound
			}
		}
		return project, err
	}
}

const summarySQL = `SELECT d.id,d.project_id,p.key,d.title,d.parent_id,d.version,
	c.id,c.name,e.id,e.name,d.created_at,d.updated_at
	FROM docs d JOIN projects p ON p.id=d.project_id
	JOIN users c ON c.id=d.created_by JOIN users e ON e.id=d.updated_by
	WHERE d.project_id=$1 AND d.deleted_at IS NULL `

func scanPage(row pgx.Row) (api.DocSummary, error) {
	var d api.DocSummary
	err := row.Scan(&d.Id, &d.ProjectId, &d.ProjectKey, &d.Title, &d.ParentId, &d.Version,
		&d.Creator.Id, &d.Creator.Name, &d.Editor.Id, &d.Editor.Name, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

func live(ctx context.Context, tx *change.Tx, id string) (api.DocSummary, error) {
	return scanPage(tx.DB().QueryRow(ctx, summarySQL+`AND d.id=$2`, tx.ProjectID, id))
}

func (h handler) read(w http.ResponseWriter, r *http.Request, fn func(context.Context, *change.Tx, api.DocSummary) (any, error)) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id := r.PathValue("id")
		project, err := resolveDoc(id)(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "project.read"); err != nil {
			return nil, err
		}
		tx.ProjectID = project
		d, err := live(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		return fn(ctx, tx, d)
	})
}

func pagination(r *http.Request) (int, int, string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	page, limit := 1, 50
	if err == nil && q.Has("page") {
		page, err = strconv.Atoi(q.Get("page"))
	}
	if err == nil && q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	if err != nil || len(q["page"]) > 1 || len(q["limit"]) > 1 || page < 1 || page > 1000000 || limit < 1 || limit > 100 {
		return 0, 0, "", change.Invalid("Choose a positive page and a limit of 1–100.")
	}
	query := strings.TrimSpace(q.Get("q"))
	if len(q["q"]) > 1 || strings.ContainsRune(query, 0) || !utf8.ValidString(query) || utf8.RuneCountInString(query) > 200 {
		return 0, 0, "", change.Invalid("Search with at most 200 characters.")
	}
	return page, limit, query, nil
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		page, limit, query, err := pagination(r)
		if err != nil {
			return nil, err
		}
		const filter = `AND ($2::text='' OR strpos(lower(d.title),lower($2))>0 OR EXISTS (
			SELECT FROM doc_versions v WHERE v.project_id=d.project_id AND v.doc_id=d.id AND v.version=d.version
			AND strpos(lower(v.plain_text),lower($2))>0)) `
		out := api.DocPage{Page: page}
		err = tx.DB().QueryRow(ctx, `SELECT count(*) FROM docs d WHERE d.project_id=$1 AND d.deleted_at IS NULL `+filter, project, query).Scan(&out.Total)
		if err != nil {
			return nil, err
		}
		out.PageCount = (out.Total + limit - 1) / limit
		rows, err := tx.DB().Query(ctx, summarySQL+filter+`ORDER BY lower(d.title),d.id LIMIT $3 OFFSET $4`, project, query, limit, (page-1)*limit)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.DocSummary, error) { return scanPage(row) })
		return out, err
	})
}

func (h handler) summary(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, func(_ context.Context, _ *change.Tx, d api.DocSummary) (any, error) {
		if r.URL.RawQuery != "" {
			return nil, change.Invalid("This page summary does not accept filters.")
		}
		return d, nil
	})
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		out := api.DocDetail{Page: d}
		err := tx.DB().QueryRow(ctx, `SELECT body,plain_text FROM doc_versions WHERE project_id=$1 AND doc_id=$2 AND version=$3`,
			tx.ProjectID, d.Id, d.Version).Scan(&out.Body, &out.PlainText)
		if err != nil {
			return nil, err
		}
		// A chip and an explicit link to the same issue count only once.
		rows, err := tx.DB().Query(ctx, `WITH refs AS (
			SELECT issue_id,bool_or(origin='manual') AS manual,bool_or(origin='embedded') AS embedded
			FROM doc_issue_refs WHERE project_id=$1 AND doc_id=$2 GROUP BY issue_id)
			SELECT i.id,p.key||'-'||i.number,i.title,i.type,i.column_id,coalesce(a.id::text,''),coalesce(a.name,''),
				r.manual,r.embedded,c.category='done'
			FROM refs r JOIN issues i ON i.project_id=$1 AND i.id=r.issue_id AND i.deleted_at IS NULL
			JOIN projects p ON p.id=i.project_id JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
			LEFT JOIN users a ON a.id=i.assignee_id ORDER BY i.number`, tx.ProjectID, d.Id)
		if err != nil {
			return nil, err
		}
		out.Issues, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.DocIssue, error) {
			var link api.DocIssue
			var a api.Person
			i := &link.Issue
			err := row.Scan(&i.Id, &i.Key, &i.Title, &i.Type, &i.ColumnId, &a.Id, &a.Name, &link.Manual, &link.Embedded, &link.Done)
			if a.Id != "" {
				i.Assignee = &a
			}
			return link, err
		})
		return out, err
	})
}

const versionsSQL = ` FROM doc_versions v JOIN users u ON u.id=v.author_id WHERE v.project_id=$1 AND v.doc_id=$2 `
const versionFields = `SELECT v.version,v.title,u.id,u.name,v.created_at,v.restored_from`

func (h handler) versions(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		page, limit, _, err := pagination(r)
		if err != nil {
			return nil, err
		}
		// Versions are contiguous; no need to count or fetch any bodies.
		out := api.DocVersionPage{Page: page, Total: int(d.Version)}
		out.PageCount = (out.Total + limit - 1) / limit
		rows, err := tx.DB().Query(ctx, versionFields+versionsSQL+`ORDER BY v.version DESC LIMIT $3 OFFSET $4`, tx.ProjectID, d.Id, limit, (page-1)*limit)
		if err != nil {
			return nil, err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.DocVersion, error) {
			var v api.DocVersion
			err := row.Scan(&v.Version, &v.Title, &v.Author.Id, &v.Author.Name, &v.CreatedAt, &v.RestoredFrom)
			return v, err
		})
		return out, err
	})
}

func revision(ctx context.Context, tx *change.Tx, id string, version int64) (api.DocRevision, error) {
	var out api.DocRevision
	v := &out.Entry
	err := tx.DB().QueryRow(ctx, versionFields+`,v.body,v.plain_text`+versionsSQL+`AND v.version=$3`, tx.ProjectID, id, version).
		Scan(&v.Version, &v.Title, &v.Author.Id, &v.Author.Name, &v.CreatedAt, &v.RestoredFrom, &out.Body, &out.PlainText)
	return out, err
}

func (h handler) preview(w http.ResponseWriter, r *http.Request) {
	h.read(w, r, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		version := d.Version
		if err == nil && q.Has("version") {
			version, err = strconv.ParseInt(q.Get("version"), 10, 64)
		}
		if err != nil || version < 1 || len(q["version"]) > 1 {
			return nil, change.Invalid("Choose a page version.")
		}
		out, err := revision(ctx, tx, d.Id, version)
		if err != nil {
			return nil, err
		}
		// The live projection contains the current page's links only. Resolve
		// historical chips from the selected body, with today's visibility.
		content, err := richtext.Inspect(out.Body, 100000, true)
		if err != nil {
			return nil, err
		}
		out.Issues = []api.IssueRef{}
		if len(content.Issues) == 0 {
			return out, nil
		}
		rows, err := tx.DB().Query(ctx, `SELECT i.id,p.key||'-'||i.number,i.title,i.type,i.column_id,coalesce(u.id::text,''),coalesce(u.name,'')
		  FROM issues i JOIN projects p ON p.id=i.project_id LEFT JOIN users u ON u.id=i.assignee_id
		  WHERE i.project_id=$1 AND i.id=ANY($2::text[]::uuid[]) AND i.deleted_at IS NULL ORDER BY i.number`, tx.ProjectID, content.Issues)
		if err != nil {
			return nil, err
		}
		out.Issues, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.IssueRef, error) {
			var i api.IssueRef
			var a api.Person
			err := row.Scan(&i.Id, &i.Key, &i.Title, &i.Type, &i.ColumnId, &a.Id, &a.Name)
			if a.Id != "" {
				i.Assignee = &a
			}
			return i, err
		})
		return out, err
	})
}
