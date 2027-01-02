package agents

import (
	"context"
	"strings"
	"time"

	"still/internal/api"
	"still/internal/change"
)

// nextActionInput is everything the server needs to decide the one next action
// for an issue. The server owns this decision so the UI only renders the label
// and disabled reason.
type nextActionInput struct {
	session         *api.AgentSession
	columnID        string
	columnCategory  string
	pickup          api.ProjectAgentAutoPickup
	workspacePaused bool
	held            bool
	flagged         bool
	available       bool
	maxReviewRounds int
	hasPR           bool
	rearmed         bool
}

func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

type issueColumnState struct {
	columnID string
	category string
	flagged  bool
	held     bool
}

func loadIssueColumnState(ctx context.Context, tx *change.Tx, issue string) (issueColumnState, error) {
	var out issueColumnState
	err := tx.DB().QueryRow(ctx, `SELECT i.column_id::text,coalesce(col.category,''),i.flagged,
			EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
		FROM issues i LEFT JOIN columns col ON col.project_id=i.project_id AND col.id=i.column_id
		WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL`, tx.ProjectID, issue).
		Scan(&out.columnID, &out.category, &out.flagged, &out.held)
	return out, err
}

func startsSession(kind api.AgentNextActionKind) bool {
	switch kind {
	case api.AgentActionStartReview, api.AgentActionSendToReview, api.AgentActionRetryMerge,
		api.AgentActionStartRework, api.AgentActionRetryWorker, api.AgentActionRetryReview,
		api.AgentActionRunAnyway, api.AgentActionResume, api.AgentActionResumeAndRetry:
		return kind != api.AgentActionRetryMerge && kind != api.AgentActionResume
	}
	return false
}

func pauseBlocksAction(c api.ProjectAgentAutoPickup, kind api.AgentNextActionKind, session *api.AgentSession) bool {
	if c.PausedAt == nil {
		return false
	}
	if isFailurePause(c) {
		if session != nil && session.Role == api.AgentSessionRoleWorker && session.ReviewRound > 0 {
			return false
		}
		switch kind {
		case api.AgentActionStartReview, api.AgentActionSendToReview,
			api.AgentActionStartRework, api.AgentActionRetryReview:
			return false
		}
	}
	return startsSession(kind)
}

func loadIssueRearmFlags(ctx context.Context, tx *change.Tx, issueID string, session *api.AgentSession) (hasPR, rearmed bool, err error) {
	var rearmedAt *time.Time
	err = tx.DB().QueryRow(ctx, `SELECT i.agent_rearmed_at,
			EXISTS(SELECT 1 FROM agent_session_repositories r
				JOIN agent_sessions ws ON ws.project_id=r.project_id AND ws.id=r.session_id
				WHERE ws.project_id=i.project_id AND ws.issue_id=i.id AND ws.role='worker' AND ws.state='done'
					AND r.pull_url IS NOT NULL)
		FROM issues i WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL`, tx.ProjectID, issueID).Scan(&rearmedAt, &hasPR)
	if err != nil {
		return false, false, err
	}
	if session != nil && rearmedAt != nil && rearmedAt.After(session.CreatedAt) {
		rearmed = true
	}
	return hasPR, rearmed, nil
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// computeNextAction returns the authoritative next action for an issue, or nil
// when there is nothing left to do (for example a Done issue).
func computeNextAction(in nextActionInput) *api.AgentNextAction {
	s := in.session
	if s == nil {
		return nil
	}
	if in.columnCategory == string(api.Done) {
		return nil
	}
	if s.State == api.AgentSessionQueued || s.State == api.AgentSessionWorking || s.State == api.AgentSessionNeedsReply {
		return &api.AgentNextAction{Kind: api.AgentActionStop, Label: "Stop"}
	}

	agentID := func(configured *string) *string {
		if configured != nil && strings.TrimSpace(*configured) != "" {
			id := strings.ToLower(strings.TrimSpace(*configured))
			return &id
		}
		if strings.TrimSpace(s.Agent.Id) != "" {
			id := strings.ToLower(s.Agent.Id)
			return &id
		}
		return nil
	}
	workerID := agentID(in.pickup.AgentId)
	reviewerID := agentID(in.pickup.ReviewerAgentId)
	column := strings.ToLower(in.columnID)
	reviewColumn := strings.ToLower(stringValue(in.pickup.ReviewColumnId))
	inProgress := strings.ToLower(stringValue(in.pickup.InProgressColumnId))

	var action *api.AgentNextAction
	outcome := api.AgentSessionOutcome("")
	if s.Outcome != nil {
		outcome = *s.Outcome
	}
	verdict := api.AgentReviewVerdict("")
	if s.ReviewVerdict != nil {
		verdict = *s.ReviewVerdict
	}

	switch {
	case s.Role == api.AgentSessionRoleReview && outcome == api.AgentOutcomeMergeFailed && verdict == api.AgentReviewApproved:
		action = &api.AgentNextAction{Kind: api.AgentActionRetryMerge, Label: "Retry merge"}
	case s.Role == api.AgentSessionRoleWorker && s.State == api.AgentSessionDone:
		switch {
		case in.pickup.ReviewerAgentId != nil && reviewColumn != "" && column == reviewColumn:
			action = &api.AgentNextAction{Kind: api.AgentActionStartReview, Label: "Start review", AgentId: reviewerID}
		case inProgress != "" && column == inProgress && reviewColumn != "" && reviewColumn != inProgress:
			action = &api.AgentNextAction{Kind: api.AgentActionSendToReview, Label: "Send to review", AgentId: reviewerID}
		default:
			action = &api.AgentNextAction{Kind: api.AgentActionRetryWorker, Label: "Retry", AgentId: workerID}
		}
	case s.Role == api.AgentSessionRoleWorker && outcome == api.AgentOutcomeBlocked:
		action = &api.AgentNextAction{Kind: api.AgentActionRunAnyway, Label: "Run anyway", AgentId: workerID}
	case s.Role == api.AgentSessionRoleWorker && (s.State == api.AgentSessionFailed || s.State == api.AgentSessionStopped):
		action = &api.AgentNextAction{Kind: api.AgentActionRetryWorker, Label: "Retry", AgentId: workerID}
	case s.Role == api.AgentSessionRoleReview && s.State == api.AgentSessionDone && verdict == api.AgentReviewChangesRequested:
		if in.hasPR && in.rearmed && reviewColumn != "" && column == reviewColumn {
			action = &api.AgentNextAction{Kind: api.AgentActionStartReview, Label: "Start review", AgentId: reviewerID}
			break
		}
		maxRounds := in.maxReviewRounds
		if maxRounds < 1 {
			maxRounds = defaultMaxReviewRounds
		}
		label := "Start rework"
		if s.ReviewRound >= maxRounds {
			label = "Run another rework round"
		}
		action = &api.AgentNextAction{Kind: api.AgentActionStartRework, Label: label, AgentId: workerID}
	case s.Role == api.AgentSessionRoleReview && (s.State == api.AgentSessionFailed || s.State == api.AgentSessionStopped):
		action = &api.AgentNextAction{Kind: api.AgentActionRetryReview, Label: "Retry review", AgentId: reviewerID}
	case s.Role == api.AgentSessionRoleReview && s.State == api.AgentSessionDone:
		// Approved but not yet merged, or a finished review without a verdict.
		action = &api.AgentNextAction{Kind: api.AgentActionRetryReview, Label: "Retry review", AgentId: reviewerID}
	}
	if action == nil {
		return nil
	}
	if startsSession(action.Kind) {
		if in.workspacePaused {
			reason := "Agents are paused for the workspace."
			action.DisabledReason = &reason
			return action
		}
		if !in.available {
			reason := "Agents cannot run on this server yet."
			action.DisabledReason = &reason
			return action
		}
		if in.held {
			reason := "Release the hold on this issue first."
			action.DisabledReason = &reason
			return action
		}
		if in.flagged {
			reason := "Unflag this issue first."
			action.DisabledReason = &reason
			return action
		}
		if !in.pickup.Enabled && s.Origin == api.AgentSessionOriginAuto && action.Kind != api.AgentActionSendToReview {
			reason := "Auto-pickup is off in this project. Enable it in project settings first."
			action.DisabledReason = &reason
			return action
		}
		// An empty origin only appears in synthetic tests; treat it like automatic.
		if s.Origin != api.AgentSessionOriginManual && s.Origin != api.AgentSessionOriginComment &&
			pauseBlocksAction(in.pickup, action.Kind, s) {
			return &api.AgentNextAction{
				Kind:    api.AgentActionResumeAndRetry,
				Label:   "Resume and " + lowerFirst(action.Label),
				AgentId: action.AgentId,
			}
		}
	}
	return action
}
