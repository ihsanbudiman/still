package issues

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/notify"
)

// Store only forward edges. Canonicalize symmetric pairs too so opposite
// presentations of the same relationship share a single live uniqueness key.
var inverseLink = map[string]string{"blocks": "blocked_by", "duplicates": "duplicated_by", "causes": "caused_by"}

func canonicalLink(issue string, in api.LinkIssueInput) (source, target, kind string, err error) {
	source, target, kind = strings.ToLower(issue), strings.ToLower(in.TargetId), in.Kind
	if !change.ValidID(target) {
		return "", "", "", change.NotFound
	}
	if source == target {
		return "", "", "", change.Invalid("Choose another issue to link.")
	}
	if kind == "relates" {
		if source > target {
			source, target = target, source
		}
		return source, target, kind, nil
	}
	for forward, inverse := range inverseLink {
		switch kind {
		case forward:
			return source, target, forward, nil
		case inverse:
			return target, source, forward, nil
		}
	}
	return "", "", "", change.Invalid("Choose a supported relationship.")
}

const linkProjection = `SELECT l.id,l.kind,l.source_id=$2,i.id,p.key||'-'||i.number,i.title,i.type,i.column_id,
	coalesce(a.id::text,''),coalesce(a.name,'')` + linkFrom

const linkFrom = ` FROM issue_links l JOIN projects p ON p.id=l.project_id
	JOIN issues i ON i.project_id=l.project_id AND i.deleted_at IS NULL
		AND i.id=CASE WHEN l.source_id=$2 THEN l.target_id ELSE l.source_id END
	LEFT JOIN users a ON a.id=i.assignee_id
	WHERE l.project_id=$1 AND l.deleted_at IS NULL AND (l.source_id=$2 OR l.target_id=$2) `

func scanLink(row pgx.CollectableRow) (api.IssueLink, error) {
	var link api.IssueLink
	var forward bool
	var a api.Person
	i := &link.Issue
	err := row.Scan(&link.Id, &link.Kind, &forward, &i.Id, &i.Key, &i.Title, &i.Type, &i.ColumnId, &a.Id, &a.Name)
	if !forward && link.Kind != "relates" {
		link.Kind = inverseLink[link.Kind]
	}
	if a.Id != "" {
		i.Assignee = &a
	}
	return link, err
}

const docLinkFrom = ` FROM doc_issue_refs r JOIN docs d ON d.project_id=r.project_id AND d.id=r.doc_id AND d.deleted_at IS NULL
	WHERE r.project_id=$1 AND r.issue_id=$2 `

func (h handler) links(w http.ResponseWriter, r *http.Request) {
	h.readCollaboration(w, r, func(ctx context.Context, tx *change.Tx, id string) (any, error) {
		page, _, err := collaborationPage(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		out := api.IssueLinks{Page: page.number}
		err = tx.DB().QueryRow(ctx, `SELECT (SELECT count(*)`+linkFrom+`), (SELECT count(DISTINCT d.id)`+docLinkFrom+`)`, tx.ProjectID, id).Scan(&out.IssueCount, &out.DocCount)
		if err != nil {
			return nil, err
		}
		out.PageCount = page.count(max(out.IssueCount, out.DocCount))
		rows, err := tx.DB().Query(ctx, linkProjection+`ORDER BY i.number,l.kind,l.id LIMIT $3 OFFSET $4`, tx.ProjectID, id, page.limit, page.offset)
		if err != nil {
			return nil, err
		}
		out.Issues, err = pgx.CollectRows(rows, scanLink)
		if err != nil {
			return nil, err
		}
		rows, err = tx.DB().Query(ctx, `SELECT d.id,d.title,bool_or(r.origin='manual'),bool_or(r.origin='embedded')`+docLinkFrom+`
			GROUP BY d.id ORDER BY lower(d.title),d.id LIMIT $3 OFFSET $4`, tx.ProjectID, id, page.limit, page.offset)
		if err != nil {
			return nil, err
		}
		out.Docs, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.DocLink, error) {
			var link api.DocLink
			err := row.Scan(&link.Id, &link.Title, &link.Manual, &link.Embedded)
			return link, err
		})
		return out, err
	})
}

type linkState struct{ project, source, target string }

func lookupLink(ctx context.Context, tx *change.Tx, id string, deletion bool) (linkState, error) {
	var link linkState
	if !change.ValidID(id) {
		return link, change.NotFound
	}
	var deleted bool
	err := tx.DB().QueryRow(ctx, `SELECT l.project_id,l.source_id,l.target_id,l.deleted_at IS NOT NULL
		FROM issue_links l JOIN issues a ON a.project_id=l.project_id AND a.id=l.source_id AND a.deleted_at IS NULL
		JOIN issues b ON b.project_id=l.project_id AND b.id=l.target_id AND b.deleted_at IS NULL
		WHERE l.workspace_id=$1 AND l.id=$2`, tx.Actor.WorkspaceID, id).Scan(&link.project, &link.source, &link.target, &deleted)
	if err != nil {
		return link, err
	}
	if tx.ProjectID != "" && link.project != tx.ProjectID {
		return link, change.NotFound
	}
	if deleted {
		if !deletion {
			return link, change.NotFound
		}
		err = resolveTombstone(ctx, tx, link.project)
	}
	return link, err
}

func linkActivity(ctx context.Context, tx *change.Tx, source, target, action string) error {
	if err := recordActivity(ctx, tx, source, action); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, target, action); err != nil {
		return err
	}
	event := notify.Event{IssueID: source, AlsoWatchID: target, Kind: "link", Watch: true}
	return notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event)
}

func (h handler) linkIssue(w http.ResponseWriter, r *http.Request) {
	var in api.LinkIssueInput
	issue := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusCreated, Permission: "link.write", Resolve: resolveIssue(issue),
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			var saved api.IssueLink
			if err := json.Unmarshal(data, &saved); err != nil {
				return err
			}
			_, err := lookupLink(ctx, tx, saved.Id, false)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			source, target, kind, err := canonicalLink(issue, in)
			if err != nil {
				return nil, err
			}
			if err := requireLive(ctx, tx, []string{source, target}); err != nil {
				return nil, err
			}
			var id string
			err = tx.DB().QueryRow(ctx, `INSERT INTO issue_links(workspace_id,project_id,source_id,target_id,kind,created_by)
				VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, tx.Actor.WorkspaceID, tx.ProjectID, source, target, kind, tx.Actor.UserID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, change.Conflict("duplicate_link", "These issues already have that relationship.")
			}
			if err != nil {
				return nil, err
			}
			if err := linkActivity(ctx, tx, source, target, "link.create"); err != nil {
				return nil, err
			}
			rows, err := tx.DB().Query(ctx, linkProjection+`AND l.id=$3`, tx.ProjectID, issue, id)
			if err != nil {
				return nil, err
			}
			return pgx.CollectExactlyOneRow(rows, scanLink)
		},
	})
}

// editLink changes how two issues relate without replacing the link itself.
func (h handler) editLink(w http.ResponseWriter, r *http.Request) {
	var in api.EditLinkInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusOK, Permission: "link.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			link, err := lookupLink(ctx, tx, id, false)
			return link.project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := lookupLink(ctx, tx, id, false)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			link, err := lookupLink(ctx, tx, id, false)
			if err != nil {
				return nil, err
			}
			issue, other := strings.ToLower(in.IssueId), link.target
			if issue == link.target {
				other = link.source
			} else if issue != link.source {
				return nil, change.NotFound
			}
			saved := func() (api.IssueLink, error) {
				rows, err := tx.DB().Query(ctx, linkProjection+`AND l.id=$3`, tx.ProjectID, issue, id)
				if err != nil {
					return api.IssueLink{}, err
				}
				return pgx.CollectExactlyOneRow(rows, scanLink)
			}
			source, target, kind, err := canonicalLink(issue, api.LinkIssueInput{TargetId: other, Kind: in.Kind})
			if err != nil {
				return nil, err
			}
			current, err := saved()
			if err != nil {
				return nil, err
			}
			if current.Kind != in.Expected {
				return nil, change.Conflict("version_conflict", "This relationship changed. Refresh and try again.")
			}
			if current.Kind == in.Kind {
				return current, nil
			}
			tag, err := tx.DB().Exec(ctx, `UPDATE issue_links l SET source_id=$3,target_id=$4,kind=$5
				WHERE l.project_id=$1 AND l.id=$2 AND NOT EXISTS (SELECT FROM issue_links o WHERE o.project_id=$1
					AND o.source_id=$3 AND o.target_id=$4 AND o.kind=$5 AND o.deleted_at IS NULL)`, tx.ProjectID, id, source, target, kind)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, change.Conflict("duplicate_link", "These issues already have that relationship.")
			}
			// Watchers heard about the link itself. A new label is only history.
			for _, linked := range []string{source, target} {
				if err := recordActivity(ctx, tx, linked, "link.update"); err != nil {
					return nil, err
				}
			}
			return saved()
		},
	})
}

func (h handler) unlinkIssue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusOK, Permission: "link.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			link, err := lookupLink(ctx, tx, id, true)
			return link.project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := lookupLink(ctx, tx, id, true)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			link, err := lookupLink(ctx, tx, id, false)
			if err != nil {
				return nil, err
			}
			if _, err := tx.DB().Exec(ctx, `UPDATE issue_links SET deleted_at=statement_timestamp() WHERE project_id=$1 AND id=$2`, tx.ProjectID, id); err != nil {
				return nil, err
			}
			return api.BatchResult{AffectedCount: 1}, linkActivity(ctx, tx, link.source, link.target, "link.delete")
		},
	})
}

func (h handler) linkDoc(w http.ResponseWriter, r *http.Request) {
	var in api.LinkDocInput
	issue := r.PathValue("id")
	check := func(ctx context.Context, tx *change.Tx) (string, error) {
		if err := requireLive(ctx, tx, []string{issue}); err != nil {
			return "", err
		}
		return (discussion{doc: in.DocId}).live(ctx, tx)
	}
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusOK, Permission: "link.write", Resolve: resolveIssue(issue),
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, err := check(ctx, tx)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			owner, err := check(ctx, tx)
			if err != nil {
				return nil, err
			}
			action := "link.delete"
			query := `DELETE FROM doc_issue_refs WHERE project_id=$1 AND issue_id=$2 AND doc_id=$3 AND origin='manual'`
			if in.Linked {
				action = "link.create"
				query = `INSERT INTO doc_issue_refs(project_id,issue_id,doc_id,origin) VALUES ($1,$2,$3,'manual') ON CONFLICT DO NOTHING`
			}
			tag, err := tx.DB().Exec(ctx, query, tx.ProjectID, issue, in.DocId)
			if err != nil || tag.RowsAffected() == 0 {
				return api.BatchResult{}, err
			}
			if err := recordActivity(ctx, tx, issue, action); err != nil {
				return nil, err
			}
			event := notify.Event{IssueID: issue, Kind: "link", OwnerID: owner, Watch: true}
			return api.BatchResult{AffectedCount: 1}, notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event)
		},
	})
}
