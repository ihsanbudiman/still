package issues

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
)

func (h handler) issueView(w http.ResponseWriter, r *http.Request) {
	change.Read(w, r, h.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		projectID, err := projects.ByKey(ctx, tx, r.PathValue("key"))
		if err != nil {
			return nil, err
		}
		params, err := discoveryParams(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		q, err := viewParameters(params, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
		return q.fetch(ctx, tx, projectID)
	})
}

// A live tree has at most three levels. First identify all matches, then
// page their distinct roots. The branch and leaf positions keep siblings in
// the selected order without cutting a descendant off at a page boundary.
const treePage = `,
 matching AS (SELECT * FROM visible WHERE matches),
 roots AS (
  SELECT id,pos FROM visible WHERE id IN (SELECT root_id FROM matching)
  ORDER BY pos LIMIT @limit OFFSET @skip
 ),
 page_rows AS (
  SELECT v.id, v.matches,v.depth,r.pos AS root_order,
   CASE v.depth WHEN 0 THEN 0 WHEN 1 THEN v.pos ELSE parent.pos END AS branch,
   CASE v.depth WHEN 2 THEN v.pos ELSE 0 END AS leaf
  FROM roots r
  JOIN visible v ON v.root_id=r.id
  LEFT JOIN visible parent ON parent.id=v.parent_id
 ),
 stats AS (SELECT count(*) AS total, count(DISTINCT root_id) AS units,
  coalesce(sum(points),0) AS points, count(*) FILTER(WHERE done) AS done FROM matching)
`

const groupedPage = `,
 matching AS (SELECT * FROM visible WHERE matches AND type<>'epic'),
 page_rows AS (
  SELECT id,matches,0 AS depth,pos AS root_order,0 AS branch,0 AS leaf FROM matching
  ORDER BY pos LIMIT @limit OFFSET @skip
 ),
 stats AS (SELECT count(*) AS total,count(*) AS units,coalesce(sum(points),0) AS points,
  count(*) FILTER(WHERE done) AS done FROM matching)
`

func (q viewQuery) fetch(ctx context.Context, tx *change.Tx, projectID string) (api.IssueView, error) {
	pageSQL := groupedPage
	if q.group == "parent" {
		pageSQL = treePage
	}
	q.args["project"] = projectID
	query := `WITH visible AS MATERIALIZED (
  SELECT i.id,i.parent_id,i.type,i.points, c.category='done' AS done,
   coalesce(parent.parent_id,i.parent_id,i.id) AS root_id,
   CASE WHEN i.parent_id IS NULL THEN 0 WHEN parent.parent_id IS NULL THEN 1 ELSE 2 END AS depth,
   row_number() OVER (ORDER BY ` + q.order + `) AS pos,
   (` + q.predicate + `) AS matches
  FROM issues i
  JOIN projects p ON p.id=i.project_id
  JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
  LEFT JOIN issues parent ON parent.project_id=i.project_id AND parent.id=i.parent_id
  LEFT JOIN users u ON u.id=i.assignee_id
  WHERE i.project_id=@project AND i.deleted_at IS NULL
 )` + pageSQL + `
 SELECT s.total,s.units,s.points,s.done,(SELECT count(*) FROM visible),
  (SELECT revision FROM projects WHERE id=@project),coalesce(r.id::text,''),
  coalesce(r.depth,0),coalesce(r.matches,false)
 FROM stats s LEFT JOIN page_rows r ON true
 ORDER BY r.root_order,r.branch,r.leaf`
	out := api.IssueView{Rows: []api.IssueRow{}, Page: q.page}
	rows, err := tx.DB().Query(ctx, query, q.args)
	if err != nil {
		return out, err
	}
	ids, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var id string
		var item api.IssueRow
		var units int
		if err := row.Scan(&out.Total, &units, &out.Points, &out.Done, &out.ProjectTotal, &out.Revision, &id, &item.Depth, &item.Matches); err != nil {
			return "", err
		}
		out.PageCount = (units + q.limit - 1) / q.limit
		if id != "" {
			out.Rows = append(out.Rows, item)
		}
		return id, nil
	})
	if err != nil || len(out.Rows) == 0 {
		return out, err
	}
	items, err := summaries(ctx, tx, projectID, ids)
	if err != nil {
		return out, err
	}
	index := make(map[string]int, len(items))
	for j := range items {
		index[items[j].Id] = j
	}
	for j, id := range ids {
		n, ok := index[id]
		if !ok {
			return out, errors.New("issue page and summary query disagree")
		}
		out.Rows[j].Issue = items[n]
	}
	return out, nil
}
