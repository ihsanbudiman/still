package issues

import (
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
)

type viewQuery struct {
	group       string
	order       string
	predicate   string
	page, limit int
	args        pgx.NamedArgs
}

func checkFilter(key string, values []string) error {
	if len(values) > 100 {
		return change.Invalid("Choose at most 100 values in one filter.")
	}
	for _, v := range values {
		valid := change.ValidID(v)
		switch key {
		case "type":
			valid = api.IssueType(v).Valid()
		case "priority":
			valid = api.Priority(v).Valid()
		case "status":
			valid = valid || v == "open" || v == "done"
		case "assignee":
			valid = valid || v == "me" || v == "none"
		case "reporter":
			valid = valid || v == "me"
		case "sprint":
			valid = valid || v == "none" || v == "active"
		case "label", "release":
			valid = valid || v == "none"
		}
		if !valid {
			return change.Invalid("Choose a valid " + key + " filter.")
		}
	}
	return nil
}

func viewParameters(v url.Values, actorID string) (viewQuery, error) {
	var out viewQuery
	var err error
	out.limit, err = readPositive(v, "limit", 50, 100)
	if err != nil {
		return out, err
	}
	out.page, err = readPositive(v, "page", 1, 1000000)
	if err != nil {
		return out, err
	}
	out.group = v.Get("group")
	if out.group == "" {
		out.group = "parent"
	}
	if !slices.Contains([]string{"parent", "status", "priority", "assignee"}, out.group) || len(v["group"]) > 1 {
		return out, change.Invalid("Choose a valid grouping.")
	}
	out.order, err = viewOrder(out.group, v)
	if err != nil {
		return out, err
	}
	args := pgx.NamedArgs{"limit": out.limit, "skip": (out.page - 1) * out.limit}
	parts := []string{"TRUE"}
	if q := v.Get("q"); q != "" {
		args["q"] = q
		parts = append(parts, searchMatch)
	}
	if v.Has("flagged") {
		if len(v["flagged"]) != 1 || (v.Get("flagged") != "true" && v.Get("flagged") != "false") {
			return out, change.Invalid("Choose a valid flag filter.")
		}
		args["flagged"] = v.Get("flagged") == "true"
		parts = append(parts, "i.flagged=@flagged")
	}
	for _, key := range []string{"type", "priority", "status", "assignee", "reporter", "label", "release", "sprint"} {
		vals := slices.Clone(v[key])
		if len(vals) == 0 {
			continue
		}
		if err := checkFilter(key, vals); err != nil {
			return out, err
		}
		for j, value := range vals {
			if value == "me" {
				vals[j] = actorID
			} else {
				vals[j] = strings.ToLower(value)
			}
		}
		args[key] = vals
		switch key {
		case "type", "priority":
			parts = append(parts, "i."+key+"=ANY(@"+key+"::text[])")
		case "status":
			parts = append(parts, `(c.id::text=ANY(@status::text[]) OR
   (CASE WHEN c.category='done' THEN 'done' ELSE 'open' END)=ANY(@status::text[]))`)
		case "assignee", "release", "reporter":
			parts = append(parts, "coalesce(i."+key+"_id::text,'none')=ANY(@"+key+"::text[])")
		case "sprint":
			// Sub-tasks participate in list discovery through their parent,
			// while only independent cards contribute to sprint totals.
			const effective = "(CASE WHEN i.type='subtask' THEN parent.sprint_id ELSE i.sprint_id END)"
			parts = append(parts, "(i.type<>'epic' AND (coalesce("+effective+"::text,'none')=ANY(@sprint::text[])"+
				" OR ('active'=ANY(@sprint::text[]) AND "+effective+"=(SELECT id FROM sprints WHERE project_id=@project AND state='active'))))")
		case "label":
			parts = append(parts, `(EXISTS(SELECT FROM issue_labels il WHERE il.project_id=i.project_id
     AND il.issue_id=i.id AND il.label_id::text=ANY(@label::text[]))
    OR ('none'=ANY(@label::text[]) AND NOT EXISTS(SELECT FROM issue_labels il
     WHERE il.project_id=i.project_id AND il.issue_id=i.id)))`)
		}
	}
	out.args = args
	out.predicate = strings.Join(parts, " AND ")
	return out, nil
}

// Keep all interpolated identifiers and expressions on a closed list. Even
// colliding titles and display names have deterministic ordering across pages.
func viewOrder(group string, v url.Values) (string, error) {
	fields := map[string]string{
		"rank": "i.rank", "key": "i.number", "title": "lower(i.title)", "status": "c.position",
		"priority": "array_position(ARRAY['lowest','low','medium','high','highest'],i.priority)",
		"assignee": "lower(u.name)", "points": "i.points", "dueDate": "i.due_date",
		"updatedAt": "i.updated_at", "createdAt": "i.created_at",
	}
	sortKey := v.Get("sort")
	if sortKey == "" {
		sortKey = "rank"
	}
	expr, ok := fields[sortKey]
	dir := v.Get("direction")
	if !ok || len(v["sort"]) > 1 || len(v["direction"]) > 1 || (dir != "" && dir != "asc" && dir != "desc") {
		return "", change.Invalid("Choose a valid ordering.")
	}
	prefix := ""
	switch group {
	case "status":
		prefix = fields["status"] + ", "
	case "assignee":
		prefix = fields["assignee"] + " NULLS LAST, i.assignee_id NULLS LAST, "
	case "priority":
		prefix = fields["priority"] + " DESC, "
	}
	if dir == "desc" {
		expr += " DESC"
	}
	return prefix + expr + " NULLS LAST, i.rank, i.id", nil
}
