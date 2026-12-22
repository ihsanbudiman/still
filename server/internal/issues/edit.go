package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"still/internal/api"
	"still/internal/change"
	"still/internal/projects"
	"still/internal/store"
)

// RawMessage(nil) hashes like explicit JSON null. Check presence on retries
// too, so an omitted expected value cannot replay a valid nullable edit.
func checkEdit(in api.EditIssueInput) error {
	changes := valueOr(in.Changes, nil)
	if len(changes)+len(valueOr(in.AddLabelIds, nil))+len(valueOr(in.RemoveLabelIds, nil)) == 0 {
		return change.Invalid("Choose at least one field or label to change.")
	}
	seen := make(map[api.FieldChangeField]bool)
	for _, c := range changes {
		if !c.Field.Valid() || seen[c.Field] || len(c.Expected) == 0 || len(c.Value) == 0 {
			return change.Invalid("Provide each field once, with explicit expected and proposed values.")
		}
		seen[c.Field] = true
	}
	return nil
}

func (h handler) edit(w http.ResponseWriter, r *http.Request) {
	var input api.EditIssueInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", Resolve: resolveIssue(id),
		Nullable: []string{"changes.expected", "changes.value"},
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			if err := checkEdit(input); err != nil {
				return err
			}
			return checkReplay(ctx, tx, data)
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			number, err := editIssues(ctx, tx, []api.BulkItem{{Id: id, Edit: &input}}, "api")
			if err != nil {
				return nil, err
			}
			return single(ctx, tx, tx.ProjectID, number)
		},
	})
}

func bulkIDs(input api.BulkInput) ([]string, error) {
	if !input.Action.Valid() || len(input.Items) < 1 || len(input.Items) > 200 {
		return nil, change.Invalid("Choose an action and 1–200 issues.")
	}
	seen := make(map[string]bool, len(input.Items))
	ids := make([]string, len(input.Items))
	for j, item := range input.Items {
		id := strings.ToLower(item.Id)
		if !change.ValidID(id) || seen[id] || (input.Action == api.BulkEdit) != (item.Edit != nil) {
			return nil, change.Invalid("Use each issue once and provide edits only for the edit action.")
		}
		seen[id] = true
		ids[j] = id
	}
	return ids, nil
}

func (h handler) bulk(w http.ResponseWriter, r *http.Request) {
	var input api.BulkInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", Resolve: projects.ResolveByKey(r.PathValue("key")),
		Nullable: []string{"items.edit.changes.expected", "items.edit.changes.value"},
		CheckReplay: func(ctx context.Context, tx *change.Tx, _ json.RawMessage) error {
			ids, err := bulkIDs(input)
			if err != nil || input.Action == api.BulkDelete {
				return err
			}
			for _, item := range input.Items {
				if err := checkEdit(*item.Edit); err != nil {
					return err
				}
			}
			return requireLive(ctx, tx, ids)
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			ids, err := bulkIDs(input)
			if err != nil {
				return nil, err
			}
			if input.Action == api.BulkDelete {
				return deleteIssues(ctx, tx, ids, "bulk")
			}
			_, err = editIssues(ctx, tx, input.Items, "bulk")
			return api.BatchResult{AffectedCount: len(ids)}, err
		},
	})
}

func editIssues(ctx context.Context, tx *change.Tx, items []api.BulkItem, source string) (int64, error) {
	ids := make([]string, len(items))
	for j, item := range items {
		ids[j] = strings.ToLower(item.Id)
	}
	rows, err := tx.Q.IssuesByID(ctx, store.IssuesByIDParams{ProjectID: tx.ProjectID, Ids: ids})
	if err != nil {
		return 0, err
	}
	if len(rows) != len(items) {
		return 0, change.NotFound
	}
	current := make(map[string]*store.Issue, len(rows))
	for j, i := range rows {
		if i.DeletedAt.Valid {
			return 0, change.NotFound
		}
		current[i.ID] = (*store.Issue)(&rows[j])
	}
	var tree []string
	var labels []labelEdit
	refs := newReferences()
	events := make([]change.Transition, len(items))
	for j, item := range items {
		in := *item.Edit
		if err := checkEdit(in); err != nil {
			return 0, err
		}
		before := current[ids[j]]
		draft := *before
		var sprintSpecified bool
		for _, c := range valueOr(in.Changes, nil) {
			if c.Field == api.FieldSprintId {
				sprintSpecified = true
			}
			if err := applyField(&draft, c); err != nil {
				return 0, err
			}
		}
		if !boardCard(draft.Type) {
			if sprintSpecified && (draft.SprintID != nil || !boardCard(before.Type)) {
				return 0, change.Invalid("Only stories, tasks and bugs have their own sprint.")
			}
			draft.SprintID = nil
		}
		if err := refs.validateIssue(draft, before); err != nil {
			return 0, err
		}
		if draft.Type != before.Type || !sameID(draft.ParentID, before.ParentID) {
			tree = append(tree, before.ID)
		}
		events[j] = change.Transition{Before: before, After: draft}
		add, remove := valueOr(in.AddLabelIds, nil), valueOr(in.RemoveLabelIds, nil)
		if len(add)+len(remove) > 0 {
			labels = append(labels, labelEdit{Issue: ids[j], Add: add, Remove: remove})
		}
	}
	if err := refs.check(ctx, tx); err != nil {
		return 0, err
	}
	if err := save(ctx, tx, events, nil); err != nil {
		return 0, err
	}
	if len(tree) > 0 {
		if err := checkTree(ctx, tx, tree); err != nil {
			return 0, err
		}
	}
	if err := updateLabels(ctx, tx, events, labels); err != nil {
		return 0, err
	}
	if err := tx.Record(ctx, source, "edit", events...); err != nil {
		return 0, err
	}
	return events[0].After.Number, nil
}
