package issues

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
	"still/internal/projects"
	"still/internal/richtext"
	"still/internal/store"
)

func resolveIssue(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		return tx.Q.IssueProject(ctx, store.IssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
	}
}

func live(ctx context.Context, tx *change.Tx, id string) (store.Issue, error) {
	return tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: id})
}

func requireLive(ctx context.Context, tx *change.Tx, ids []string) error {
	var count int
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM issues WHERE project_id=$1 AND id=ANY($2::text[]::uuid[]) AND deleted_at IS NULL`, tx.ProjectID, ids).Scan(&count)
	if err == nil && count != len(ids) {
		return change.NotFound
	}
	return err
}

// A saved detail can contain other issues. Don't replay their titles after
// deletion, even when the original issue has since been reparented.
func checkReplay(ctx context.Context, tx *change.Tx, body json.RawMessage) error {
	var i api.Issue
	if err := json.Unmarshal(body, &i); err != nil {
		return err
	}
	ids := []string{i.Id}
	if i.Parent != nil {
		ids = append(ids, i.Parent.Id)
	}
	for _, c := range valueOr(i.Children, nil) {
		ids = append(ids, c.Id)
	}
	return requireLive(ctx, tx, ids)
}

func (h handler) create(w http.ResponseWriter, r *http.Request) {
	var input api.CreateIssueInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusCreated, Permission: "issue.write", CheckReplay: checkReplay,
		Nullable: []string{"assigneeId", "parentId", "releaseId", "startDate", "dueDate", "points", "sprintId", "body.*"},
		Resolve:  projects.ResolveByKey(r.PathValue("key")),
		Apply:    func(ctx context.Context, tx *change.Tx) (any, error) { return create(ctx, tx, input) },
	})
}

const descriptionLimit = 20000

func create(ctx context.Context, tx *change.Tx, in api.CreateIssueInput) (any, error) {
	i := store.Issue{
		Title: strings.TrimSpace(in.Title), Type: string(valueOr(in.Type, api.Task)), Priority: string(valueOr(in.Priority, api.Medium)),
		ColumnID: in.ColumnId, AssigneeID: in.AssigneeId, ReporterID: valueOr(in.ReporterId, tx.Actor.UserID),
		ParentID: in.ParentId, ReleaseID: in.ReleaseId, SprintID: in.SprintId, Flagged: valueOr(in.Flagged, false),
	}
	var err error
	if i.StartDate, err = date(in.StartDate); err != nil {
		return nil, err
	}
	if i.DueDate, err = date(in.DueDate); err != nil {
		return nil, err
	}
	if i.Points, err = points(in.Points); err != nil {
		return nil, err
	}
	if in.Body != nil && in.Description != nil {
		return nil, change.Invalid("Provide either a description or a rich document, not both.")
	}
	body := in.Body
	if body == nil {
		// Bound paragraph expansion before allocating a node per line.
		text := valueOr(in.Description, "")
		if utf8.RuneCountInString(text) > descriptionLimit {
			return nil, change.Invalid("The description exceeds its size limit.")
		}
		plain := richtext.Plain(text)
		body = &plain
	}
	content, err := collab.Validate(ctx, tx, *body, descriptionLimit, collab.Target{})
	if err != nil {
		return nil, err
	}
	i.Body, err = json.Marshal(body)
	i.Description = content.Text
	if err != nil {
		return nil, err
	}
	return insert(ctx, tx, i, valueOr(in.LabelIds, nil), "create", content)
}

func (h handler) duplicate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &struct{}{}, Status: http.StatusCreated, Permission: "issue.write", Resolve: resolveIssue(id),
		CheckReplay: func(ctx context.Context, tx *change.Tx, data json.RawMessage) error {
			if err := requireLive(ctx, tx, []string{id}); err != nil {
				return err
			}
			return checkReplay(ctx, tx, data)
		},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			i, err := live(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			var ids []string
			err = tx.DB().QueryRow(ctx, `SELECT ARRAY(SELECT label_id::text FROM issue_labels WHERE project_id=$1 AND issue_id=$2)`, tx.ProjectID, i.ID).Scan(&ids)
			if err != nil {
				return nil, err
			}
			const suffix = " (copy)"
			title := []rune(i.Title)
			i.Title = strings.TrimSpace(string(title[:min(len(title), 255-len(suffix))])) + suffix
			i.ReporterID = tx.Actor.UserID
			var body api.RichText
			if err := json.Unmarshal(i.Body, &body); err != nil {
				return nil, err
			}
			content, err := collab.Validate(ctx, tx, body, descriptionLimit, collab.Target{IssueID: i.ID, Previous: body})
			if err != nil {
				return nil, err
			}
			// A copied mention is not a fresh request for someone's attention.
			content.Mentions = nil
			return insert(ctx, tx, i, ids, "duplicate", content)
		},
	})
}

func insert(ctx context.Context, tx *change.Tx, i store.Issue, labels []string, action string, content collab.Content) (any, error) {
	refs := newReferences()
	if err := refs.validateIssue(i, nil); err != nil {
		return nil, err
	}
	if err := refs.check(ctx, tx); err != nil {
		return nil, err
	}
	if i.SprintID != nil {
		states, err := loadPlanningStates(ctx, tx, i.SprintID)
		if err != nil {
			return nil, err
		}
		if action == "duplicate" && states.get(i.SprintID) == api.SprintCompleted {
			i.SprintID = nil
		}
		if err := states.assignable(i.SprintID); err != nil {
			return nil, err
		}
		if !boardCard(i.Type) {
			return nil, change.Invalid("Only stories, tasks and bugs have their own sprint.")
		}
	}
	done, err := destination(ctx, tx, i.ColumnID)
	if err != nil {
		return nil, err
	}
	number, err := tx.Q.AllocateNumber(ctx, tx.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, change.Conflict("issue_number_limit", "This project has no browser-safe issue numbers left. Create a new project.")
	}
	if err != nil {
		return nil, err
	}
	rank, err := position(ctx, tx, nil, 1)
	if err != nil {
		return nil, err
	}
	saved, err := tx.Q.InsertIssue(ctx, store.InsertIssueParams{
		WorkspaceID: tx.Actor.WorkspaceID, ProjectID: tx.ProjectID, Number: number, Rank: rank, Done: done,
		Title: i.Title, Description: i.Description, Body: i.Body, Type: i.Type, Priority: i.Priority, ColumnID: i.ColumnID,
		AssigneeID: i.AssigneeID, ReporterID: i.ReporterID, ParentID: i.ParentID, ReleaseID: i.ReleaseID,
		Points: i.Points, StartDate: i.StartDate, DueDate: i.DueDate, Flagged: i.Flagged, SprintID: i.SprintID,
	})
	if err != nil {
		return nil, err
	}
	if saved.ParentID != nil {
		if err := checkTree(ctx, tx, []string{saved.ID}); err != nil {
			return nil, err
		}
	}
	if attachments := content.Attachments(); len(attachments) > 0 {
		if err := collab.BindImages(ctx, tx, attachments, collab.Binding{IssueID: saved.ID}); err != nil {
			return nil, err
		}
	}
	events := []change.Transition{{After: saved, Mentions: content.Mentions}}
	if len(labels) > 0 {
		if err := updateLabels(ctx, tx, events, []labelEdit{{Issue: saved.ID, Add: labels}}); err != nil {
			return nil, err
		}
	}
	if err := tx.Record(ctx, "api", action, events...); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, number)
}

func (h handler) body(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var input api.SaveBodyInput
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", Resolve: resolveIssue(id), CheckReplay: checkReplay,
		Nullable: []string{"body.*"},
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			before, err := live(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			if input.ExpectedBodyVersion < 1 {
				return nil, change.Invalid("Provide the current description version.")
			}
			var previous api.RichText
			if err := json.Unmarshal(before.Body, &previous); err != nil {
				return nil, err
			}
			content, err := collab.Validate(ctx, tx, input.Body, descriptionLimit, collab.Target{IssueID: id, Previous: previous})
			if err != nil {
				return nil, err
			}
			body, err := json.Marshal(input.Body)
			if err != nil {
				return nil, err
			}
			if before.BodyVersion != input.ExpectedBodyVersion {
				return nil, change.Conflict("stale_body", "The description changed. Refresh the issue and try again.")
			}
			after, err := tx.Q.UpdateBody(ctx, store.UpdateBodyParams{ProjectID: tx.ProjectID, ID: id, Description: content.Text, Body: body})
			if err != nil {
				return nil, err
			}
			if err := collab.BindImages(ctx, tx, content.Attachments(), collab.Binding{IssueID: id}); err != nil {
				return nil, err
			}
			if err := tx.Record(ctx, "api", "body", change.Transition{Before: &before, After: after, Mentions: collab.NewMentions(previous, content.Mentions)}); err != nil {
				return nil, err
			}
			return single(ctx, tx, tx.ProjectID, after.Number)
		},
	})
}

func destination(ctx context.Context, tx *change.Tx, id string) (bool, error) {
	if !change.ValidID(id) {
		return false, change.Invalid("Choose a valid column.")
	}
	category, err := tx.Q.ColumnCategory(ctx, store.ColumnCategoryParams{ProjectID: tx.ProjectID, ID: id})
	return category == string(api.Done), err
}

func (h handler) move(w http.ResponseWriter, r *http.Request) {
	var input api.MoveIssueInput
	id := r.PathValue("id")
	change.Write(w, r, h.pool, change.Mutation{
		Input: &input, Status: http.StatusOK, Permission: "issue.write", CheckReplay: checkReplay, Resolve: resolveIssue(id),
		Nullable: []string{"lane.expected", "lane.value"},
		Apply:    func(ctx context.Context, tx *change.Tx) (any, error) { return move(ctx, tx, id, input) },
	})
}

func move(ctx context.Context, tx *change.Tx, id string, in api.MoveIssueInput) (any, error) {
	if err := validatePosition(in.ExpectedPositionVersion, in.BeforeId, in.BeforePositionVersion); err != nil {
		return nil, err
	}
	if err := checkMoveView(in); err != nil {
		return nil, err
	}
	before, err := live(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	draft := before
	if in.Lane != nil {
		if err := applyRowChange(&draft, &before, *in.Lane); err != nil {
			return nil, err
		}
	}
	draft.ColumnID = in.ColumnId
	events := []change.Transition{{Before: &before, After: draft}}
	if err := save(ctx, tx, events, &in); err != nil {
		return nil, err
	}
	if !sameID(before.ParentID, draft.ParentID) {
		if err := checkTree(ctx, tx, []string{before.ID}); err != nil {
			return nil, err
		}
	}
	if err := tx.Record(ctx, "api", "move", events...); err != nil {
		return nil, err
	}
	return single(ctx, tx, tx.ProjectID, events[0].After.Number)
}

func boardCard(kind string) bool {
	switch api.IssueType(kind) {
	case api.Story, api.Task, api.Bug:
		return true
	}
	return false
}

func checkPlacement(ctx context.Context, tx *change.Tx, event change.Transition, in *api.MoveIssueInput) (*store.Issue, error) {
	before := event.Before
	if !boardCard(before.Type) || before.PositionVersion != in.ExpectedPositionVersion {
		return nil, change.Conflict("stale_position", "This card changed. Refresh the board and try again.")
	}
	if in.Lane != nil {
		refs := newReferences()
		if err := refs.validateIssue(event.After, before); err != nil {
			return nil, err
		}
		if err := refs.check(ctx, tx); err != nil {
			if err == change.NotFound {
				return nil, missingMoveDestination(ctx, tx, in)
			}
			return nil, err
		}
	}
	if in.BeforeId == nil {
		return nil, checkBoardMembership(ctx, tx, in, before.ID)
	}
	anchor, err := tx.Q.MoveAnchor(ctx, store.MoveAnchorParams{ProjectID: tx.ProjectID, ID: *in.BeforeId})
	if err != nil {
		return nil, err
	}
	if anchor.DeletedAt.Valid || !boardCard(anchor.Type) || anchor.ID == before.ID ||
		!strings.EqualFold(anchor.ColumnID, in.ColumnId) || anchor.PositionVersion != *in.BeforePositionVersion ||
		(in.Lane != nil && !sameID(laneID(&anchor, in.Lane.Field), in.Lane.Value)) {
		return nil, change.Conflict("stale_anchor", "The destination changed. Refresh the board and try again.")
	}
	return &anchor, checkBoardMembership(ctx, tx, in, before.ID, anchor.ID)
}

func updateParams(i store.Issue) store.UpdateIssueParams {
	return store.UpdateIssueParams{
		ProjectID: i.ProjectID, ID: i.ID, Title: i.Title, Type: i.Type, Priority: i.Priority, ColumnID: i.ColumnID,
		AssigneeID: i.AssigneeID, ReporterID: i.ReporterID, ParentID: i.ParentID, ReleaseID: i.ReleaseID,
		Points: i.Points, StartDate: i.StartDate, DueDate: i.DueDate, Flagged: i.Flagged, SprintID: i.SprintID,
	}
}

// Scalar assignment preserves rank, even alongside a status change. A board
// placement or ordinary status change still moves the card in global order.
func save(ctx context.Context, tx *change.Tx, events []change.Transition, move *api.MoveIssueInput) error {
	params := make([]store.UpdateIssueParams, len(events))
	var sprintIDs []*string
	var done map[string]bool
	moves := 0
	for j, event := range events {
		before, i := event.Before, event.After
		p := updateParams(i)
		p.EligibilityChanged = boardCard(before.Type) != boardCard(i.Type)
		assigning := !sameID(before.SprintID, i.SprintID)
		changingColumn := !strings.EqualFold(before.ColumnID, i.ColumnID)
		if changingColumn || assigning {
			sprintIDs = append(sprintIDs, i.SprintID)
		}
		if changingColumn {
			if !change.ValidID(i.ColumnID) {
				return change.Invalid("Choose a valid column.")
			}
			if done == nil {
				columns, err := tx.Q.Columns(ctx, tx.ProjectID)
				if err != nil {
					return err
				}
				done = make(map[string]bool, len(columns))
				for _, c := range columns {
					done[c.ID] = c.Category == string(api.Done)
				}
			}
			var ok bool
			p.Done, ok = done[strings.ToLower(i.ColumnID)]
			if !ok {
				return missingMoveDestination(ctx, tx, move)
			}
		}
		p.Moving = move != nil || changingColumn && !assigning
		if p.Moving {
			moves++
		}
		params[j] = p
	}
	states, err := loadPlanningStates(ctx, tx, sprintIDs...)
	if err != nil {
		return err
	}
	for j, p := range params {
		before := events[j].Before
		if !sameID(before.SprintID, p.SprintID) {
			if err := states.assignable(p.SprintID); err != nil {
				return err
			}
		} else if !strings.EqualFold(before.ColumnID, p.ColumnID) && !p.Done && states.get(p.SprintID) == api.SprintCompleted {
			params[j].SprintID = nil
		}
	}
	if moves > 0 {
		// Scope every destination before evaluating board preconditions.
		var anchor *store.Issue
		if move != nil {
			anchor, err = checkPlacement(ctx, tx, events[0], move)
			if err != nil {
				return err
			}
		}
		first, err := position(ctx, tx, anchor, moves)
		if err != nil {
			return err
		}
		var index int64
		for j, p := range params {
			if p.Moving {
				params[j].Rank = first + index*rankGap
				index++
			}
		}
	}
	if err := updateIssues(ctx, tx, params, events); err != nil {
		return err
	}
	origin := change.OriginFrom(ctx)
	if origin != change.Agent {
		for j := range events {
			before, after := events[j].Before, events[j].After
			if before == nil || strings.EqualFold(before.ColumnID, after.ColumnID) {
				continue
			}
			if err := cancelStaleQueuedAutoOnMove(ctx, tx, before.ID, after.ColumnID); err != nil {
				return err
			}
			if origin == change.GitHub {
				continue
			}
			var pickup, review *string
			if err := tx.DB().QueryRow(ctx, `SELECT column_id::text,review_column_id::text FROM project_agent_auto_pickup WHERE project_id=$1`,
				tx.ProjectID).Scan(&pickup, &review); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			rearmed := (pickup != nil && strings.EqualFold(*pickup, after.ColumnID)) ||
				(review != nil && strings.EqualFold(*review, after.ColumnID))
			if rearmed {
				if _, err := tx.DB().Exec(ctx, `UPDATE issues SET agent_rearmed_at=statement_timestamp() WHERE project_id=$1 AND id=$2`,
					tx.ProjectID, before.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// cancelStaleQueuedAutoOnMove stops queued automatic sessions whose expected
// lane no longer matches the column a person moved the issue to.
func cancelStaleQueuedAutoOnMove(ctx context.Context, tx *change.Tx, issueID, columnID string) error {
	rows, err := tx.DB().Query(ctx, `WITH stopped AS (
			UPDATE agent_sessions s SET state='stopped',finished_at=statement_timestamp(),updated_at=statement_timestamp(),
				version=s.version+1,cancelled_before_start=true,leased_until=NULL,due_at=statement_timestamp(),failures=0
			FROM project_agent_auto_pickup p
			WHERE p.project_id=s.project_id
				AND s.project_id=$1 AND s.issue_id=$2 AND s.state='queued' AND s.origin='auto' AND s.started_at IS NULL
				AND NOT (
					(s.role='review' AND p.review_column_id IS NOT NULL AND p.review_column_id=$3::uuid)
					OR (s.role='worker' AND s.review_round>0 AND p.in_progress_column_id IS NOT NULL AND p.in_progress_column_id=$3::uuid)
					OR (s.role='worker' AND s.review_round=0 AND (
						(p.column_id IS NOT NULL AND p.column_id=$3::uuid)
						OR (p.in_progress_column_id IS NOT NULL AND p.in_progress_column_id=$3::uuid)))
				)
			RETURNING s.id,s.workspace_id,s.project_id
		), revoked AS (
			UPDATE agent_session_tokens SET revoked_at=statement_timestamp()
			WHERE session_id IN (SELECT id FROM stopped) AND revoked_at IS NULL
		), noted AS (
			INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
			SELECT workspace_id,project_id,id,(SELECT coalesce(max(seq),0)+1 FROM agent_activities a WHERE a.session_id=stopped.id),
				'note','Cancelled because the issue was moved to another column.',$4 FROM stopped
		)
		SELECT id FROM stopped`, tx.ProjectID, issueID, columnID, tx.Actor.UserID)
	if err != nil {
		return err
	}
	_, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return err
}

func updateIssues(ctx context.Context, tx *change.Tx, params []store.UpdateIssueParams, events []change.Transition) error {
	// sqlc sends all conditional updates in one pgx batch. Use RETURNING
	// values rather than draft values for each immutable history snapshot.
	var failure error
	tx.Q.UpdateIssue(ctx, params).QueryRow(func(j int, saved store.UpdateIssueRow, err error) {
		if failure == nil {
			failure = err
		}
		events[j].After = store.Issue(saved)
	})
	return failure
}
