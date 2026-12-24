package docs

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
)

// Characters saved on each side of a selection to find it again after edits.
const anchorContext = 64

// CreateAnchor runs after the collaboration handler inserts the root, in the
// same project-locked transaction. The comment is the only new editable data.
func CreateAnchor(ctx context.Context, tx *change.Tx, docID, commentID string, in api.InlineCommentInput) error {
	if err := tx.Check(ctx, tx.ProjectID, "comment.write"); err != nil {
		return err
	}
	var version int64
	var text string
	err := tx.DB().QueryRow(ctx, `SELECT d.version,v.plain_text FROM docs d
		JOIN doc_versions v ON v.project_id=d.project_id AND v.doc_id=d.id AND v.version=d.version
		JOIN comments c ON c.project_id=d.project_id AND c.doc_id=d.id AND c.id=$3
		WHERE d.project_id=$1 AND d.id=$2 AND d.deleted_at IS NULL AND c.author_id=$4
		AND c.deleted_at IS NULL AND c.parent_id IS NULL`, tx.ProjectID, docID, commentID, tx.Actor.UserID).Scan(&version, &text)
	if err != nil {
		return err
	}
	if in.SourceVersion < 1 {
		return change.Invalid("Provide the selected page version.")
	}
	if in.SourceVersion != version {
		return staleDoc()
	}
	chars := []rune(text)
	if in.Start < 0 || in.End <= in.Start || in.End > len(chars) || in.End-in.Start > 2048 || string(chars[in.Start:in.End]) != in.Quote {
		return change.Invalid("Select 1–2048 characters from the saved page.")
	}
	prefix := string(chars[max(0, in.Start-anchorContext):in.Start])
	suffix := string(chars[in.End:min(len(chars), in.End+anchorContext)])
	if !strings.HasSuffix(prefix, in.Prefix) || !strings.HasPrefix(suffix, in.Suffix) {
		return change.Invalid("The selection context does not match the saved page.")
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO comment_anchors(project_id,workspace_id,doc_id,comment_id,source_version,
		start_offset,end_offset,quote,prefix,suffix) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		tx.ProjectID, tx.Actor.WorkspaceID, docID, commentID, version, in.Start, in.End, in.Quote, prefix, suffix)
	return err
}

// LoadAnchors projects selectors for one bounded page of comments. Read the
// current text just once, never persisting placements or moving other anchors.
func LoadAnchors(ctx context.Context, tx *change.Tx, docID string, items []api.IssueComment) error {
	if len(items) == 0 {
		return nil
	}
	if err := tx.Check(ctx, tx.ProjectID, "project.read"); err != nil {
		return err
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].Id
	}
	rows, err := tx.DB().Query(ctx, `SELECT a.comment_id,a.source_version,a.start_offset,a.end_offset,a.quote,
		a.prefix,a.suffix,a.resolved_at IS NOT NULL,coalesce(u.id::text,''),coalesce(u.name,'')
		FROM comment_anchors a LEFT JOIN users u ON u.id=a.resolved_by
		WHERE a.project_id=$1 AND a.doc_id=$2 AND a.comment_id=ANY($3::text[]::uuid[])`, tx.ProjectID, docID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	anchors := make(map[string]*api.CommentAnchor)
	for rows.Next() {
		var id string
		var a api.CommentAnchor
		var by api.Person
		if err := rows.Scan(&id, &a.SourceVersion, &a.Start, &a.End, &a.Quote, &a.Prefix, &a.Suffix, &a.Resolved, &by.Id, &by.Name); err != nil {
			return err
		}
		if a.Resolved {
			a.ResolvedBy = &by
		}
		anchors[id] = &a
	}
	if err := rows.Err(); err != nil || len(anchors) == 0 {
		return err
	}
	var version int64
	var text string
	err = tx.DB().QueryRow(ctx, `SELECT d.version,v.plain_text FROM docs d
		JOIN doc_versions v ON v.project_id=d.project_id AND v.doc_id=d.id AND v.version=d.version
		WHERE d.project_id=$1 AND d.id=$2 AND d.deleted_at IS NULL`, tx.ProjectID, docID).Scan(&version, &text)
	if err != nil {
		return err
	}
	for i := range items {
		if a := anchors[items[i].Id]; a != nil {
			place(a, version, text)
			items[i].Anchor = a
		}
	}
	return nil
}

// On the source version, offsets disambiguate even identical selections.
// Later, the quote and the text saved around it must point to one place.
func place(a *api.CommentAnchor, version int64, text string) {
	a.PlacementVersion = version
	start, end := a.Start, a.End
	if version != a.SourceVersion {
		from, to, ok := locate(a.Prefix, a.Quote, a.Suffix, text)
		if !ok {
			return
		}
		start = utf8.RuneCountInString(text[:from])
		end = start + utf8.RuneCountInString(text[from:to])
	}
	a.CurrentStart, a.CurrentEnd = &start, &end
}

// The repeat of a quote whose surroundings fit best must beat every other
// repeat by this many characters. A near tie is left unplaced.
const clearMatch = 3

// locate returns the byte range of a selection in a later version. An edit
// inside the selection comes first: the same words may now occur only
// somewhere else on the page.
func locate(prefix, quote, suffix, text string) (int, int, bool) {
	if from, to, ok := edited(prefix, quote, suffix, text); ok {
		return from, to, true
	}
	best, second, at := -1, -1, -1
	for from := 0; ; {
		// Step by one character to include overlapping repeats ("aa" in "aaa").
		i := strings.Index(text[from:], quote)
		if i < 0 {
			break
		}
		pos := from + i
		fit := commonEnd(text[:pos], prefix) + commonStart(text[pos+len(quote):], suffix)
		if fit > best {
			best, second, at = fit, best, pos
		} else {
			second = max(second, fit)
		}
		_, size := utf8.DecodeRuneInString(text[pos:])
		from = pos + size
	}
	if at < 0 || second >= 0 && best-second < clearMatch {
		return 0, 0, false
	}
	return at, at + len(quote), true
}

// edited finds the text between unchanged surroundings, if at least half of
// the selection survives there. Context shorter than its limit reached the
// start or end of the page and has to do so again.
func edited(prefix, quote, suffix, text string) (int, int, bool) {
	if prefix == "" && suffix == "" {
		return 0, 0, false
	}
	from := 0
	if utf8.RuneCountInString(prefix) < anchorContext {
		if !strings.HasPrefix(text, prefix) {
			return 0, 0, false
		}
	} else if from = strings.Index(text, prefix); from < 0 || from != strings.LastIndex(text, prefix) {
		return 0, 0, false
	}
	from += len(prefix)
	to := len(text) - len(suffix)
	if utf8.RuneCountInString(suffix) < anchorContext {
		if to < from || !strings.HasSuffix(text, suffix) {
			return 0, 0, false
		}
	} else {
		i := strings.Index(text[from:], suffix)
		if i < 0 || i != strings.LastIndex(text[from:], suffix) {
			return 0, 0, false
		}
		to = from + i
	}
	found := text[from:to]
	length := utf8.RuneCountInString(quote)
	if found == "" || utf8.RuneCountInString(found) > length+2048 {
		return 0, 0, false
	}
	kept := commonStart(found, quote) + commonEnd(found, quote)
	return from, to, 2*kept >= length
}

func commonStart(a, b string) int {
	count := 0
	for a != "" && b != "" {
		x, size := utf8.DecodeRuneInString(a)
		y, other := utf8.DecodeRuneInString(b)
		if x != y {
			break
		}
		a, b = a[size:], b[other:]
		count++
	}
	return count
}

func commonEnd(a, b string) int {
	count := 0
	for a != "" && b != "" {
		x, size := utf8.DecodeLastRuneInString(a)
		y, other := utf8.DecodeLastRuneInString(b)
		if x != y {
			break
		}
		a, b = a[:len(a)-size], b[:len(b)-other]
		count++
	}
	return count
}

// Recheck live ownership and the actor's current permissions both under the
// project lock and on retries. Resolution has its own precondition, independent
// of page saves, comment edits, and whether the quote is still placed.
func resolutionAccess(ctx context.Context, tx *change.Tx, id string) (string, bool, error) {
	if !change.ValidID(id) {
		return "", false, change.NotFound
	}
	var project, author string
	var resolved bool
	err := tx.DB().QueryRow(ctx, `SELECT a.project_id,c.author_id,a.resolved_at IS NOT NULL
		FROM comment_anchors a JOIN comments c ON c.project_id=a.project_id AND c.id=a.comment_id
		JOIN docs d ON d.project_id=a.project_id AND d.id=a.doc_id
		WHERE a.workspace_id=$1 AND a.comment_id=$2 AND d.deleted_at IS NULL AND `+collab.VisibleThreadRoot,
		tx.Actor.WorkspaceID, id).Scan(&project, &author, &resolved)
	if err == nil && tx.ProjectID != "" && tx.ProjectID != project {
		err = change.NotFound
	}
	if err == nil && tx.Actor.UserID != author {
		err = tx.Check(ctx, project, "doc.write")
	}
	return project, resolved, err
}

func (h handler) resolution(w http.ResponseWriter, r *http.Request) {
	var in api.ResolutionInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &in, Status: http.StatusOK, Permission: "comment.write",
		Resolve: func(ctx context.Context, tx *change.Tx) (string, error) {
			project, _, err := resolutionAccess(ctx, tx, id)
			return project, err
		},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			_, _, err := resolutionAccess(ctx, tx, id)
			return err
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			_, resolved, err := resolutionAccess(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			if in.Expected != resolved {
				return nil, change.Conflict("stale_resolution", "The discussion has changed. Refresh and try again.")
			}
			if resolved == in.Resolved {
				return api.BatchResult{}, nil
			}
			_, err = tx.DB().Exec(ctx, `UPDATE comment_anchors SET resolved_at=CASE WHEN $3 THEN statement_timestamp() END,
				resolved_by=CASE WHEN $3 THEN $4::uuid END WHERE project_id=$1 AND comment_id=$2`, tx.ProjectID, id, in.Resolved, tx.Actor.UserID)
			return api.BatchResult{AffectedCount: 1}, err
		},
	})
}
