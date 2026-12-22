package issues

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

func (h handler) registerDiscovery(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/projects/{key}/issue-options", auth.Require(h.pool, h.options))
	mux.HandleFunc("GET /api/v1/projects/{key}/issue-view", auth.Require(h.pool, h.issueView))
	mux.HandleFunc("GET /api/v1/search", auth.Require(h.pool, h.search))
}

func (h handler) options(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		id, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		project, err := projects.Get(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		cols, err := tx.Q.Columns(ctx, id)
		if err != nil {
			return nil, err
		}
		people, err := tx.Q.ProjectPeople(ctx, store.ProjectPeopleParams{ProjectID: id})
		if err != nil {
			return nil, err
		}
		out := api.IssueOptions{Project: project, Columns: make([]api.Column, len(cols)), People: make([]api.Person, len(people))}
		out.Boards, out.WorkflowVersion, err = boardDirectory(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		out.Sprints, err = sprintDirectory(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		for j, c := range cols {
			out.Columns[j] = boardColumn(c)
		}
		for j, u := range people {
			out.People[j] = api.Person{Id: u.ID, Name: u.Name}
		}
		rows, err := tx.DB().Query(ctx, "SELECT id,name,color FROM labels WHERE project_id=$1 ORDER BY lower(name),id", id)
		if err != nil {
			return nil, err
		}
		out.Labels, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Label, error) {
			var item api.Label
			err := row.Scan(&item.Id, &item.Name, &item.Color)
			return item, err
		})
		if err != nil {
			return nil, err
		}
		rows, err = tx.DB().Query(ctx, "SELECT id,name FROM releases WHERE project_id=$1 ORDER BY lower(name),id", id)
		if err != nil {
			return nil, err
		}
		out.Releases, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Release, error) {
			var item api.Release
			err := row.Scan(&item.Id, &item.Name)
			return item, err
		})
		if err != nil {
			return nil, err
		}
		err = tx.DB().QueryRow(ctx, `SELECT count(*) FROM issues i
  JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
  WHERE i.project_id=$1 AND i.assignee_id=$2 AND i.deleted_at IS NULL
  AND i.type IN ('story','task','bug') AND c.category <> 'done'`, id, tx.Actor.UserID).Scan(&out.MyWorkCount)
		return out, err
	})
}

func readPositive(v url.Values, name string, fallback, max int) (int, error) {
	if !v.Has(name) {
		return fallback, nil
	}
	n, err := strconv.Atoi(v.Get(name))
	if err != nil || n < 1 || n > max || len(v[name]) != 1 {
		return 0, change.Invalid("Choose a valid " + name + ".")
	}
	return n, nil
}

func discoveryParams(raw string) (url.Values, error) {
	values, err := url.ParseQuery(raw)
	if err != nil || len(values["q"]) > 1 || utf8.RuneCountInString(values.Get("q")) > 200 ||
		strings.ContainsRune(values.Get("q"), 0) || !utf8.ValidString(values.Get("q")) {
		return nil, change.Invalid("Use a search term up to 200 characters.")
	}
	values.Set("q", strings.TrimSpace(values.Get("q")))
	return values, nil
}

// Search treats query characters literally and never expands a wildcard.
// The project and live issue restrictions are applied by both callers.
const searchMatch = `(strpos(lower(p.key || '-' || i.number),lower(@q::text))>0
 OR strpos(lower(i.title),lower(@q::text))>0
 OR strpos(lower(i.description),lower(@q::text))>0
 OR strpos(lower(coalesce(u.name,'Unassigned')),lower(@q::text))>0
 OR EXISTS(SELECT FROM issue_labels il JOIN labels l ON l.project_id=il.project_id AND l.id=il.label_id
  WHERE il.project_id=i.project_id AND il.issue_id=i.id AND strpos(lower(l.name),lower(@q::text))>0))`

func (h handler) search(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		if err := tx.Check(ctx, "", "project.read"); err != nil {
			return nil, err
		}
		v, err := discoveryParams(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		limit, err := readPositive(v, "limit", 20, 50)
		if err != nil {
			return nil, err
		}
		args := pgx.NamedArgs{"ws": tx.Actor.WorkspaceID, "user": tx.Actor.UserID, "q": v.Get("q"), "limit": limit}
		where := `p.workspace_id=@ws AND i.deleted_at IS NULL AND
   (p.visibility='workspace' OR EXISTS(
    SELECT FROM project_access pa WHERE pa.project_id=p.id AND pa.user_id=@user))`
		if v.Has("project") {
			if len(v["project"]) != 1 {
				return nil, change.Invalid("Choose one project.")
			}
			id, err := projects.ByKey(ctx, tx, v.Get("project"))
			if err != nil {
				return nil, err
			}
			args["project"] = id
			where += " AND p.id=@project"
		}
		if len(v["type"]) > 0 {
			if err := checkFilter("type", v["type"]); err != nil {
				return nil, err
			}
			args["types"] = v["type"]
			where += " AND i.type=ANY(@types::text[])"
		}
		if v.Get("q") != "" {
			where += " AND " + searchMatch
		}
		rows, err := tx.DB().Query(ctx, `SELECT i.id,p.key || '-' || i.number, i.title,i.type,i.column_id,coalesce(u.id::text,''),coalesce(u.name,'')
   FROM projects p JOIN issues i ON p.id=i.project_id LEFT JOIN users u ON i.assignee_id=u.id
   WHERE `+where+`
   ORDER BY (lower(p.key || '-' || i.number)=lower(@q::text)) DESC, i.updated_at DESC,i.id LIMIT @limit`, args)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.IssueRef, error) {
			var issue api.IssueRef
			var person api.Person
			err := row.Scan(&issue.Id, &issue.Key, &issue.Title, &issue.Type, &issue.ColumnId, &person.Id, &person.Name)
			if person.Id != "" {
				issue.Assignee = &person
			}
			return issue, err
		})
	})
}
