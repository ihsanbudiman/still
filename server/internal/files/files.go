package files

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/notify"
	"still/internal/store"
)

type handler struct {
	pool      *pgxpool.Pool
	store     Store
	transfers chan struct{}
}

func Register(mux *http.ServeMux, pool *pgxpool.Pool, store Store) {
	h := handler{pool: pool, store: store, transfers: make(chan struct{}, 4)}
	for _, parent := range []string{"issues", "docs"} {
		path := "/api/v1/" + parent + "/{id}/attachments"
		mux.HandleFunc("GET "+path, auth.Require(pool, h.list))
		mux.HandleFunc("POST "+path, auth.Require(pool, transferRoute(h.upload)))
	}
	mux.HandleFunc("GET /api/v1/attachments/{id}/content", auth.Require(pool, transferRoute(h.download)))
	mux.HandleFunc("DELETE /api/v1/attachments/{id}", auth.Require(pool, h.remove))
}

const transferTimeout = 2 * time.Minute

// The server's normal 30s write timeout includes reading the request and
// waiting for storage. Budget one transfer for each leg plus setup time.
func transferRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		deadline := start.Add(2*transferTimeout + 30*time.Second)
		controller := http.NewResponseController(w)
		// ResponseController follows Unwrap; in-memory recorders have no deadlines.
		if err := controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			change.Respond(w, 0, nil, err)
			return
		}
		if r.Method == http.MethodPost {
			if err := controller.SetReadDeadline(deadline.Add(-transferTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				change.Respond(w, 0, nil, err)
				return
			}
		}
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

func unavailable(w http.ResponseWriter) {
	httpx.Error(w, http.StatusServiceUnavailable, "storage_unavailable", "Private file storage is unavailable. Try again later.")
}

// Bound memory used by concurrent validations and downloads. Wait without
// holding a connection so image-heavy pages do not lose requests to a burst.
func (h handler) acquire(ctx context.Context) bool {
	select {
	case h.transfers <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (h handler) release() { <-h.transfers }

type target struct{ issue, doc string }

func parent(r *http.Request) target {
	if strings.Contains(r.Pattern, "/api/v1/docs/") {
		return target{doc: r.PathValue("id")}
	}
	return target{issue: r.PathValue("id")}
}

func (p target) resolve(ctx context.Context, tx *change.Tx) (string, error) {
	id := p.issue
	query := `SELECT project_id FROM issues WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`
	if p.doc != "" {
		id = p.doc
		query = `SELECT project_id FROM docs WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`
	}
	if !change.ValidID(id) {
		return "", change.NotFound
	}
	var project string
	err := tx.DB().QueryRow(ctx, query, tx.Actor.WorkspaceID, id).Scan(&project)
	return project, err
}

func (p target) activity(ctx context.Context, tx *change.Tx, action string) error {
	e := notify.Event{IssueID: p.issue, DocID: p.doc, Kind: "attachment", Watch: p.issue != ""}
	if p.issue != "" {
		before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: p.issue})
		if err != nil {
			return err
		}
		after := before
		err = tx.DB().QueryRow(ctx, `UPDATE issues SET updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 RETURNING updated_at`, tx.ProjectID, p.issue).Scan(&after.UpdatedAt)
		if err != nil {
			return err
		}
		if err := tx.Record(ctx, "api", action, change.Transition{Before: &before, After: after}); err != nil {
			return err
		}
	} else {
		if err := tx.DB().QueryRow(ctx, `SELECT created_by FROM docs WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL`, tx.ProjectID, p.doc).Scan(&e.OwnerID); err != nil {
			return err
		}
	}
	return notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, e)
}

const projection = `a.id,a.name,a.media_type,a.size,a.image,a.created_at,u.id,u.name`

func scan(row pgx.Row) (api.Attachment, error) {
	var a api.Attachment
	err := row.Scan(&a.Id, &a.Name, &a.MediaType, &a.Size, &a.Image, &a.CreatedAt, &a.Author.Id, &a.Author.Name)
	return a, err
}

func pageNumber(q url.Values, key string, def, max int) (int, error) {
	if !q.Has(key) {
		return def, nil
	}
	n, err := strconv.Atoi(q.Get(key))
	if err != nil || len(q[key]) != 1 || n < 1 || n > max {
		return 0, change.Invalid("Use a valid page and page size.")
	}
	return n, nil
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	p := parent(r)
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := p.resolve(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "project.read"); err != nil {
			return nil, err
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return nil, change.Invalid("Use a valid page and page size.")
		}
		page, err := pageNumber(q, "page", 1, 1_000_000)
		if err != nil {
			return nil, err
		}
		limit, err := pageNumber(q, "limit", 50, 100)
		if err != nil {
			return nil, err
		}
		out := api.AttachmentPage{Items: []api.Attachment{}, Page: page}
		const from = ` FROM attachments a JOIN users u ON u.id=a.author_id WHERE a.project_id=$1 AND a.state='ready'
			AND (a.issue_id=nullif($2::text,'')::uuid OR a.doc_id=nullif($3::text,'')::uuid)`
		if err := tx.DB().QueryRow(ctx, `SELECT count(*)`+from, project, p.issue, p.doc).Scan(&out.Total); err != nil {
			return nil, err
		}
		out.PageCount = (out.Total + limit - 1) / limit
		rows, err := tx.DB().Query(ctx, `SELECT `+projection+from+` ORDER BY a.created_at DESC,a.id DESC LIMIT $4 OFFSET $5`, project, p.issue, p.doc, limit, (page-1)*limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scan(rows)
			if err != nil {
				return nil, err
			}
			out.Items = append(out.Items, a)
		}
		return out, rows.Err()
	})
}
