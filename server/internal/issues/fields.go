package issues

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

func valueOr[T any](p *T, fallback T) T {
	if p != nil {
		return *p
	}
	return fallback
}

func validName(s string, max int) bool {
	return s != "" && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= max
}

func date(s *string) (pgtype.Date, error) {
	if s == nil {
		return pgtype.Date{}, nil
	}
	d, err := time.Parse(time.DateOnly, *s)
	if err != nil || d.Year() < 1 {
		return pgtype.Date{}, change.Invalid("Use a valid calendar date in YYYY-MM-DD format.")
	}
	return pgtype.Date{Time: d, Valid: true}, nil
}

func dateString(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}

func validPoints(n int) bool { return n >= 0 && n <= 1000000 }

func points(n *int) (pgtype.Int4, error) {
	if n == nil {
		return pgtype.Int4{}, nil
	}
	if !validPoints(*n) {
		return pgtype.Int4{}, change.Invalid("Use whole points between 0 and 1,000,000.")
	}
	return pgtype.Int4{Int32: int32(*n), Valid: true}, nil
}

func sameID(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && strings.EqualFold(*a, *b)
}

// JSON null is meaningful here. A missing scalar is never an implicit clear,
// nor can null stand for the zero value of a required string or boolean.
func replace[T comparable](c api.FieldChange, current *T, required bool, valid func(T) bool) (*T, error) {
	var expected, next *T
	allowed := func(v *T) bool {
		if v == nil {
			return !required
		}
		return valid == nil || valid(*v)
	}
	if json.Unmarshal(c.Expected, &expected) != nil || json.Unmarshal(c.Value, &next) != nil ||
		!allowed(expected) || !allowed(next) {
		return nil, change.Invalid("Provide valid expected and proposed values for " + string(c.Field) + ".")
	}
	if (current == nil) != (expected == nil) || current != nil && *current != *expected {
		return nil, change.Conflict("stale_field", "This field has changed. Refresh the issue and try again.")
	}
	return next, nil
}

func required[T comparable](c api.FieldChange, target *T, valid func(T) bool) error {
	v, err := replace(c, target, true, valid)
	if err == nil {
		*target = *v
	}
	return err
}

func applyField(i *store.Issue, c api.FieldChange) error {
	var err error
	switch c.Field {
	case api.FieldTitle:
		err = required(c, &i.Title, func(s string) bool { return validName(strings.TrimSpace(s), 255) })
		i.Title = strings.TrimSpace(i.Title)
	case api.FieldType:
		err = required(c, &i.Type, func(s string) bool { return api.IssueType(s).Valid() })
	case api.FieldPriority:
		err = required(c, &i.Priority, func(s string) bool { return api.Priority(s).Valid() })
	case api.FieldFlagged:
		err = required(c, &i.Flagged, nil)
	case api.FieldColumnId:
		err = required(c, &i.ColumnID, change.ValidID)
	case api.FieldReporterId:
		err = required(c, &i.ReporterID, change.ValidID)
	case api.FieldParentId:
		i.ParentID, err = replace(c, i.ParentID, false, change.ValidID)
	case api.FieldAssigneeId:
		i.AssigneeID, err = replace(c, i.AssigneeID, false, change.ValidID)
	case api.FieldSprintId:
		i.SprintID, err = replace(c, i.SprintID, false, change.ValidID)
	case api.FieldReleaseId:
		i.ReleaseID, err = replace(c, i.ReleaseID, false, change.ValidID)
	case api.FieldPoints:
		var current *int
		if i.Points.Valid {
			n := int(i.Points.Int32)
			current = &n
		}
		v, err := replace(c, current, false, validPoints)
		if err != nil {
			return err
		}
		i.Points, err = points(v)
		return err
	case api.FieldStartDate, api.FieldDueDate:
		d := &i.StartDate
		if c.Field == api.FieldDueDate {
			d = &i.DueDate
		}
		v, err := replace(c, dateString(*d), false, func(s string) bool { _, err := date(&s); return err == nil })
		if err != nil {
			return err
		}
		*d, err = date(v)
		return err
	default:
		return change.Invalid("Choose an editable field.")
	}
	return err
}

// Collect references across the whole request to avoid a query per issue.
type references struct {
	people, parents, releases map[string]bool
}

func newReferences() references {
	return references{make(map[string]bool), make(map[string]bool), make(map[string]bool)}
}

func (refs references) check(ctx context.Context, tx *change.Tx) error {
	if len(refs.people) > 0 {
		params := store.ProjectPeopleParams{ProjectID: tx.ProjectID}
		if len(refs.people) == 1 {
			for id := range refs.people {
				params.UserID = &id
			}
		}
		users, err := tx.Q.ProjectPeople(ctx, params)
		if err != nil {
			return err
		}
		for _, u := range users {
			delete(refs.people, u.ID)
		}
		if len(refs.people) != 0 {
			return change.NotFound
		}
	}
	if len(refs.releases) > 0 {
		var count int
		err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM releases WHERE project_id=$1 AND id=ANY($2::text[]::uuid[])`, tx.ProjectID, slices.Collect(maps.Keys(refs.releases))).Scan(&count)
		if err != nil {
			return err
		}
		if count != len(refs.releases) {
			return change.NotFound
		}
	}
	if len(refs.parents) > 0 {
		return requireLive(ctx, tx, slices.Collect(maps.Keys(refs.parents)))
	}
	return nil
}

// Don't require an inactive former reporter to become eligible again in
// order to edit the title. New references must always be assignable.
func (refs references) validateIssue(i store.Issue, before *store.Issue) error {
	if !validName(i.Title, 255) {
		return change.Invalid("Enter an issue title of 1–255 characters.")
	}
	if !api.IssueType(i.Type).Valid() || !api.Priority(i.Priority).Valid() {
		return change.Invalid("Choose a valid issue type and priority.")
	}
	if i.StartDate.Valid && i.DueDate.Valid && i.StartDate.Time.After(i.DueDate.Time) {
		return change.Invalid("Start date must not follow due date.")
	}
	if before == nil || !strings.EqualFold(before.ReporterID, i.ReporterID) {
		if !change.ValidID(i.ReporterID) {
			return change.Invalid("Choose a valid reporter.")
		}
		refs.people[strings.ToLower(i.ReporterID)] = true
	}
	if i.AssigneeID != nil && (before == nil || !sameID(before.AssigneeID, i.AssigneeID)) {
		if !change.ValidID(*i.AssigneeID) {
			return change.Invalid("Choose a valid assignee.")
		}
		refs.people[strings.ToLower(*i.AssigneeID)] = true
	}
	if i.ReleaseID != nil && (before == nil || !sameID(before.ReleaseID, i.ReleaseID)) {
		if !change.ValidID(*i.ReleaseID) {
			return change.Invalid("Choose a valid release.")
		}
		refs.releases[strings.ToLower(*i.ReleaseID)] = true
	}
	if i.ParentID != nil {
		if !change.ValidID(*i.ParentID) {
			return change.Invalid("Choose a valid parent.")
		}
		if strings.EqualFold(*i.ParentID, i.ID) {
			return change.Invalid("An issue cannot be its own parent.")
		}
		if before == nil || !sameID(i.ParentID, before.ParentID) {
			refs.parents[strings.ToLower(*i.ParentID)] = true
		}
	}
	if i.Type == string(api.Epic) && i.ParentID != nil || i.Type == string(api.Subtask) && i.ParentID == nil {
		return change.Invalid("Epics must be roots and sub-tasks require a parent.")
	}
	return nil
}

// Check both ends of every touched edge against the final transaction state.
// This allows a bulk edit to change both ends in either order, while even a
// soft-deleted child must retain a valid path for a subsequent restore.
func checkTree(ctx context.Context, tx *change.Tx, ids []string) error {
	var invalid bool
	err := tx.DB().QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM issues c JOIN issues p ON p.project_id=c.project_id AND p.id=c.parent_id
		WHERE c.project_id=$1 AND (c.id=ANY($2::text[]::uuid[]) OR p.id=ANY($2::text[]::uuid[]))
		AND NOT ((c.type IN ('story','task','bug') AND p.type='epic')
			OR (c.type='subtask' AND p.type IN ('story','task','bug')))
	)`, tx.ProjectID, ids).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return change.Invalid("The issue type must be compatible with its parent and all children, including deleted children.")
	}
	return nil
}
