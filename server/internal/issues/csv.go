package issues

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
	"still/internal/projects"
)

func RegisterCSV(mux *http.ServeMux, pool *pgxpool.Pool) {
	h := handler{pool: pool}
	const path = "POST /api/v1/projects/{key}/csv/"
	mux.HandleFunc(path+"preview", auth.Require(pool, h.csvImport(false)))
	mux.HandleFunc(path+"apply", auth.Require(pool, h.csvImport(true)))
	mux.HandleFunc(path+"export-preview", auth.Require(pool, h.csvExport(false)))
	mux.HandleFunc(path+"export", auth.Require(pool, h.csvExport(true)))
}

func csvAccess(ctx context.Context, tx *change.Tx, key, permission string) error {
	id, err := projects.ResolveByKey(key)(ctx, tx)
	if err != nil {
		return err
	}
	tx.ProjectID = id
	return tx.Check(ctx, id, permission)
}

// Newline-delimited JSON values keep the identity independent of request JSON
// whitespace and object key order. Neither file contents nor samples are saved.
func csvDigest(values ...any) string {
	h := sha256.New()
	e := json.NewEncoder(h)
	for _, value := range values {
		if err := e.Encode(value); err != nil {
			panic(err)
		} // internal JSON-only types
	}
	return hex.EncodeToString(h.Sum(nil))
}

var staleCSV = change.Conflict("stale_preview", "The project, file or selection changed. Preview again before confirming.")

func (h handler) csvImport(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := strings.ToUpper(r.PathValue("key"))
		// Do not hold a transaction or take a project lock during upload,
		// CSV parsing, or expansion of plain text into rich documents.
		_, err := change.ReadValue(r.Context(), h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
			return nil, csvAccess(ctx, tx, key, "csv.import")
		})
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		var in api.CsvApplyInput
		if apply {
			if !httpx.Decode(w, r, &in) {
				return
			}
		} else if !httpx.Decode(w, r, &in.File) {
			return
		}
		plan, err := parseCSV(key, in.File, apply)
		if err != nil {
			change.Respond(w, 0, nil, err)
			return
		}
		if !apply {
			change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
				if err := csvAccess(ctx, tx, key, "csv.import"); err != nil {
					return nil, err
				}
				if err := plan.resolve(ctx, tx, in.File.Statuses); err != nil {
					return nil, err
				}
				return plan.CsvPreview, nil
			})
			return
		}
		if len(in.PreviewId) != sha256.Size*2 || in.ExpectedRevision < 1 || plan.Errors > 0 {
			change.Respond(w, 0, nil, change.Invalid("Confirm a valid CSV preview with no errors."))
			return
		}
		change.WritePrepared(w, r, h.pool, change.Mutation{
			Input:      csvDigest(plan.fileHash, in.File.Fields, in.File.Statuses, in.ExpectedRevision, in.PreviewId),
			Permission: "csv.import", Status: http.StatusOK, Resolve: projects.ResolveByKey(key),
			Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
				if err := plan.resolve(ctx, tx, in.File.Statuses); err != nil {
					return nil, err
				}
				if plan.Revision != in.ExpectedRevision || plan.Errors != 0 || plan.PreviewId != in.PreviewId {
					return nil, staleCSV
				}
				if err := plan.insert(ctx, tx); err != nil {
					return nil, err
				}
				return api.CsvApplied{Counts: plan.Counts}, nil
			},
		})
	}
}
