package docs

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
	"still/internal/notify"
	"still/internal/projects"
)

func staleDoc() error {
	return change.Conflict("stale_doc", "This page has changed. Review the latest version before saving.")
}

// Replays return the original receipt, not a fresh summary. Check every page
// identified by the receipt even if it was moved or removed in the meantime.
func replaySummary(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
	var saved api.DocSummary
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if _, err := live(ctx, tx, saved.Id); err != nil {
		return err
	}
	if saved.ParentId != nil {
		_, err := live(ctx, tx, *saved.ParentId)
		return err
	}
	return nil
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	var in api.CreateDocInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Nullable: []string{"parentId", "body.*"}, Status: http.StatusCreated,
		Permission: "doc.write", Resolve: projects.ResolveByKey(r.PathValue("key")), CheckReplay: replaySummary,
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			if err := checkParent(ctx, tx, "", in.ParentId); err != nil {
				return nil, err
			}
			return publish(ctx, tx, api.DocSummary{Title: in.Title, ParentId: in.ParentId}, in.Body, collab.Target{}, nil)
		},
	})
}

type pageChange func(context.Context, *change.Tx, api.DocSummary) (any, error)

// Re-read the live page under the project lock. Parent changes compare the
// old parent separately; they must never invalidate a pending content save.
func (h handler) mutate(w http.ResponseWriter, r *http.Request, m change.Mutation, expected *int64, apply pageChange) {
	id := r.PathValue("id")
	m.Permission, m.Resolve = "doc.write", resolveDoc(id)
	m.Apply = func(ctx context.Context, tx *change.Tx) (any, error) {
		d, err := live(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if expected != nil {
			if *expected < 1 {
				return nil, change.Invalid("Provide the current page version.")
			}
			if *expected != d.Version {
				return nil, staleDoc()
			}
		}
		return apply(ctx, tx, d)
	}
	change.Write(w, r, h.pool, m)
}

func (h handler) save(w http.ResponseWriter, r *http.Request) {
	var in api.SaveDocInput
	m := change.Mutation{Input: &in, Status: http.StatusOK, Nullable: []string{"body.*"}, CheckReplay: replaySummary}
	h.mutate(w, r, m, &in.ExpectedVersion, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		var previous api.RichText
		err := tx.DB().QueryRow(ctx, `SELECT body FROM doc_versions WHERE project_id=$1 AND doc_id=$2 AND version=$3`,
			tx.ProjectID, d.Id, d.Version).Scan(&previous)
		if err != nil {
			return nil, err
		}
		d.Title = in.Title
		return publish(ctx, tx, d, in.Body, collab.Target{DocID: d.Id, Previous: previous}, nil)
	})
}

func (h handler) duplicate(w http.ResponseWriter, r *http.Request) {
	var in api.ExpectedVersion
	m := change.Mutation{
		Input: &in, Status: http.StatusCreated,
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			if _, err := live(ctx, tx, r.PathValue("id")); err != nil {
				return err
			}
			return replaySummary(ctx, tx, data)
		},
	}
	h.mutate(w, r, m, &in.ExpectedVersion, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		source, err := revision(ctx, tx, d.Id, d.Version)
		if err != nil {
			return nil, err
		}
		const suffix = " (copy)"
		title := []rune(d.Title)
		copyPage := api.DocSummary{Title: string(title[:min(len(title), 200-len(suffix))]) + suffix, ParentId: d.ParentId}
		return publish(ctx, tx, copyPage, source.Body, collab.Target{DocID: d.Id, Previous: source.Body}, nil)
	})
}

func (h handler) restore(w http.ResponseWriter, r *http.Request) {
	var in api.RestoreDocInput
	m := change.Mutation{Input: &in, Status: http.StatusOK, CheckReplay: replaySummary}
	h.mutate(w, r, m, &in.ExpectedVersion, func(ctx context.Context, tx *change.Tx, d api.DocSummary) (any, error) {
		if in.SourceVersion < 1 || in.SourceVersion >= d.Version {
			return nil, change.Invalid("Choose an older version of this page.")
		}
		source, err := revision(ctx, tx, d.Id, in.SourceVersion)
		if err != nil {
			return nil, err
		}
		d.Title = source.Entry.Title
		return publish(ctx, tx, d, source.Body, collab.Target{DocID: d.Id, Previous: source.Body}, &in.SourceVersion)
	})
}

// A new page and every explicit save publish exactly one immutable snapshot.
// For a duplicate, validate references against the source but bind the new ID.
func publish(ctx context.Context, tx *change.Tx, d api.DocSummary, body api.RichText, target collab.Target, restored *int64) (api.DocSummary, error) {
	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" || utf8.RuneCountInString(d.Title) > 200 || strings.IndexFunc(d.Title, unicode.IsControl) >= 0 {
		return d, change.Invalid("Enter a page title of 1–200 characters without control characters.")
	}
	target.Document = true
	content, err := collab.Validate(ctx, tx, body, 100000, target)
	if err != nil {
		return d, err
	}
	if d.Id == "" {
		err = tx.DB().QueryRow(ctx, `INSERT INTO docs(workspace_id,project_id,title,parent_id,created_by,updated_by)
			VALUES ($1,$2,$3,$4,$5,$5) RETURNING id,version`, tx.Actor.WorkspaceID, tx.ProjectID, d.Title, d.ParentId, tx.Actor.UserID).
			Scan(&d.Id, &d.Version)
	} else {
		err = tx.DB().QueryRow(ctx, `UPDATE docs SET title=$3,updated_by=$4,updated_at=statement_timestamp(),version=version+1
			WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL RETURNING version`, tx.ProjectID, d.Id, d.Title, tx.Actor.UserID).Scan(&d.Version)
	}
	if err != nil {
		return d, err
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO doc_versions(workspace_id,project_id,doc_id,version,title,body,plain_text,author_id,restored_from)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, tx.Actor.WorkspaceID, tx.ProjectID, d.Id, d.Version, d.Title, body, content.Text, tx.Actor.UserID, restored)
	if err != nil {
		return d, err
	}
	if err := collab.BindImages(ctx, tx, content.Attachments(), collab.Binding{DocID: d.Id, Version: d.Version}); err != nil {
		return d, err
	}
	if _, err := tx.DB().Exec(ctx, `DELETE FROM doc_issue_refs WHERE project_id=$1 AND doc_id=$2 AND origin='embedded'`, tx.ProjectID, d.Id); err != nil {
		return d, err
	}
	if len(content.Issues) > 0 {
		// Validate rejects new hidden chips. Keep retained bindings so both live
		// projections can show them again if the issue is restored.
		_, err = tx.DB().Exec(ctx, `INSERT INTO doc_issue_refs(project_id,doc_id,issue_id,origin)
			SELECT i.project_id,$2,i.id,'embedded' FROM issues i
			WHERE i.project_id=$1 AND i.id=ANY($3::text[]::uuid[])`, tx.ProjectID, d.Id, content.Issues)
		if err != nil {
			return d, err
		}
	}
	if err := notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, notify.Event{
		DocID: d.Id, Kind: "doc", OwnerID: d.Creator.Id, Mentions: collab.NewMentions(target.Previous, content.Mentions),
	}); err != nil {
		return d, err
	}
	return live(ctx, tx, d.Id)
}
