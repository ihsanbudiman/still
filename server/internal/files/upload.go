package files

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/idempotency"
)

const transferTimeout = 2 * time.Minute

func (h handler) upload(w http.ResponseWriter, r *http.Request) {
	p, ctx := parent(r), r.Context()
	// Authentication, project access and key syntax precede any body reads.
	var committed bool
	value, err := change.ReadValue(ctx, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := p.resolve(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := tx.Check(ctx, project, "file.write"); err != nil {
			return nil, err
		}
		if _, err := idempotency.New(r, nil); err != nil {
			return nil, err
		}
		err = tx.DB().QueryRow(ctx, `SELECT EXISTS (SELECT FROM idempotency_keys WHERE workspace_id=$1 AND user_id=$2 AND key=$3 AND status IS NOT NULL)`, tx.Actor.WorkspaceID, tx.Actor.UserID, r.Header.Get("Idempotency-Key")).Scan(&committed)
		return project, err
	})
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}
	if !committed && h.store == nil {
		unavailable(w)
		return
	}
	if !h.acquire(ctx) {
		return
	}
	defer h.release()
	meta, data, err := readFile(w, r)
	if errors.Is(err, tooLarge) {
		httpx.Error(w, 413, "file_too_large", "Choose a file no larger than 25 MiB.")
		return
	}
	if err != nil {
		change.Respond(w, 0, nil, err)
		return
	}

	// A committed key needs neither a new stage nor an available object store.
	// WritePrepared still checks its digest, permissions and the published file.
	actor := auth.Actor(ctx)
	var stage string
	if !committed {
		key := "attachments/" + rand.Text()
		err = h.pool.QueryRow(ctx, `INSERT INTO attachments
		(workspace_id,project_id,issue_id,doc_id,author_id,name,media_type,size,image,digest,object_key)
		VALUES ($1,$2,nullif($3::text,'')::uuid,nullif($4::text,'')::uuid,$5,$6,$7,$8,$9,$10,$11)
		RETURNING id`, actor.WorkspaceID, value.(string), p.issue, p.doc, actor.UserID, meta.Name, meta.MediaType, meta.Size, meta.Image, meta.Digest[:], key).Scan(&stage)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		// The one-hour stage survives process death and uncertain PUT results.
		// A late or losing writer cannot publish a claimed stage.
		transfer, cancel := context.WithTimeout(ctx, transferTimeout)
		err := h.store.Put(transfer, key, data)
		cancel()
		if err != nil {
			unavailable(w)
			return
		}
	}
	change.WritePrepared(w, r, h.pool, change.Mutation{
		Input: meta, Status: http.StatusCreated, Permission: "file.write", Resolve: p.resolve,
		CheckReplay: func(ctx context.Context, tx *change.Tx, response json.RawMessage) error {
			var saved api.Attachment
			if err := json.Unmarshal(response, &saved); err != nil {
				return err
			}
			return tx.DB().QueryRow(ctx, `SELECT 1 FROM attachments a WHERE a.project_id=$1 AND a.id=$2 AND a.state='ready'
				AND (a.issue_id=nullif($3::text,'')::uuid OR a.doc_id=nullif($4::text,'')::uuid) AND `+ownerLive,
				tx.ProjectID, saved.Id, p.issue, p.doc).Scan(new(int))
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if stage == "" {
				return nil, change.Conflict("retry_expired", "Retry the upload.")
			}
			// Revalidate the parent in the statement publishing the stage, after
			// WritePrepared acquired the project lock and rechecked file.write.
			a, err := scan(tx.DB().QueryRow(ctx, `UPDATE attachments a SET state='ready',cleanup_at=NULL,created_at=statement_timestamp()
				FROM users u WHERE a.project_id=$1 AND a.id=$2 AND a.author_id=$3 AND u.id=a.author_id
				AND a.state='staged' AND a.attempts=0 AND a.cleanup_at>statement_timestamp() AND `+ownerLive+` RETURNING `+projection,
				tx.ProjectID, stage, actor.UserID))
			if err != nil {
				return nil, err
			}
			return a, p.activity(ctx, tx, "attachment.create")
		},
	})
}
