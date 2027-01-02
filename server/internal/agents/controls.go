package agents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/change"
	"still/internal/notify"
	"still/internal/projects"
)

func loadAutoPickup(ctx context.Context, tx *change.Tx) (api.ProjectAgentAutoPickup, error) {
	out := api.ProjectAgentAutoPickup{
		MaxConcurrent:      1,
		BlockerMode:        api.AutoPickupBlockerDoneColumn,
		MaxReviewRounds:    defaultMaxReviewRounds,
		MergeOnApprove:     false,
		FailureLimit:       defaultFailureLimit,
		ScopeKind:          api.AutoPickupScopeAll,
		PickupDelaySeconds: 0,
		ActiveSprintOnly:   false,
	}
	var by api.Person
	var pausedByID, pausedByName, pausedReason, scopeType, lastError *string
	err := tx.DB().QueryRow(ctx, `SELECT a.enabled,a.agent_id,a.column_id,a.in_progress_column_id,a.review_column_id,a.done_column_id,
			a.reviewer_agent_id,a.max_concurrent,a.blocker_mode,a.max_review_rounds,a.merge_on_approve,a.updated_at,
			u.id,u.name,a.paused_at,a.paused_by,pu.name,a.paused_reason,a.failure_limit,a.last_error,a.last_error_at,
			a.daily_budget_cents,a.pickup_delay_seconds,a.scope_kind,a.scope_type,a.scope_epic_id,a.scope_assignee_id,
			a.scope_label_id,a.active_sprint_only
		FROM project_agent_auto_pickup a JOIN users u ON u.id=a.enabled_by
		LEFT JOIN users pu ON pu.id=a.paused_by WHERE a.workspace_id=$1 AND a.project_id=$2`,
		tx.Actor.WorkspaceID, tx.ProjectID).
		Scan(&out.Enabled, &out.AgentId, &out.ColumnId, &out.InProgressColumnId, &out.ReviewColumnId, &out.DoneColumnId,
			&out.ReviewerAgentId, &out.MaxConcurrent, &out.BlockerMode, &out.MaxReviewRounds, &out.MergeOnApprove, &out.UpdatedAt,
			&by.Id, &by.Name, &out.PausedAt, &pausedByID, &pausedByName, &pausedReason, &out.FailureLimit, &lastError,
			&out.LastErrorAt, &out.DailyBudgetCents, &out.PickupDelaySeconds, &out.ScopeKind, &scopeType,
			&out.ScopeEpicId, &out.ScopeAssigneeId, &out.ScopeLabelId, &out.ActiveSprintOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.EnabledBy = &by
	if pausedByID != nil {
		out.PausedBy = &api.Person{Id: *pausedByID, Name: *pausedByName}
	}
	if pausedReason != nil {
		r := api.ProjectAgentAutoPickupPausedReason(*pausedReason)
		out.PausedReason = &r
	}
	if scopeType != nil {
		t := api.ProjectAgentAutoPickupScopeType(*scopeType)
		out.ScopeType = &t
	}
	if lastError != nil && *lastError != "" {
		clipped := clipLastError(*lastError)
		if clipped != "" {
			out.LastError = &clipped
		}
	}
	return out, nil
}

func (s *Service) saveAutoPickup(ctx context.Context, tx *change.Tx, in api.ProjectAgentAutoPickupInput, settings api.ProjectAgentSettings) (string, error) {
	maxRounds := defaultMaxReviewRounds
	if in.MaxReviewRounds != nil {
		maxRounds = *in.MaxReviewRounds
	} else if settings.AutoPickup.MaxReviewRounds >= 1 && settings.AutoPickup.MaxReviewRounds <= maxReviewRoundsLimit {
		maxRounds = settings.AutoPickup.MaxReviewRounds
	}
	mergeOnApprove := settings.AutoPickup.MergeOnApprove
	if in.MergeOnApprove != nil {
		mergeOnApprove = *in.MergeOnApprove
	}
	failureLimit := defaultFailureLimit
	if in.FailureLimit != nil {
		failureLimit = *in.FailureLimit
	} else if settings.AutoPickup.FailureLimit >= 1 && settings.AutoPickup.FailureLimit <= 10 {
		failureLimit = settings.AutoPickup.FailureLimit
	}
	pickupDelay := 0
	if in.PickupDelaySeconds != nil {
		pickupDelay = *in.PickupDelaySeconds
	} else if settings.AutoPickup.PickupDelaySeconds >= 0 && settings.AutoPickup.PickupDelaySeconds <= 86400 {
		pickupDelay = settings.AutoPickup.PickupDelaySeconds
	}
	activeSprintOnly := false
	if in.ActiveSprintOnly != nil {
		activeSprintOnly = *in.ActiveSprintOnly
	} else {
		activeSprintOnly = settings.AutoPickup.ActiveSprintOnly
	}
	scopeKind := api.AutoPickupScopeAll
	if in.ScopeKind != nil {
		scopeKind = *in.ScopeKind
	} else if settings.AutoPickup.ScopeKind.Valid() {
		scopeKind = settings.AutoPickup.ScopeKind
	}
	var scopeType, scopeEpic, scopeAssignee, scopeLabel *string
	if in.ScopeKind == nil {
		if settings.AutoPickup.ScopeType != nil {
			s := string(*settings.AutoPickup.ScopeType)
			scopeType = &s
		}
		scopeEpic, scopeAssignee, scopeLabel = settings.AutoPickup.ScopeEpicId, settings.AutoPickup.ScopeAssigneeId, settings.AutoPickup.ScopeLabelId
	} else {
		if in.ScopeType != nil {
			s := string(*in.ScopeType)
			scopeType = &s
		}
		scopeEpic, scopeAssignee, scopeLabel = in.ScopeEpicId, in.ScopeAssigneeId, in.ScopeLabelId
	}
	if in.DailyBudgetCents != nil && (*in.DailyBudgetCents < 1 || *in.DailyBudgetCents > 10000000) {
		return "", change.Invalid("Choose a daily budget between 1 cent and $100,000.")
	}

	switch {
	case in.MaxConcurrent < 1 || in.MaxConcurrent > maxPickupConcurrent:
		return "", change.Invalid("Choose 1–5 sessions at a time for auto-pickup.")
	case !in.BlockerMode.Valid():
		return "", change.Invalid("Choose when a blocking issue counts as resolved.")
	case maxRounds < 1 || maxRounds > maxReviewRoundsLimit:
		return "", change.Invalid("Choose 1–10 maximum review rounds.")
	case failureLimit < 1 || failureLimit > 10:
		return "", change.Invalid("Choose 1–10 consecutive failures before pausing.")
	case pickupDelay < 0 || pickupDelay > 86400:
		return "", change.Invalid("Choose a pickup delay between 0 and 86,400 seconds.")
	case in.Enabled && in.AgentId == nil:
		return "", change.Invalid("Choose an agent for auto-pickup.")
	case in.Enabled && in.ColumnId == nil:
		return "", change.Invalid("Choose a column for auto-pickup.")
	}

	findAgent := func(id *string) string {
		if id == nil {
			return ""
		}
		for _, a := range settings.Agents {
			if strings.EqualFold(a.Id, *id) {
				return a.Name
			}
		}
		return ""
	}
	findColumn := func(id *string, wantDone bool) string {
		if id == nil {
			return ""
		}
		for _, c := range settings.Columns {
			if strings.EqualFold(c.Id, *id) && ((c.Category == api.Done) == wantDone) {
				return c.Name
			}
		}
		return ""
	}
	agent := findAgent(in.AgentId)
	if in.AgentId != nil && agent == "" {
		return "", change.Invalid("Choose an agent that is allowed in this project.")
	}
	column := findColumn(in.ColumnId, false)
	if in.ColumnId != nil && column == "" {
		return "", change.Invalid("Choose a column of this project that does not mean done.")
	}
	inProgressCol := findColumn(in.InProgressColumnId, false)
	if in.InProgressColumnId != nil && inProgressCol == "" {
		return "", change.Invalid("Choose an in-progress column of this project that does not mean done.")
	}
	reviewCol := findColumn(in.ReviewColumnId, false)
	if in.ReviewColumnId != nil && reviewCol == "" {
		return "", change.Invalid("Choose a review column of this project that does not mean done.")
	}
	doneCol := findColumn(in.DoneColumnId, true)
	if in.DoneColumnId != nil && doneCol == "" {
		return "", change.Invalid("Choose a done column of this project.")
	}
	reviewer := findAgent(in.ReviewerAgentId)
	if in.ReviewerAgentId != nil && reviewer == "" {
		return "", change.Invalid("Choose a reviewer agent that is allowed in this project.")
	}
	if in.ReviewColumnId != nil {
		if in.ColumnId != nil && strings.EqualFold(*in.ReviewColumnId, *in.ColumnId) {
			return "", change.Invalid("Choose a different column for review than the pickup column.")
		}
		if in.InProgressColumnId != nil && strings.EqualFold(*in.ReviewColumnId, *in.InProgressColumnId) {
			return "", change.Invalid("Choose a different column for review than the in-progress column.")
		}
	}
	if in.ReviewerAgentId != nil && (in.InProgressColumnId == nil || in.ReviewColumnId == nil || in.DoneColumnId == nil) {
		return "", change.Invalid("Choose in-progress, review, and done columns to enable automatic code review.")
	}

	if !scopeKind.Valid() {
		return "", change.Invalid("Choose a valid auto-pickup scope.")
	}
	var st, se, sa, sl *string
	switch scopeKind {
	case api.AutoPickupScopeAll:
	case api.AutoPickupScopeType:
		if scopeType == nil || (*scopeType != "story" && *scopeType != "task" && *scopeType != "bug") {
			return "", change.Invalid("Choose story, task or bug for the auto-pickup scope.")
		}
		st = scopeType
	case api.AutoPickupScopeEpic:
		if scopeEpic == nil || !change.ValidID(*scopeEpic) {
			return "", change.Invalid("Choose an epic for the auto-pickup scope.")
		}
		if in.Enabled {
			var ok bool
			if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE project_id=$1 AND id=$2 AND type='epic' AND deleted_at IS NULL)`,
				tx.ProjectID, *scopeEpic).Scan(&ok); err != nil {
				return "", err
			}
			if !ok {
				return "", change.Invalid("The chosen epic no longer exists. Choose another scope.")
			}
		}
		se = scopeEpic
	case api.AutoPickupScopeLabel:
		if scopeLabel == nil || !change.ValidID(*scopeLabel) {
			return "", change.Invalid("Choose a label for the auto-pickup scope.")
		}
		if in.Enabled {
			var ok bool
			if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM labels WHERE project_id=$1 AND id=$2)`,
				tx.ProjectID, *scopeLabel).Scan(&ok); err != nil {
				return "", err
			}
			if !ok {
				return "", change.Invalid("The chosen label no longer exists. Choose another scope.")
			}
		}
		sl = scopeLabel
	case api.AutoPickupScopeAssignee:
		if scopeAssignee == nil || !change.ValidID(*scopeAssignee) {
			return "", change.Invalid("Choose a person for the auto-pickup scope.")
		}
		if in.Enabled {
			var ok bool
			if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(
				SELECT 1 FROM projects p
				JOIN memberships m ON m.workspace_id=p.workspace_id AND m.user_id=$2 AND m.active
				JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
				WHERE p.id=$1 AND (p.visibility='workspace' OR EXISTS (
					SELECT 1 FROM project_access pa WHERE pa.project_id=p.id AND pa.user_id=m.user_id)))`,
				tx.ProjectID, *scopeAssignee).Scan(&ok); err != nil {
				return "", err
			}
			if !ok {
				return "", change.Invalid("The chosen person no longer has access to this project. Choose another scope.")
			}
		}
		sa = scopeAssignee
	}

	var dailyBudget *int
	if in.DailyBudgetCents != nil {
		b := *in.DailyBudgetCents
		dailyBudget = &b
	}
	_, err := tx.DB().Exec(ctx, `INSERT INTO project_agent_auto_pickup(
			project_id,workspace_id,enabled,agent_id,column_id,in_progress_column_id,review_column_id,done_column_id,
			reviewer_agent_id,max_concurrent,blocker_mode,max_review_rounds,merge_on_approve,enabled_by,
			failure_limit,daily_budget_cents,pickup_delay_seconds,scope_kind,scope_type,scope_epic_id,scope_assignee_id,
			scope_label_id,active_sprint_only)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)
		ON CONFLICT (project_id) DO UPDATE SET
			enabled=excluded.enabled,agent_id=excluded.agent_id,column_id=excluded.column_id,
			in_progress_column_id=excluded.in_progress_column_id,review_column_id=excluded.review_column_id,
			done_column_id=excluded.done_column_id,reviewer_agent_id=excluded.reviewer_agent_id,
			max_concurrent=excluded.max_concurrent,blocker_mode=excluded.blocker_mode,
			max_review_rounds=excluded.max_review_rounds,merge_on_approve=excluded.merge_on_approve,
			enabled_by=excluded.enabled_by,failure_limit=excluded.failure_limit,
			daily_budget_cents=excluded.daily_budget_cents,pickup_delay_seconds=excluded.pickup_delay_seconds,
			scope_kind=excluded.scope_kind,scope_type=excluded.scope_type,scope_epic_id=excluded.scope_epic_id,
			scope_assignee_id=excluded.scope_assignee_id,scope_label_id=excluded.scope_label_id,
			active_sprint_only=excluded.active_sprint_only,
			paused_at=CASE WHEN NOT excluded.enabled THEN NULL WHEN NOT project_agent_auto_pickup.enabled THEN NULL ELSE project_agent_auto_pickup.paused_at END,
			paused_by=CASE WHEN NOT excluded.enabled THEN NULL WHEN NOT project_agent_auto_pickup.enabled THEN NULL ELSE project_agent_auto_pickup.paused_by END,
			paused_reason=CASE WHEN NOT excluded.enabled THEN NULL WHEN NOT project_agent_auto_pickup.enabled THEN NULL ELSE project_agent_auto_pickup.paused_reason END,
			failures_since=CASE WHEN excluded.enabled AND NOT project_agent_auto_pickup.enabled THEN statement_timestamp() ELSE project_agent_auto_pickup.failures_since END,
			last_error=CASE WHEN excluded.enabled AND NOT project_agent_auto_pickup.enabled THEN '' ELSE project_agent_auto_pickup.last_error END,
			last_error_at=CASE WHEN excluded.enabled AND NOT project_agent_auto_pickup.enabled THEN NULL ELSE project_agent_auto_pickup.last_error_at END,
			updated_at=statement_timestamp()`,
		tx.ProjectID, tx.Actor.WorkspaceID, in.Enabled, in.AgentId, in.ColumnId,
		in.InProgressColumnId, in.ReviewColumnId, in.DoneColumnId, in.ReviewerAgentId,
		in.MaxConcurrent, in.BlockerMode, maxRounds, mergeOnApprove, tx.Actor.UserID,
		failureLimit, dailyBudget, pickupDelay, scopeKind, st, se, sa, sl, activeSprintOnly)
	if err != nil {
		return "", err
	}
	if !in.Enabled {
		if err := cancelQueuedAuto(ctx, tx); err != nil {
			return "", err
		}
		return "Auto-pickup: off", nil
	}
	summary := fmt.Sprintf("Auto-pickup: %s from %s, at most %d at a time, blockers resolved by %s", agent, column, in.MaxConcurrent, in.BlockerMode)
	if inProgressCol != "" || reviewCol != "" {
		var flow []string
		flow = append(flow, column)
		if inProgressCol != "" {
			flow = append(flow, inProgressCol)
		}
		if reviewCol != "" {
			flow = append(flow, reviewCol)
		}
		if doneCol != "" {
			flow = append(flow, doneCol)
		}
		summary += ", flow " + strings.Join(flow, " -> ")
	}
	if reviewer != "" {
		summary += fmt.Sprintf(", reviewer %s (up to %d rounds)", reviewer, maxRounds)
		if mergeOnApprove {
			summary += ", auto-merge on approve"
		}
	}
	return summary, nil
}

func cancelQueuedAuto(ctx context.Context, tx *change.Tx) error {
	rows, err := tx.DB().Query(ctx, `WITH stopped AS (
			UPDATE agent_sessions s SET state='stopped',finished_at=statement_timestamp(),updated_at=statement_timestamp(),
				version=s.version+1,cancelled_before_start=(s.started_at IS NULL),leased_until=NULL,due_at=statement_timestamp(),failures=0
			WHERE s.workspace_id=$1 AND s.project_id=$2 AND s.state='queued' AND s.origin='auto'
			RETURNING s.id,s.workspace_id,s.project_id
		), revoked AS (
			UPDATE agent_session_tokens SET revoked_at=statement_timestamp()
			WHERE session_id IN (SELECT id FROM stopped) AND revoked_at IS NULL
		), noted AS (
			INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
			SELECT workspace_id,project_id,id,(SELECT coalesce(max(seq),0)+1 FROM agent_activities a WHERE a.session_id=stopped.id),
				'note','Cancelled because auto-pickup was turned off.',$3 FROM stopped
		)
		SELECT id FROM stopped`, tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return moveCancelledFreshBack(ctx, tx, ids)
}

func cancelQueuedAutoWorkspace(ctx context.Context, tx *change.Tx) error {
	rows, err := tx.DB().Query(ctx, `WITH stopped AS (
			UPDATE agent_sessions s SET state='stopped',finished_at=statement_timestamp(),updated_at=statement_timestamp(),
				version=s.version+1,cancelled_before_start=(s.started_at IS NULL),leased_until=NULL,due_at=statement_timestamp(),failures=0
			WHERE s.workspace_id=$1 AND s.state='queued' AND s.origin='auto'
				AND NOT EXISTS(SELECT 1 FROM project_agent_auto_pickup p
					WHERE p.workspace_id=s.workspace_id AND p.project_id=s.project_id AND p.enabled)
			RETURNING s.id,s.workspace_id,s.project_id
		), revoked AS (
			UPDATE agent_session_tokens SET revoked_at=statement_timestamp()
			WHERE session_id IN (SELECT id FROM stopped) AND revoked_at IS NULL
		), noted AS (
			INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
			SELECT workspace_id,project_id,id,(SELECT coalesce(max(seq),0)+1 FROM agent_activities a WHERE a.session_id=stopped.id),
				'note','Cancelled because auto-pickup was turned off.',$2 FROM stopped
		)
		SELECT id FROM stopped`, tx.Actor.WorkspaceID, tx.Actor.UserID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return moveCancelledFreshBack(ctx, tx, ids)
}

// moveCancelledFreshBack moves issues whose never-started fresh automatic worker
// session was cancelled back from the in-progress column to the pickup column.
func moveCancelledFreshBack(ctx context.Context, tx *change.Tx, sessionIDs []string) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	type move struct{ Project, Issue, Column, InProgress string }
	rows, err := tx.DB().Query(ctx, `SELECT DISTINCT s.project_id::text,s.issue_id::text,ap.column_id::text,ap.in_progress_column_id::text
		FROM agent_sessions s
		JOIN project_agent_auto_pickup ap ON ap.workspace_id=s.workspace_id AND ap.project_id=s.project_id
		WHERE s.workspace_id=$2 AND s.id=ANY($1::uuid[])
			AND s.role='worker' AND s.origin='auto' AND s.state='stopped'
			AND s.cancelled_before_start AND s.started_at IS NULL AND s.review_round=0
			AND ap.column_id IS NOT NULL AND ap.in_progress_column_id IS NOT NULL
			AND ap.column_id <> ap.in_progress_column_id
			AND NOT EXISTS (SELECT 1 FROM agent_sessions rs
				WHERE rs.project_id=s.project_id AND rs.issue_id=s.issue_id AND NOT rs.cancelled_before_start)`,
		sessionIDs, tx.Actor.WorkspaceID)
	if err != nil {
		return err
	}
	moves, err := pgx.CollectRows(rows, pgx.RowToStructByPos[move])
	if err != nil {
		return err
	}
	for _, m := range moves {
		ptx := *tx
		ptx.ProjectID = m.Project
		if _, err := moveIssueColumnIfIn(ctx, &ptx, m.Issue, m.Column, m.InProgress); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeError(err error) string {
	if err == nil {
		return ""
	}
	msg := "Could not start an automatic session."
	if reason, ok := change.Reason(err); ok && strings.TrimSpace(reason) != "" {
		msg = reason
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if utf8.RuneCountInString(msg) > 500 {
		msg = string([]rune(msg)[:499]) + "…"
	}
	return msg
}

// isFailurePause reports whether the project is paused by the automatic failure
// breaker. That pause gates fresh work only; reviews and rework continue.
func isFailurePause(c api.ProjectAgentAutoPickup) bool {
	return c.PausedAt != nil && c.PausedReason != nil && *c.PausedReason == api.AutoPickupPausedReasonFailures
}

// failureStreakCTE is the one definition of the failure breaker across
// progress reporting, project evaluation and pickup prechecks. Blocked and
// merge-failed sessions are outcomes, not failures.
func failureStreakCTE(projectExpr, sinceExpr string) string {
	return `ordered AS (
			SELECT s.state, row_number() OVER (ORDER BY s.finished_at DESC,s.id DESC) AS rn
			FROM agent_sessions s
			WHERE s.project_id=` + projectExpr + ` AND s.origin='auto' AND s.finished_at IS NOT NULL AND s.finished_at >= ` + sinceExpr + `
				AND s.state IN ('done','failed') AND s.outcome IS NULL
		), breaker AS (
			SELECT count(*) AS count FROM ordered o
			WHERE o.state='failed' AND NOT EXISTS (
				SELECT 1 FROM ordered p WHERE p.rn < o.rn AND p.state <> 'failed')
		)`
}

func autoFailureCount(ctx context.Context, tx *change.Tx, projectID string, since time.Time) (int, error) {
	var count int
	err := tx.DB().QueryRow(ctx, `WITH `+failureStreakCTE("$1", "$2")+` SELECT count FROM breaker`, projectID, since).Scan(&count)
	return count, err
}

func consecutiveAutoFailures(ctx context.Context, tx *change.Tx) (int, error) {
	var since time.Time
	if err := tx.DB().QueryRow(ctx, `SELECT failures_since FROM project_agent_auto_pickup WHERE project_id=$1`, tx.ProjectID).Scan(&since); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return autoFailureCount(ctx, tx, tx.ProjectID, since)
}

// consecutiveAutoBlocked counts automatic sessions that ended blocked since the
// project's last resume, with no done or ordinary failed automatic session in
// between. It drives the fresh-only blocked-backlog pause.
func consecutiveAutoBlocked(ctx context.Context, tx *change.Tx) (int, error) {
	var since time.Time
	if err := tx.DB().QueryRow(ctx, `SELECT failures_since FROM project_agent_auto_pickup WHERE project_id=$1`, tx.ProjectID).Scan(&since); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	var count int
	err := tx.DB().QueryRow(ctx, `WITH ordered AS (
			SELECT s.state,s.outcome,row_number() OVER (ORDER BY s.finished_at DESC,s.id DESC) AS rn
			FROM agent_sessions s
			WHERE s.project_id=$1 AND s.origin='auto' AND s.finished_at IS NOT NULL AND s.finished_at >= $2
				AND s.state IN ('done','failed')
		)
		SELECT count(*) FROM ordered o
		WHERE o.outcome='blocked' AND NOT EXISTS (
			SELECT 1 FROM ordered p WHERE p.rn < o.rn AND (p.state='done' OR coalesce(p.outcome,'') <> 'blocked')
		)`, tx.ProjectID, since).Scan(&count)
	return count, err
}

func autoPauseProject(ctx context.Context, tx *change.Tx, reason, errText string) error {
	var enabledBy, agentID *string
	if err := tx.DB().QueryRow(ctx, `SELECT enabled_by::text,agent_id::text FROM project_agent_auto_pickup WHERE project_id=$1`, tx.ProjectID).
		Scan(&enabledBy, &agentID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	tag, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup SET paused_at=statement_timestamp(),paused_by=NULL,
			paused_reason=$2,last_error=$3,last_error_at=statement_timestamp(),updated_at=statement_timestamp()
		WHERE project_id=$1 AND enabled AND paused_at IS NULL`, tx.ProjectID, reason, errText)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if err := record(ctx, tx, "project.agents.auto_paused", "Auto-pickup", errText); err != nil {
		return err
	}
	if enabledBy == nil || *enabledBy == "" {
		return nil
	}
	var issueID string
	err = tx.DB().QueryRow(ctx, `SELECT issue_id::text FROM agent_sessions
		WHERE project_id=$1 AND origin='auto' AND state IN ('failed','done')
		ORDER BY finished_at DESC NULLS LAST, created_at DESC, id DESC LIMIT 1`, tx.ProjectID).Scan(&issueID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.DB().QueryRow(ctx, `SELECT issue_id::text FROM agent_sessions WHERE project_id=$1 AND origin='auto'
			ORDER BY created_at DESC, id DESC LIMIT 1`, tx.ProjectID).Scan(&issueID)
	}
	if err != nil || issueID == "" {
		return nil
	}
	actor := access.Actor{WorkspaceID: tx.Actor.WorkspaceID, UserID: tx.Actor.UserID, Role: tx.Actor.Role}
	if agentID != nil && *agentID != "" && *agentID != *enabledBy {
		actor.UserID = *agentID
	}
	if actor.UserID == *enabledBy {
		// The notification table excludes self-notifications; use the latest
		// auto session's delegator when the actor is the same person.
		var delegator string
		if err := tx.DB().QueryRow(ctx, `SELECT delegated_by::text FROM agent_sessions
			WHERE project_id=$1 AND origin='auto' ORDER BY created_at DESC, id DESC LIMIT 1`, tx.ProjectID).Scan(&delegator); err == nil && delegator != "" && delegator != *enabledBy {
			actor.UserID = delegator
		}
	}
	if actor.UserID == *enabledBy {
		return nil
	}
	return notify.Send(ctx, tx.DB(), actor, tx.ProjectID, notify.Event{IssueID: issueID, Kind: "agent_failed", OwnerID: *enabledBy})
}

func stopSessionsForPause(ctx context.Context, tx *change.Tx, stop *api.AgentStopSessions, reason string) (int, error) {
	if stop == nil || *stop == api.StopSessionsNone || *stop == "" {
		return 0, nil
	}
	if *stop == api.StopSessionsAutomatic {
		return stopWhereWithOptions(ctx, tx, `s.project_id=$4 AND s.origin='auto'`, reason, tx.ProjectID, true)
	}
	return stopWhereWithOptions(ctx, tx, `s.project_id=$4`, reason, tx.ProjectID, true)
}

func (s *Service) pauseProject(ctx context.Context, tx *change.Tx, in api.SetProjectAgentsPausedInput) (any, error) {
	if in.StopSessions != nil && *in.StopSessions != "" && !in.StopSessions.Valid() {
		return nil, change.Invalid("Choose whether to stop no sessions, automatic sessions or all sessions.")
	}
	stopped := 0
	var err error
	if in.Paused {
		var exists bool
		if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_agent_auto_pickup WHERE workspace_id=$1 AND project_id=$2)`,
			tx.Actor.WorkspaceID, tx.ProjectID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists && (in.StopSessions == nil || *in.StopSessions == "" || *in.StopSessions == api.StopSessionsNone) {
			return nil, change.Invalid("Set up auto-pickup in project settings before pausing it.")
		}
		_, err = tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup SET paused_at=coalesce(paused_at,statement_timestamp()),paused_by=$3,
				paused_reason='manual',updated_at=statement_timestamp()
			WHERE workspace_id=$1 AND project_id=$2`, tx.Actor.WorkspaceID, tx.ProjectID, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
		stopped, err = stopSessionsForPause(ctx, tx, in.StopSessions, "Stopped because auto-pickup was paused.")
		if err != nil {
			return nil, err
		}
		if err := record(ctx, tx, "project.agents.paused", "Auto-pickup", "Paused"); err != nil {
			return nil, err
		}
		if in.StopSessions != nil && *in.StopSessions != api.StopSessionsNone && *in.StopSessions != "" {
			if err := record(ctx, tx, "project.agents.stopped", "Auto-pickup", fmt.Sprintf("Stopped sessions: %d", stopped)); err != nil {
				return nil, err
			}
		}
	} else {
		_, err = tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup SET paused_at=NULL,paused_by=NULL,paused_reason=NULL,
				failures_since=statement_timestamp(),last_error='',last_error_at=NULL,updated_at=statement_timestamp()
			WHERE workspace_id=$1 AND project_id=$2`, tx.Actor.WorkspaceID, tx.ProjectID)
		if err != nil {
			return nil, err
		}
		if err := record(ctx, tx, "project.agents.resumed", "Auto-pickup", "Resumed"); err != nil {
			return nil, err
		}
	}
	return s.loadProjectAgents(ctx, tx)
}

func (s *Service) setWorkspacePaused(ctx context.Context, tx *change.Tx, in api.SetAdminAgentsPausedInput) (any, error) {
	if in.StopSessions != nil && *in.StopSessions != "" && !in.StopSessions.Valid() {
		return nil, change.Invalid("Choose whether to stop no sessions, automatic sessions or all sessions.")
	}
	if in.Paused {
		_, err := tx.DB().Exec(ctx, `INSERT INTO agent_settings(workspace_id,starts_paused_at,starts_paused_by)
			VALUES ($1,statement_timestamp(),$2)
			ON CONFLICT (workspace_id) DO UPDATE SET starts_paused_at=statement_timestamp(),starts_paused_by=$2,updated_at=statement_timestamp()`,
			tx.Actor.WorkspaceID, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := tx.DB().Exec(ctx, `INSERT INTO agent_settings(workspace_id,starts_paused_at,starts_paused_by)
			VALUES ($1,NULL,NULL)
			ON CONFLICT (workspace_id) DO UPDATE SET starts_paused_at=NULL,starts_paused_by=NULL,updated_at=statement_timestamp()`,
			tx.Actor.WorkspaceID)
		if err != nil {
			return nil, err
		}
	}
	stopped := 0
	if in.Paused {
		var condition, revisionCondition, arg string
		if in.StopSessions != nil && *in.StopSessions == api.StopSessionsAll {
			condition, revisionCondition, arg = `$4::text IS NOT NULL`, `$2::text IS NOT NULL`, "all"
		} else if in.StopSessions != nil && *in.StopSessions == api.StopSessionsAutomatic {
			condition, revisionCondition, arg = `s.origin=$4`, `s.origin=$2`, string(api.AgentSessionOriginAuto)
		}
		if err := bumpWorkspaceAgentRevisions(ctx, tx, revisionCondition, arg); err != nil {
			return nil, err
		}
		if condition != "" {
			var err error
			stopped, err = stopWhereWithOptions(ctx, tx, condition, "Stopped because agents were paused for the workspace.", arg, true)
			if err != nil {
				return nil, err
			}
		}
		action := "workspace.agents.paused"
		if err := record(ctx, tx, action, "Agents", "Paused for workspace"); err != nil {
			return nil, err
		}
		if in.StopSessions != nil && *in.StopSessions != api.StopSessionsNone && *in.StopSessions != "" {
			if err := record(ctx, tx, "workspace.agents.stopped", "Agents", fmt.Sprintf("Stopped sessions: %d", stopped)); err != nil {
				return nil, err
			}
		}
	} else {
		if err := bumpWorkspaceAgentRevisions(ctx, tx, "", nil); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, "workspace.agents.resumed", "Agents", "Resumed for workspace"); err != nil {
			return nil, err
		}
	}
	var pausedAt *time.Time
	var pausedBy *api.Person
	var id, name *string
	err := tx.DB().QueryRow(ctx, `SELECT st.starts_paused_at,u.id,u.name FROM agent_settings st
		LEFT JOIN users u ON u.id=st.starts_paused_by WHERE st.workspace_id=$1`, tx.Actor.WorkspaceID).Scan(&pausedAt, &id, &name)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if id != nil && name != nil {
		pausedBy = &api.Person{Id: *id, Name: *name}
	}
	return api.AdminAgentsPauseState{Paused: pausedAt != nil, PausedAt: pausedAt, PausedBy: pausedBy, Stopped: stopped}, nil
}

func (s *Service) setIssueHold(ctx context.Context, tx *change.Tx, in api.IssueAgentHoldInput, issue string) (any, error) {
	var issueKey string
	err := tx.DB().QueryRow(ctx, `SELECT p.key||'-'||i.number FROM issues i JOIN projects p ON p.id=i.project_id
		WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL`, tx.ProjectID, issue).Scan(&issueKey)
	if err != nil {
		return nil, err
	}
	if in.Held {
		_, err = tx.DB().Exec(ctx, `INSERT INTO agent_issue_holds(workspace_id,project_id,issue_id,held_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (project_id,issue_id) DO UPDATE SET held_by=excluded.held_by,held_at=statement_timestamp()`,
			tx.Actor.WorkspaceID, tx.ProjectID, issue, tx.Actor.UserID)
		if err != nil {
			return nil, err
		}
		if _, err := stopWhereWithOptions(ctx, tx,
			`s.issue_id=$4 AND s.origin='auto' AND s.state='queued' AND s.started_at IS NULL`,
			"Cancelled because the issue was put on hold.", issue, true); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, "issue.agent_held", issueKey, "Held agents on this issue"); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.DB().Exec(ctx, `DELETE FROM agent_issue_holds WHERE project_id=$1 AND issue_id=$2`, tx.ProjectID, issue); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, "issue.agent_unheld", issueKey, "Released agents on this issue"); err != nil {
			return nil, err
		}
	}
	out := api.IssueAgentHold{IssueId: issue, Held: in.Held}
	var heldAt *time.Time
	var uid, uname *string
	err = tx.DB().QueryRow(ctx, `SELECT h.held_at,u.id,u.name FROM agent_issue_holds h LEFT JOIN users u ON u.id=h.held_by
		WHERE h.project_id=$1 AND h.issue_id=$2`, tx.ProjectID, issue).Scan(&heldAt, &uid, &uname)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if heldAt != nil {
		out.HeldAt = heldAt
	}
	if uid != nil && uname != nil {
		out.HeldBy = &api.Person{Id: *uid, Name: *uname}
	}
	return out, nil
}

func (s *Service) activity(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	if err := authorizeRead(ctx, tx, projects.ResolveByKey(r.PathValue("key"))); err != nil {
		return nil, err
	}
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return nil, err
	}
	return s.buildActivity(ctx, tx, c)
}

func (s *Service) buildActivity(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup) (api.ProjectAgentActivity, error) {
	var workspacePaused bool
	if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_settings WHERE workspace_id=$1 AND starts_paused_at IS NOT NULL)`,
		tx.Actor.WorkspaceID).Scan(&workspacePaused); err != nil {
		return api.ProjectAgentActivity{}, err
	}
	inFlight, err := s.inFlightIssues(ctx, tx, c)
	if err != nil {
		return api.ProjectAgentActivity{}, err
	}
	var workspaceActive int
	if err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE workspace_id=$1 AND (state IN ('working','needs_reply') OR state='queued' AND leased_until>statement_timestamp())`,
		tx.Actor.WorkspaceID).Scan(&workspaceActive); err != nil {
		return api.ProjectAgentActivity{}, err
	}
	today, seven, projected, err := projectDailySpend(ctx, tx)
	if err != nil {
		return api.ProjectAgentActivity{}, err
	}
	evals, err := s.evaluateIssues(ctx, tx, c, "", false)
	if err != nil {
		return api.ProjectAgentActivity{}, err
	}
	issues := make([]api.IssueAutoPickup, 0, len(evals))
	for _, e := range evals {
		if e.kind == "" {
			continue
		}
		issues = append(issues, e.result)
	}
	var workerCost, reviewerCost int
	if c.AgentId != nil && change.ValidID(*c.AgentId) {
		_ = tx.DB().QueryRow(ctx, `SELECT max_cost_cents FROM agent_profiles WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, *c.AgentId).Scan(&workerCost)
	}
	if c.ReviewerAgentId != nil && change.ValidID(*c.ReviewerAgentId) {
		_ = tx.DB().QueryRow(ctx, `SELECT max_cost_cents FROM agent_profiles WHERE workspace_id=$1 AND id=$2`, tx.Actor.WorkspaceID, *c.ReviewerAgentId).Scan(&reviewerCost)
	}
	maxCostPerIssue := workerCost
	if c.ReviewerAgentId != nil && c.MaxReviewRounds > 0 {
		// Initial worker run + up to maxReviewRounds reviews and (maxReviewRounds - 1) rework runs.
		maxCostPerIssue = workerCost*c.MaxReviewRounds + reviewerCost*c.MaxReviewRounds
	}
	maxSingleCost := max(workerCost, reviewerCost)
	reached := dailyBudgetReached(c.DailyBudgetCents, projected, maxSingleCost)

	var unavailableReason *string
	if c.Enabled && c.AgentId != nil && change.ValidID(*c.AgentId) {
		if avail, err := s.agentAvailability(ctx, tx, c, *c.AgentId); err == nil && avail.state == api.AutoPickupUnavailable && avail.reason != "" {
			r := avail.reason
			unavailableReason = &r
		}
	} else if !s.available() {
		r := "Agents cannot run on this server yet."
		unavailableReason = &r
	}

	runningRows, err := tx.DB().Query(ctx, sessionQuery+`AND s.`+unfinished+` ORDER BY s.created_at DESC,s.id DESC LIMIT 50`, tx.ProjectID)
	if err != nil {
		return api.ProjectAgentActivity{}, err
	}
	running := []api.AgentSession{}
	for runningRows.Next() {
		item, err := scanSession(runningRows)
		if err != nil {
			runningRows.Close()
			return api.ProjectAgentActivity{}, err
		}
		running = append(running, item)
	}
	if err := runningRows.Err(); err != nil {
		runningRows.Close()
		return api.ProjectAgentActivity{}, err
	}
	runningRows.Close()

	// Needs attention: latest session per open issue that is failed, a stopped
	// review, a review that hit max_review_rounds with changes requested, or
	// automatic work that finished while its card could not be advanced.
	conditions := []string{
		`s.state='failed'`,
		`s.outcome='merge_failed'`,
		`(s.role='worker' AND s.state='stopped')`,
		`(s.role='review' AND s.state='stopped')`,
		`(s.role='review' AND s.state='done' AND s.review_verdict='changes_requested' AND s.review_round >= $2)`,
	}
	reviewerUnavailable := false
	if c.ReviewColumnId != nil {
		if c.ReviewerAgentId == nil || !change.ValidID(*c.ReviewerAgentId) {
			reviewerUnavailable = true
		} else if avail, err := s.agentAvailability(ctx, tx, c, *c.ReviewerAgentId); err != nil {
			return api.ProjectAgentActivity{}, err
		} else {
			reviewerUnavailable = avail.state != ""
		}
	}
	attentionArgs := []any{tx.ProjectID, max(c.MaxReviewRounds, 1)}
	if c.ReviewColumnId != nil {
		attentionArgs = append(attentionArgs, *c.ReviewColumnId)
		reviewIdx := len(attentionArgs)
		var workerCols []string
		if c.InProgressColumnId != nil {
			attentionArgs = append(attentionArgs, *c.InProgressColumnId)
			workerCols = append(workerCols, `i.column_id=$`+strconv.Itoa(len(attentionArgs))+`::uuid`)
		}
		if c.ColumnId != nil {
			attentionArgs = append(attentionArgs, *c.ColumnId)
			workerCols = append(workerCols, `i.column_id=$`+strconv.Itoa(len(attentionArgs))+`::uuid`)
		}
		if len(workerCols) > 0 {
			conditions = append(conditions, `(s.origin='auto' AND s.role='worker' AND s.state='done' AND (`+strings.Join(workerCols, " OR ")+`))`)
		}
		conditions = append(conditions, `(s.origin='auto' AND s.role='review' AND s.state='done' AND i.column_id=$`+strconv.Itoa(reviewIdx)+`::uuid)`)
		if reviewerUnavailable {
			conditions = append(conditions, `(s.origin='auto' AND s.role='worker' AND s.state='done' AND i.column_id=$`+strconv.Itoa(reviewIdx)+`::uuid)`)
		}
	}
	attentionRows, err := tx.DB().Query(ctx, `WITH latest AS (
			SELECT DISTINCT ON (s.issue_id) s.id
			FROM agent_sessions s
			JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id AND i.deleted_at IS NULL
			JOIN columns col ON col.project_id=i.project_id AND col.id=i.column_id AND col.category<>'done'
			WHERE s.project_id=$1 AND NOT s.cancelled_before_start
			ORDER BY s.issue_id, s.created_at DESC, s.id DESC
		) `+sessionQuery+`AND s.id IN (SELECT id FROM latest)
		AND (`+strings.Join(conditions, " OR ")+`)
		ORDER BY s.updated_at DESC, s.id DESC LIMIT 50`, attentionArgs...)
	if err != nil {
		return api.ProjectAgentActivity{}, err
	}
	attention := []api.AgentSession{}
	for attentionRows.Next() {
		item, err := scanSession(attentionRows)
		if err != nil {
			attentionRows.Close()
			return api.ProjectAgentActivity{}, err
		}
		attention = append(attention, item)
	}
	if err := attentionRows.Err(); err != nil {
		attentionRows.Close()
		return api.ProjectAgentActivity{}, err
	}
	attentionRows.Close()
	filtered := attention[:0]
	for _, item := range attention {
		if item.State == api.AgentSessionFailed && item.Outcome != nil && *item.Outcome == api.AgentOutcomeBlocked {
			autoRecover, err := blockedWillAutoRecover(ctx, tx, item.Id)
			if err != nil {
				return api.ProjectAgentActivity{}, err
			}
			if autoRecover {
				continue
			}
		}
		filtered = append(filtered, item)
	}
	attention = filtered
	for i := range attention {
		item := &attention[i]
		col, err := loadIssueColumnState(ctx, tx, item.IssueId)
		if err != nil {
			return api.ProjectAgentActivity{}, err
		}
		reason := attentionReason(ctx, tx, item.Id)
		item.AttentionReason = &reason
		hasPR, rearmed, err := loadIssueRearmFlags(ctx, tx, item.IssueId, item)
		if err != nil {
			return api.ProjectAgentActivity{}, err
		}
		item.NextAction = computeNextAction(nextActionInput{
			session: item, columnID: col.columnID, columnCategory: col.category, pickup: c,
			workspacePaused: workspacePaused, held: col.held, flagged: col.flagged, available: s.available(),
			maxReviewRounds: c.MaxReviewRounds, hasPR: hasPR, rearmed: rearmed,
		})
	}

	return api.ProjectAgentActivity{
		AutoPickup:           c,
		WorkspacePaused:      workspacePaused,
		UnavailableReason:    unavailableReason,
		ActiveSessions:       inFlight,
		WorkspaceActive:      workspaceActive,
		WorkspaceMax:         MaxRunning,
		TodayCents:           today,
		SevenDayCents:        seven,
		ProjectedTodayCents:  projected,
		DailyBudgetReached:   reached,
		MaxCostPerIssueCents: maxCostPerIssue,
		RunningSessions:      running,
		NeedsAttention:       attention,
		Issues:               issues,
	}, nil
}

func parseOptionalBool(v url.Values, name string, dst *bool) error {
	if !v.Has(name) {
		return nil
	}
	if len(v[name]) != 1 {
		return change.Invalid("Choose a valid preview setting.")
	}
	b, err := strconv.ParseBool(v.Get(name))
	if err != nil {
		return change.Invalid("Choose a valid preview setting.")
	}
	*dst = b
	return nil
}

func parseOptionalInt(v url.Values, name string, dst *int) error {
	if !v.Has(name) {
		return nil
	}
	if len(v[name]) != 1 {
		return change.Invalid("Choose a valid preview setting.")
	}
	n, err := strconv.Atoi(v.Get(name))
	if err != nil {
		return change.Invalid("Choose a valid preview setting.")
	}
	*dst = n
	return nil
}

func (s *Service) preview(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	if err := authorizeRead(ctx, tx, projects.ResolveByKey(r.PathValue("key"))); err != nil {
		return nil, err
	}
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return nil, err
	}
	savedEnabled := c.Enabled
	var actorName string
	if err := tx.DB().QueryRow(ctx, `SELECT name FROM users WHERE id=$1`, tx.Actor.UserID).Scan(&actorName); err != nil {
		return nil, err
	}
	c.EnabledBy = &api.Person{Id: tx.Actor.UserID, Name: actorName}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, change.Invalid("Choose valid preview settings.")
	}
	for k := range q {
		switch k {
		case "enabled", "agentId", "columnId", "inProgressColumnId", "reviewColumnId", "doneColumnId",
			"reviewerAgentId", "maxConcurrent", "blockerMode", "maxReviewRounds", "mergeOnApprove", "failureLimit",
			"dailyBudgetCents", "pickupDelaySeconds", "scopeKind", "scopeType", "scopeEpicId", "scopeAssigneeId",
			"scopeLabelId", "activeSprintOnly":
		default:
			return nil, change.Invalid("Choose valid preview settings.")
		}
		if len(q[k]) != 1 {
			return nil, change.Invalid("Choose valid preview settings.")
		}
	}
	if err := parseOptionalBool(q, "enabled", &c.Enabled); err != nil {
		return nil, err
	}
	if err := parseOptionalBool(q, "mergeOnApprove", &c.MergeOnApprove); err != nil {
		return nil, err
	}
	if err := parseOptionalBool(q, "activeSprintOnly", &c.ActiveSprintOnly); err != nil {
		return nil, err
	}
	for name, dst := range map[string]**string{
		"agentId": &c.AgentId, "columnId": &c.ColumnId, "inProgressColumnId": &c.InProgressColumnId,
		"reviewColumnId": &c.ReviewColumnId, "doneColumnId": &c.DoneColumnId, "reviewerAgentId": &c.ReviewerAgentId,
		"scopeEpicId": &c.ScopeEpicId, "scopeAssigneeId": &c.ScopeAssigneeId, "scopeLabelId": &c.ScopeLabelId,
	} {
		if q.Has(name) {
			if q.Get(name) == "" {
				*dst = nil
				continue
			}
			if !change.ValidID(q.Get(name)) {
				return nil, change.Invalid("Choose valid preview settings.")
			}
			v := strings.ToLower(q.Get(name))
			*dst = &v
		}
	}
	if q.Has("blockerMode") {
		c.BlockerMode = api.AutoPickupBlockerMode(q.Get("blockerMode"))
		if !c.BlockerMode.Valid() {
			return nil, change.Invalid("Choose a valid blocker mode.")
		}
	}
	if q.Has("scopeKind") {
		c.ScopeKind = api.AutoPickupScopeKind(q.Get("scopeKind"))
		if !c.ScopeKind.Valid() {
			return nil, change.Invalid("Choose a valid auto-pickup scope.")
		}
	}
	if q.Has("scopeType") {
		if q.Get("scopeType") == "" {
			c.ScopeType = nil
		} else {
			v := api.ProjectAgentAutoPickupScopeType(q.Get("scopeType"))
			if v != "story" && v != "task" && v != "bug" {
				return nil, change.Invalid("Choose story, task or bug for the auto-pickup scope.")
			}
			c.ScopeType = &v
		}
	}
	if err := parseOptionalInt(q, "maxConcurrent", &c.MaxConcurrent); err != nil {
		return nil, err
	}
	if err := parseOptionalInt(q, "maxReviewRounds", &c.MaxReviewRounds); err != nil {
		return nil, err
	}
	if err := parseOptionalInt(q, "failureLimit", &c.FailureLimit); err != nil {
		return nil, err
	}
	if err := parseOptionalInt(q, "pickupDelaySeconds", &c.PickupDelaySeconds); err != nil {
		return nil, err
	}
	if q.Has("dailyBudgetCents") {
		if q.Get("dailyBudgetCents") == "" {
			c.DailyBudgetCents = nil
		} else {
			n, err := strconv.Atoi(q.Get("dailyBudgetCents"))
			if err != nil || n < 1 || n > 10000000 {
				return nil, change.Invalid("Choose a valid daily budget.")
			}
			c.DailyBudgetCents = &n
		}
	}
	if c.MaxConcurrent < 1 || c.MaxConcurrent > 5 || c.MaxReviewRounds < 1 || c.MaxReviewRounds > 10 ||
		c.FailureLimit < 1 || c.FailureLimit > 10 || c.PickupDelaySeconds < 0 || c.PickupDelaySeconds > 86400 {
		return nil, change.Invalid("Choose valid preview settings.")
	}
	if c.Enabled && !savedEnabled {
		c.PausedAt = nil
		c.PausedBy = nil
		c.PausedReason = nil
	}
	return s.buildActivity(ctx, tx, c)
}

func (s *Service) sessionHistory(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	if err := authorizeRead(ctx, tx, projects.ResolveByKey(r.PathValue("key"))); err != nil {
		return nil, err
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, change.Invalid("Use valid session filters.")
	}
	for k := range q {
		if k != "before" && k != "state" && k != "limit" {
			return nil, change.Invalid("Use valid session filters.")
		}
		if len(q[k]) != 1 {
			return nil, change.Invalid("Use valid session filters.")
		}
	}
	state := q.Get("state")
	if state == "" {
		state = "all"
	}
	if state != "all" && state != "done" && state != "failed" && state != "stopped" {
		return nil, change.Invalid("Choose a valid session state.")
	}
	limit := 20
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return nil, change.Invalid("Choose a limit between 1 and 100.")
		}
	}
	query := sessionQuery + `AND i.deleted_at IS NULL AND s.project_id=$2`
	args := []any{tx.ProjectID, tx.ProjectID}
	if state != "all" {
		query += ` AND s.state=$3`
		args = append(args, state)
	}
	if q.Has("before") {
		before := strings.ToLower(q.Get("before"))
		if !change.ValidID(before) {
			return nil, change.Invalid("Use a valid session cursor.")
		}
		var created time.Time
		err := tx.DB().QueryRow(ctx, `SELECT created_at FROM agent_sessions WHERE project_id=$1 AND id=$2`, tx.ProjectID, before).Scan(&created)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, change.Invalid("Use a valid session cursor.")
		}
		if err != nil {
			return nil, err
		}
		args = append(args, created, before)
		query += ` AND (s.created_at,s.id) < ($` + strconv.Itoa(len(args)-1) + `,$` + strconv.Itoa(len(args)) + `)`
	}
	query += ` ORDER BY s.created_at DESC,s.id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit+1)
	rows, err := tx.DB().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	items := []api.AgentSession{}
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	page := api.AgentSessionPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		next := page.Items[limit-1].Id
		page.NextBefore = &next
	}
	if len(page.Items) > 0 {
		c, err := loadAutoPickup(ctx, tx)
		if err != nil {
			return nil, err
		}
		paused, err := workspacePaused(ctx, tx)
		if err != nil {
			return nil, err
		}
		latest := map[string]string{}
		lrows, err := tx.DB().Query(ctx, `SELECT DISTINCT ON (issue_id) issue_id::text,id::text FROM agent_sessions
			WHERE project_id=$1 AND NOT cancelled_before_start
			ORDER BY issue_id,created_at DESC,id DESC`, tx.ProjectID)
		if err != nil {
			return nil, err
		}
		for lrows.Next() {
			var issueID, sessionID string
			if err := lrows.Scan(&issueID, &sessionID); err != nil {
				lrows.Close()
				return nil, err
			}
			latest[issueID] = sessionID
		}
		if err := lrows.Err(); err != nil {
			lrows.Close()
			return nil, err
		}
		lrows.Close()
		for i := range page.Items {
			item := &page.Items[i]
			if latest[item.IssueId] != item.Id {
				continue
			}
			col, err := loadIssueColumnState(ctx, tx, item.IssueId)
			if err != nil {
				return nil, err
			}
			hasPR, rearmed, err := loadIssueRearmFlags(ctx, tx, item.IssueId, item)
			if err != nil {
				return nil, err
			}
			item.NextAction = computeNextAction(nextActionInput{
				session: item, columnID: col.columnID, columnCategory: col.category, pickup: c,
				workspacePaused: paused, held: col.held, flagged: col.flagged, available: s.available(),
				maxReviewRounds: c.MaxReviewRounds, hasPR: hasPR, rearmed: rearmed,
			})
		}
	}
	return page, nil
}

func (s *Service) tickProject(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	if s.options.Runner != RunnerFake {
		return nil, change.NotFound
	}
	if err := authorizeRead(ctx, tx, projects.ResolveByKey(r.PathValue("key"))); err != nil {
		return nil, err
	}
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !c.Enabled || c.EnabledBy == nil {
		return api.AutoPickupTickResult{}, nil
	}
	as := *tx
	as.Actor.UserID = c.EnabledBy.Id
	as.Actor.Role = "member"
	if c.PausedAt == nil {
		consecutive, err := consecutiveAutoFailures(ctx, &as)
		if err != nil {
			return nil, err
		}
		if consecutive >= c.FailureLimit {
			errText := "Automatic sessions keep failing."
			if c.LastError != nil && strings.TrimSpace(*c.LastError) != "" {
				errText = strings.TrimSpace(*c.LastError)
			}
			if err := autoPauseProject(ctx, &as, "failures", errText); err != nil {
				return nil, err
			}
			return api.AutoPickupTickResult{}, nil
		}
	}
	evals, err := s.evaluateIssues(ctx, &as, c, "", true)
	if err != nil {
		return nil, err
	}
	inFlight, err := s.inFlightIssues(ctx, &as, c)
	if err != nil {
		return nil, err
	}
	finishBusy, err := finishBusySessions(ctx, &as)
	if err != nil {
		return nil, err
	}
	started := 0
	for _, kind := range []string{"review", "rework", "fresh"} {
		for _, e := range evals {
			if e.kind != kind || e.result.State != api.AutoPickupReady {
				continue
			}
			if kind == "review" || kind == "rework" {
				if finishBusy >= c.MaxConcurrent {
					break
				}
			} else if inFlight >= c.MaxConcurrent {
				break
			}
			if err := s.startEvaluated(ctx, &as, c, e); err != nil {
				if _, refused := change.Reason(err); refused {
					continue
				}
				return nil, err
			}
			started++
			if kind == "review" || kind == "rework" {
				finishBusy++
			} else {
				inFlight++
			}
		}
	}
	if started > 0 {
		if _, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup SET last_error='',last_error_at=NULL WHERE project_id=$1`, tx.ProjectID); err != nil {
			return nil, err
		}
	}
	return api.AutoPickupTickResult{Started: started}, nil
}

func (s *Service) startEvaluated(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup, e pickupEvaluation) error {
	var agentID string
	o := startOptions{origin: api.AgentSessionOriginAuto, cycle: 1}
	switch e.kind {
	case "review":
		if c.ReviewerAgentId == nil {
			return nil
		}
		agentID = *c.ReviewerAgentId
		round := e.issue.PriorReviewsInCycle + 1
		cycle := e.issue.LatestCycle
		if reviewNewCycle(e.issue) {
			round = 1
			cycle = max(e.issue.MaxCycle, e.issue.LatestCycle) + 1
		}
		o.verb = "Auto-picked for review by"
		o.suffix = " (round " + strconv.Itoa(round) + ")"
		o.action = "agent.review_picked"
		o.role = api.AgentSessionRoleReview
		o.reviewRound = round
		o.cycle = cycle
	case "rework":
		if c.AgentId == nil {
			return nil
		}
		agentID = *c.AgentId
		o.verb = "Auto-picked for rework by"
		o.suffix = " (after review round " + strconv.Itoa(e.issue.LatestReviewRound) + ")"
		o.action = "agent.rework_picked"
		o.role = api.AgentSessionRoleWorker
		o.reviewRound = e.issue.LatestReviewRound
		o.cycle = e.issue.LatestCycle
	case "fresh":
		if c.AgentId == nil || c.ColumnId == nil {
			return nil
		}
		agentID = *c.AgentId
		o.verb = "Auto-picked by"
		o.action = "agent.auto_picked"
		o.role = api.AgentSessionRoleWorker
		if e.issue.PriorSessionCount > 0 {
			if e.issue.LatestOutcome == string(api.AgentOutcomeBlocked) && !issueRearmed(e.issue) {
				o.cycle = max(e.issue.LatestCycle, 1)
			} else {
				o.cycle = max(e.issue.MaxCycle, e.issue.LatestCycle) + 1
			}
		}
		if e.hadBlockers {
			o.suffix = " (all blockers resolved)"
		}
	default:
		return nil
	}
	if _, err := s.startSessionWith(ctx, tx, e.issue.ID, agentID, "", o); err != nil {
		return err
	}
	if e.kind == "fresh" && c.InProgressColumnId != nil && c.ColumnId != nil {
		if _, err := moveIssueColumnIfIn(ctx, tx, e.issue.ID, *c.InProgressColumnId, *c.ColumnId); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) adminSessions(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	if err := tx.Check(ctx, "", workspaceAdmin); err != nil {
		return nil, err
	}
	out := api.AdminAgentSessions{
		WorkspaceMax:       MaxRunning,
		Items:              []api.AdminAgentSession{},
		AutoPickupProjects: []api.AdminAutoPickupProject{},
	}
	var pausedAt *time.Time
	var pausedByID, pausedByName *string
	err := tx.DB().QueryRow(ctx, `SELECT st.starts_paused_at,u.id,u.name FROM agent_settings st
		LEFT JOIN users u ON u.id=st.starts_paused_by WHERE st.workspace_id=$1`, tx.Actor.WorkspaceID).
		Scan(&pausedAt, &pausedByID, &pausedByName)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	out.WorkspacePaused = pausedAt != nil
	out.WorkspacePausedAt = pausedAt
	if pausedByID != nil && pausedByName != nil {
		out.WorkspacePausedBy = &api.Person{Id: *pausedByID, Name: *pausedByName}
	}
	if err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE workspace_id=$1 AND (state IN ('working','needs_reply') OR state='queued' AND leased_until>statement_timestamp())`,
		tx.Actor.WorkspaceID).Scan(&out.WorkspaceActive); err != nil {
		return nil, err
	}
	if err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions s JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		JOIN projects p ON p.id=s.project_id
		WHERE s.workspace_id=$1 AND s.`+unfinished+` AND i.deleted_at IS NULL AND p.visibility<>'workspace'
		AND NOT EXISTS (SELECT 1 FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2)`,
		tx.Actor.WorkspaceID, tx.Actor.UserID).Scan(&out.RestrictedSessions); err != nil {
		return nil, err
	}
	if err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM project_agent_auto_pickup ap JOIN projects p ON p.id=ap.project_id
		WHERE ap.workspace_id=$1 AND p.visibility<>'workspace'
		AND NOT EXISTS (SELECT 1 FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2)`,
		tx.Actor.WorkspaceID, tx.Actor.UserID).Scan(&out.RestrictedAutoPickupProjects); err != nil {
		return nil, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT s.id,s.issue_id,p.key||'-'||i.number,s.state,s.role,s.origin,s.cycle,
			u.id,u.name,coalesce(u.avatar_color,''),d.id,d.name,p.id,p.key,p.name,s.created_at,s.started_at,s.updated_at,s.finished_at,
			s.cost_cents,s.active_seconds,s.outcome
		FROM agent_sessions s JOIN projects p ON p.id=s.project_id
		JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		JOIN users u ON u.id=s.agent_id JOIN users d ON d.id=s.delegated_by
		WHERE s.workspace_id=$1 AND s.`+unfinished+` AND i.deleted_at IS NULL
			AND (p.visibility='workspace' OR EXISTS (
			SELECT 1 FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))
		ORDER BY s.created_at DESC,s.id DESC LIMIT 200`, tx.Actor.WorkspaceID, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item api.AdminAgentSession
		var avatar string
		var active int
		if err := rows.Scan(&item.Id, &item.IssueId, &item.IssueKey, &item.State, &item.Role, &item.Origin, &item.Cycle,
			&item.Agent.Id, &item.Agent.Name, &avatar, &item.DelegatedBy.Id, &item.DelegatedBy.Name,
			&item.ProjectId, &item.ProjectKey, &item.ProjectName, &item.CreatedAt, &item.StartedAt, &item.UpdatedAt,
			&item.FinishedAt, &item.CostCents, &active, &item.Outcome); err != nil {
			rows.Close()
			return nil, err
		}
		item.Agent.AvatarColor = avatar
		item.ActiveSeconds = &active
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	arows, err := tx.DB().Query(ctx, `SELECT p.id,p.key,p.name,ap.enabled,u.id,u.name,coalesce(u.avatar_color,''),ap.paused_at,ap.paused_reason
		FROM project_agent_auto_pickup ap JOIN projects p ON p.id=ap.project_id
		LEFT JOIN users u ON u.id=ap.agent_id
		WHERE ap.workspace_id=$1 AND (p.visibility='workspace' OR EXISTS (
			SELECT 1 FROM project_access a WHERE a.project_id=p.id AND a.user_id=$2))
		ORDER BY p.key`, tx.Actor.WorkspaceID, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var item api.AdminAutoPickupProject
		var agentID, agentName, avatar, reason *string
		if err := arows.Scan(&item.Id, &item.Key, &item.Name, &item.Enabled, &agentID, &agentName, &avatar, &item.PausedAt, &reason); err != nil {
			arows.Close()
			return nil, err
		}
		if agentID != nil && agentName != nil {
			item.Agent = &api.Agent{Id: *agentID, Name: *agentName}
			if avatar != nil {
				item.Agent.AvatarColor = *avatar
			}
		}
		if reason != nil {
			r := api.AdminAutoPickupProjectPausedReason(*reason)
			item.PausedReason = &r
		}
		out.AutoPickupProjects = append(out.AutoPickupProjects, item)
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return nil, err
	}
	arows.Close()
	return out, nil
}

func attentionReason(ctx context.Context, tx *change.Tx, sessionID string) string {
	var body string
	err := tx.DB().QueryRow(ctx, `SELECT body FROM agent_activities
		WHERE project_id=$1 AND session_id=$2 AND kind IN ('error','note')
		ORDER BY seq DESC LIMIT 1`, tx.ProjectID, sessionID).Scan(&body)
	if err == nil {
		if clipped := clipLastError(body); clipped != "" {
			return clipped
		}
	}
	return "The session needs a person."
}

func clipLastError(text string) string {
	text = strings.ToValidUTF8(text, "")
	for line := range strings.Lines(text) {
		if trimmed := strings.Join(strings.Fields(line), " "); trimmed != "" {
			text = trimmed
			break
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > 160 {
		text = strings.TrimSpace(string([]rune(text)[:159])) + "…"
	}
	return text
}

func bumpWorkspaceAgentRevisions(ctx context.Context, tx *change.Tx, sessionCondition string, arg any) error {
	query := `UPDATE projects SET revision=revision+1 WHERE workspace_id=$1 AND id IN (
		SELECT project_id FROM project_agent_auto_pickup WHERE workspace_id=$1 AND enabled)`
	args := []any{tx.Actor.WorkspaceID}
	if sessionCondition != "" {
		query += ` OR id IN (SELECT s.project_id FROM agent_sessions s
			WHERE s.workspace_id=$1 AND s.` + unfinished + ` AND ` + sessionCondition + `)`
		args = append(args, arg)
	}
	_, err := tx.DB().Exec(ctx, query, args...)
	return err
}

func blockedWillAutoRecover(ctx context.Context, tx *change.Tx, sessionID string) (bool, error) {
	var issueID string
	var eligible bool
	err := tx.DB().QueryRow(ctx, `SELECT s.issue_id::text,
			s.outcome='blocked' AND cardinality(s.blocked_on)>0
			AND (SELECT count(*) FROM agent_sessions bs WHERE bs.project_id=s.project_id AND bs.issue_id=s.issue_id
				AND bs.outcome='blocked' AND bs.cycle=coalesce(s.cycle,1)) <= 2
			AND NOT EXISTS (SELECT 1 FROM unnest(s.blocked_on) bid
				LEFT JOIN issues bi ON bi.project_id=s.project_id AND bi.id=bid AND bi.deleted_at IS NULL
				WHERE bi.id IS NULL)
		FROM agent_sessions s WHERE s.project_id=$1 AND s.id=$2`, tx.ProjectID, sessionID).Scan(&issueID, &eligible)
	if err != nil || !eligible {
		return false, err
	}
	cycle, err := blockedOnCycle(ctx, tx, issueID)
	if err != nil {
		return false, err
	}
	return !cycle, nil
}

func workspacePaused(ctx context.Context, tx *change.Tx) (bool, error) {
	var paused bool
	err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_settings WHERE workspace_id=$1 AND starts_paused_at IS NOT NULL)`,
		tx.Actor.WorkspaceID).Scan(&paused)
	return paused, err
}

func issueBlockedForAgents(ctx context.Context, tx *change.Tx, issueID string) (flagged, held bool, err error) {
	err = tx.DB().QueryRow(ctx, `SELECT i.flagged,
		EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
		FROM issues i WHERE i.project_id=$1 AND i.id=$2`, tx.ProjectID, issueID).Scan(&flagged, &held)
	return
}
