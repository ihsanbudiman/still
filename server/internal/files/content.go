package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"

	"still/internal/api"
	"still/internal/change"
)

const ownerLive = `(
	EXISTS (SELECT FROM issues i WHERE i.project_id=a.project_id AND i.id=a.issue_id AND i.deleted_at IS NULL) OR
	EXISTS (SELECT FROM docs d WHERE d.project_id=a.project_id AND d.id=a.doc_id AND d.deleted_at IS NULL))`

// A duplicate can retain the same private image. Only a live, bound target in
// the same project can substitute for a removed parent, never a bare file ID.
const retainedLive = `(a.image AND EXISTS (
	SELECT FROM attachment_refs r
	LEFT JOIN comments c ON c.project_id=r.project_id AND c.id=r.comment_id AND c.deleted_at IS NULL
	LEFT JOIN issues i ON i.project_id=r.project_id AND i.id=coalesce(r.issue_id,c.issue_id) AND i.deleted_at IS NULL
	LEFT JOIN docs d ON d.project_id=r.project_id AND d.id=coalesce(r.doc_id,c.doc_id) AND d.deleted_at IS NULL
	WHERE r.project_id=a.project_id AND r.attachment_id=a.id AND (i.id IS NOT NULL OR d.id IS NOT NULL)))`

type object struct {
	key, name, kind string
	image           bool
	size            int64
	digest          []byte
}

func (h handler) lookup(ctx context.Context, id string) (object, error) {
	var file object
	if !change.ValidID(id) {
		return file, change.NotFound
	}
	_, err := change.ReadValue(ctx, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		var project string
		err := tx.DB().QueryRow(ctx, `SELECT a.project_id,a.object_key,a.name,a.media_type,a.image,a.size,a.digest FROM attachments a
			WHERE a.workspace_id=$1 AND a.id=$2 AND a.state='ready' AND (`+ownerLive+` OR `+retainedLive+`)`, tx.Actor.WorkspaceID, id).
			Scan(&project, &file.key, &file.name, &file.kind, &file.image, &file.size, &file.digest)
		if err != nil {
			return nil, err
		}
		return nil, tx.Check(ctx, project, "project.read")
	})
	return file, err
}

func (h handler) download(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	file, err := h.lookup(ctx, id)
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	if h.store == nil {
		unavailable(w)
		return
	}
	if !h.acquire(ctx) {
		return
	}
	defer h.release()
	transfer, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	body, err := h.store.Get(transfer, file.key)
	if err != nil {
		unavailable(w)
		return
	}
	// Never start a successful response for a truncated or substituted object.
	var data []byte
	if r.Method != http.MethodHead {
		data = make([]byte, file.size)
		_, err = io.ReadFull(body, data)
		sum := sha256.Sum256(data)
		if err != nil || !bytes.Equal(sum[:], file.digest) {
			body.Close()
			unavailable(w)
			return
		}
	}
	body.Close()
	// Membership, references or the file itself can disappear during GET.
	if _, err := h.lookup(ctx, id); err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	disposition := "attachment"
	if file.image && (file.kind == "image/png" || file.kind == "image/jpeg") && r.URL.Query().Get("inline") == "true" {
		disposition = "inline"
	}
	headers := w.Header()
	headers.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.name}))
	headers.Set("Content-Type", file.kind)
	headers.Set("Content-Length", strconv.FormatInt(file.size, 10))
	headers.Set("Cache-Control", "no-store")
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; sandbox")
	headers.Set("Cross-Origin-Resource-Policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// The original uploader still needs file.write. Check moderation against
	// current membership, not the session's role at request start.
	check := func(ctx context.Context, tx *change.Tx, replay bool) (target, error) {
		var p target
		var author, state string
		err := tx.DB().QueryRow(ctx, `SELECT coalesce(a.issue_id::text,''),coalesce(a.doc_id::text,''),a.author_id,a.state FROM attachments a
			WHERE a.project_id=$1 AND a.id=$2 AND `+ownerLive, tx.ProjectID, id).Scan(&p.issue, &p.doc, &author, &state)
		if err != nil {
			return p, err
		}
		if (!replay && state != "ready") || (replay && state != "deleting" && state != "deleted") {
			return p, change.NotFound
		}
		if author != tx.Actor.UserID {
			return p, tx.Check(ctx, tx.ProjectID, "workspace.admin")
		}
		return p, nil
	}
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusOK, Permission: "file.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			if !change.ValidID(id) {
				return "", change.NotFound
			}
			var project, state string
			err := tx.DB().QueryRow(ctx, `SELECT a.project_id,a.state FROM attachments a WHERE a.workspace_id=$1 AND a.id=$2 AND a.state<>'staged' AND `+ownerLive, tx.Actor.WorkspaceID, id).Scan(&project, &state)
			if err == nil && state != "ready" {
				ok, err := tx.DeleteReplay(ctx, project)
				if err != nil {
					return "", err
				}
				if !ok {
					return "", change.NotFound
				}
			}
			return project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := check(ctx, tx, true)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			p, err := check(ctx, tx, false)
			if err != nil {
				return nil, err
			}
			tag, err := tx.DB().Exec(ctx, `UPDATE attachments a SET state='deleting',cleanup_at=statement_timestamp()
				WHERE a.project_id=$1 AND a.id=$2 AND a.state='ready' AND `+unreferenced, tx.ProjectID, id)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, change.Conflict("attachment_in_use", "This file is still referenced.")
			}
			return api.BatchResult{AffectedCount: 1}, p.activity(ctx, tx, "attachment.delete")
		},
	})
}
