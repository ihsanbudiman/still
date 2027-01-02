package agents

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

type evalIssue struct {
	ID                  string
	Key                 string
	Title               string
	ColumnID            string
	Type                string
	ParentID            *string
	AssigneeID          *string
	SprintID            *string
	GraceSince          time.Time
	Flagged             bool
	Held                bool
	LabelIDs            []string
	HasUnfinished       bool
	LatestRole          string
	LatestState         string
	LatestVerdict       string
	LatestOrigin        string
	LatestReviewRound   int
	LatestCycle         int
	LatestOutcome       string
	LatestBlockedOn     []string
	LatestCreatedAt     *time.Time
	AgentRearmedAt      *time.Time
	HasPR               bool
	HasPriorWorkerPR    bool
	PriorReviewsInCycle int
	BlockedCountInCycle int
	PriorSessionCount   int
	MaxCycle            int
}

type pickupEvaluation struct {
	issue       evalIssue
	kind        string
	hadBlockers bool
	result      api.IssueAutoPickup
}

type agentAvailability struct {
	state   api.IssueAutoPickupState
	reason  string
	maxCost int
}

type evalContext struct {
	service              *Service
	tx                   *change.Tx
	c                    api.ProjectAgentAutoPickup
	workspacePaused      bool
	activeSessions       int
	finishBusySessions   int
	inFlightIssues       int
	todayCents           int64
	sevenDayCents        int64
	projectedCents       int64
	finishProjectedCents int64
	scopeOK              bool
	activeSprints        map[string]bool
	agents               map[string]agentAvailability
	agentInfo            map[string]*api.Agent
}

func stringPtr(s string) *string { return &s }
func boolPtr(b bool) *bool       { return &b }

func (s *Service) evaluateIssues(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup, issueID string, forPickup bool) ([]pickupEvaluation, error) {
	e := &evalContext{service: s, tx: tx, c: c, agents: map[string]agentAvailability{}, agentInfo: map[string]*api.Agent{}}
	if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_settings WHERE workspace_id=$1 AND starts_paused_at IS NOT NULL)`,
		tx.Actor.WorkspaceID).Scan(&e.workspacePaused); err != nil {
		return nil, err
	}
	var err error
	if e.activeSessions, err = activeSessions(ctx, tx); err != nil {
		return nil, err
	}
	if e.finishBusySessions, err = finishBusySessions(ctx, tx); err != nil {
		return nil, err
	}
	if e.inFlightIssues, err = s.inFlightIssues(ctx, tx, c); err != nil {
		return nil, err
	}
	if e.todayCents, e.sevenDayCents, e.projectedCents, err = projectDailySpend(ctx, tx); err != nil {
		return nil, err
	}
	if _, _, e.finishProjectedCents, err = projectDailySpendFinish(ctx, tx); err != nil {
		return nil, err
	}
	if e.scopeOK, e.activeSprints, err = loadScopeState(ctx, tx, c); err != nil {
		return nil, err
	}
	// Load the agents once per evaluation instead of querying per issue.
	for _, id := range []*string{c.AgentId, c.ReviewerAgentId} {
		if id == nil || !change.ValidID(*id) {
			continue
		}
		if _, seen := e.agentInfo[*id]; seen {
			continue
		}
		var a api.Agent
		err := tx.DB().QueryRow(ctx, `SELECT u.id,u.name,coalesce(u.avatar_color,'') FROM users u WHERE u.id=$1`, *id).
			Scan(&a.Id, &a.Name, &a.AvatarColor)
		if errors.Is(err, pgx.ErrNoRows) {
			e.agentInfo[*id] = nil
			continue
		}
		if err != nil {
			return nil, err
		}
		e.agentInfo[*id] = &a
	}
	query := `SELECT i.id,p.key||'-'||i.number,i.title,i.column_id::text,i.type,
			i.parent_id,i.assignee_id,
			CASE WHEN i.type='subtask' THEN (SELECT sp.sprint_id FROM issues sp WHERE sp.project_id=i.project_id AND sp.id=i.parent_id AND sp.deleted_at IS NULL) ELSE i.sprint_id END,
			GREATEST(i.created_at,coalesce(i.agent_rearmed_at,i.created_at),
				coalesce((SELECT max(h.created_at) FROM issue_history h
					WHERE h.project_id=i.project_id AND h.issue_id=i.id AND h.action <> 'comment.create'),i.created_at)),
			i.flagged,
			EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id),
			coalesce((SELECT array_agg(il.label_id::text) FROM issue_labels il WHERE il.project_id=i.project_id AND il.issue_id=i.id),'{}'),
			EXISTS(SELECT 1 FROM agent_sessions s WHERE s.project_id=i.project_id AND s.issue_id=i.id AND s.` + unfinished + `),
			coalesce(latest.role,''),coalesce(latest.state,''),coalesce(latest.review_verdict,''),coalesce(latest.origin,''),
			coalesce(latest.review_round,0),coalesce(latest.cycle,1),coalesce(latest.outcome,''),
			coalesce((SELECT array_agg(x::text) FROM unnest(latest.blocked_on) x),'{}'),
			latest.created_at,i.agent_rearmed_at,
			EXISTS(SELECT 1 FROM agent_session_repositories r WHERE r.project_id=i.project_id AND r.session_id=latest.id AND r.pull_url IS NOT NULL),
			EXISTS(SELECT 1 FROM agent_session_repositories r
				JOIN agent_sessions ws ON ws.project_id=r.project_id AND ws.id=r.session_id
				WHERE ws.project_id=i.project_id AND ws.issue_id=i.id AND ws.role='worker' AND ws.state='done'
					AND r.pull_url IS NOT NULL),
			coalesce((SELECT count(*)::integer FROM agent_sessions rs WHERE rs.project_id=i.project_id AND rs.issue_id=i.id
				AND rs.role='review' AND rs.state='done' AND rs.cycle=coalesce(latest.cycle,1)),0),
			coalesce((SELECT count(*)::integer FROM agent_sessions bs WHERE bs.project_id=i.project_id AND bs.issue_id=i.id
				AND bs.outcome='blocked' AND bs.cycle=coalesce(latest.cycle,1)),0),
			(SELECT count(*)::integer FROM agent_sessions ps WHERE ps.project_id=i.project_id AND ps.issue_id=i.id
				AND NOT ps.cancelled_before_start),
			coalesce((SELECT max(cs.cycle) FROM agent_sessions cs WHERE cs.project_id=i.project_id AND cs.issue_id=i.id
				AND NOT cs.cancelled_before_start),0)
		FROM issues i JOIN projects p ON p.id=i.project_id
		LEFT JOIN LATERAL (
			SELECT s.id,s.role,s.state,s.review_verdict,s.origin,s.review_round,s.cycle,s.outcome,s.blocked_on,s.created_at FROM agent_sessions s
			WHERE s.project_id=i.project_id AND s.issue_id=i.id AND NOT s.cancelled_before_start
			ORDER BY s.created_at DESC,s.id DESC LIMIT 1
		) latest ON true
		WHERE i.project_id=$1 AND i.deleted_at IS NULL`
	args := []any{tx.ProjectID}
	if issueID != "" {
		query += ` AND i.id=$2`
		args = append(args, issueID)
	} else {
		cols := []string{}
		pickupCol := ""
		if c.ColumnId != nil && change.ValidID(*c.ColumnId) {
			pickupCol = strings.ToLower(*c.ColumnId)
			cols = append(cols, pickupCol)
		}
		if c.ReviewColumnId != nil && c.ReviewerAgentId != nil && change.ValidID(*c.ReviewColumnId) {
			cols = append(cols, strings.ToLower(*c.ReviewColumnId))
		}
		if c.InProgressColumnId != nil && c.ReviewerAgentId != nil && change.ValidID(*c.InProgressColumnId) {
			cols = append(cols, strings.ToLower(*c.InProgressColumnId))
		}
		if len(cols) == 0 {
			return []pickupEvaluation{}, nil
		}
		query += ` AND i.type<>'epic' AND i.column_id=ANY($2::text[]::uuid[])`
		args = append(args, cols)
		if forPickup {
			query += ` AND NOT i.flagged
				AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
				AND NOT EXISTS (SELECT 1 FROM agent_sessions u WHERE u.project_id=i.project_id AND u.issue_id=i.id AND u.` + unfinished + `)`
			addArg := func(v any) string {
				args = append(args, v)
				return "$" + strconv.Itoa(len(args))
			}
			if pickupCol != "" {
				pickupArg := addArg(pickupCol)
				if e.scopeOK {
					scopeSQL := "true"
					switch e.c.ScopeKind {
					case api.AutoPickupScopeType:
						scopeSQL = `i.type=` + addArg(string(*e.c.ScopeType))
					case api.AutoPickupScopeEpic:
						scopeSQL = `i.parent_id=` + addArg(*e.c.ScopeEpicId) + `::uuid`
					case api.AutoPickupScopeAssignee:
						scopeSQL = `i.assignee_id=` + addArg(*e.c.ScopeAssigneeId) + `::uuid`
					case api.AutoPickupScopeLabel:
						scopeSQL = `EXISTS (SELECT 1 FROM issue_labels il WHERE il.project_id=i.project_id AND il.issue_id=i.id AND il.label_id=` + addArg(*e.c.ScopeLabelId) + `::uuid)`
					}
					if e.c.ActiveSprintOnly {
						scopeSQL += ` AND CASE WHEN i.type='subtask' THEN (SELECT sp.sprint_id FROM issues sp WHERE sp.project_id=i.project_id AND sp.id=i.parent_id AND sp.deleted_at IS NULL) ELSE i.sprint_id END IN (SELECT id FROM sprints WHERE project_id=$1 AND state='active')`
					}
					query += ` AND (i.column_id <> ` + pickupArg + `::uuid OR (` + scopeSQL + `))`
				} else {
					query += ` AND i.column_id <> ` + pickupArg + `::uuid`
				}
			}
		}
	}
	query += ` ORDER BY i.rank,i.created_at,i.id`
	rows, err := tx.DB().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var issues []evalIssue
	for rows.Next() {
		var i evalIssue
		if err := rows.Scan(&i.ID, &i.Key, &i.Title, &i.ColumnID, &i.Type,
			&i.ParentID, &i.AssigneeID, &i.SprintID, &i.GraceSince, &i.Flagged, &i.Held, &i.LabelIDs,
			&i.HasUnfinished, &i.LatestRole, &i.LatestState, &i.LatestVerdict, &i.LatestOrigin,
			&i.LatestReviewRound, &i.LatestCycle, &i.LatestOutcome, &i.LatestBlockedOn,
			&i.LatestCreatedAt, &i.AgentRearmedAt, &i.HasPR, &i.HasPriorWorkerPR,
			&i.PriorReviewsInCycle, &i.BlockedCountInCycle, &i.PriorSessionCount, &i.MaxCycle); err != nil {
			rows.Close()
			return nil, err
		}
		issues = append(issues, i)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Batch-load blockers for all fresh-lane issues (and a single requested issue).
	blockerIDs := []string{}
	seenBlocker := map[string]bool{}
	blockedOnIDs := []string{}
	seenBlockedOn := map[string]bool{}
	for _, issue := range issues {
		kind := e.kindFor(issue)
		if (kind == "fresh" || issueID != "") && !seenBlocker[issue.ID] {
			seenBlocker[issue.ID] = true
			blockerIDs = append(blockerIDs, issue.ID)
		}
		if issue.LatestOutcome == "blocked" {
			for _, id := range issue.LatestBlockedOn {
				if id != "" && !seenBlockedOn[id] {
					seenBlockedOn[id] = true
					blockedOnIDs = append(blockedOnIDs, id)
				}
			}
		}
	}
	blockersByIssue, err := loadBlockersForIssues(ctx, tx, blockerIDs)
	if err != nil {
		return nil, err
	}
	blockedOnStatus, err := loadIssueStatusRows(ctx, tx.DB(), tx.ProjectID, blockedOnIDs)
	if err != nil {
		return nil, err
	}

	out := make([]pickupEvaluation, 0, len(issues))
	for _, issue := range issues {
		kind := e.kindFor(issue)
		blockers := []api.IssueAutoPickupBlocker{}
		unresolved := 0
		hadBlockers := false
		recoverBlocked := false
		if kind == "fresh" && issue.LatestOutcome == "blocked" && len(issue.LatestBlockedOn) > 0 && issue.BlockedCountInCycle <= 2 {
			cycle, err := blockedOnCycle(ctx, tx, issue.ID)
			if err != nil {
				return nil, err
			}
			recoverBlocked = !cycle
		}
		if kind == "fresh" || issueID != "" {
			rows := append([]store.ListIssueBlockersRow(nil), blockersByIssue[issue.ID]...)
			seen := map[string]bool{}
			for _, b := range rows {
				seen[b.ID] = true
			}
			if recoverBlocked {
				for _, id := range issue.LatestBlockedOn {
					if b, ok := blockedOnStatus[id]; ok && !seen[b.ID] {
						seen[b.ID] = true
						rows = append(rows, b)
					}
				}
			}
			hadBlockers = len(rows) > 0
			for _, b := range rows {
				if resolved(b, c.BlockerMode) {
					continue
				}
				unresolved++
				if len(blockers) >= shownBlockers {
					continue
				}
				shown := api.IssueAutoPickupBlocker{Id: b.ID, Key: b.IssueKey, Title: b.Title, ColumnName: b.ColumnName}
				if b.SessionState != "" {
					state := api.AgentSessionState(b.SessionState)
					shown.SessionState = &state
				}
				blockers = append(blockers, shown)
			}
		}
		result, err := e.evaluate(ctx, issue, kind, blockers, unresolved, recoverBlocked)
		if err != nil {
			return nil, err
		}
		out = append(out, pickupEvaluation{issue: issue, kind: kind, hadBlockers: hadBlockers, result: result})
	}
	if !forPickup && issueID == "" && len(out) > 200 {
		ready := make([]pickupEvaluation, 0, 200)
		rest := make([]pickupEvaluation, 0, len(out))
		for _, e := range out {
			if e.result.State == api.AutoPickupReady {
				ready = append(ready, e)
			} else {
				rest = append(rest, e)
			}
		}
		out = append(ready, rest...)[:200]
	}
	return out, nil
}

func loadBlockersForIssues(ctx context.Context, tx *change.Tx, ids []string) (map[string][]store.ListIssueBlockersRow, error) {
	out := map[string][]store.ListIssueBlockersRow{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.DB().Query(ctx, `SELECT l.target_id::text, b.id, (p.key || '-' || b.number)::text AS issue_key, b.title, c.name AS column_name, c.category,
			coalesce((SELECT s.state FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), '')::text AS session_state,
			coalesce((SELECT s.role = 'review' AND s.state = 'done' AND s.review_verdict = 'approved'
				FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), false)::boolean AS review_approved,
			coalesce((SELECT s.review_verdict FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), '')::text AS review_verdict
		FROM issue_links l
		JOIN issues b ON b.project_id = l.project_id AND b.id = l.source_id AND b.deleted_at IS NULL
		JOIN columns c ON c.project_id = b.project_id AND c.id = b.column_id
		JOIN projects p ON p.id = b.project_id
		WHERE l.project_id = $1 AND l.target_id = ANY($2::uuid[]) AND l.kind = 'blocks' AND l.deleted_at IS NULL
		ORDER BY l.target_id, b.number, b.id`, tx.ProjectID, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var target string
		var b store.ListIssueBlockersRow
		if err := rows.Scan(&target, &b.ID, &b.IssueKey, &b.Title, &b.ColumnName, &b.Category,
			&b.SessionState, &b.ReviewApproved, &b.ReviewVerdict); err != nil {
			rows.Close()
			return nil, err
		}
		out[target] = append(out[target], b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return out, nil
}

func loadIssueStatusRows(ctx context.Context, db pgx.Tx, projectID string, ids []string) (map[string]store.ListIssueBlockersRow, error) {
	out := map[string]store.ListIssueBlockersRow{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT b.id, (p.key || '-' || b.number)::text AS issue_key, b.title, c.name AS column_name, c.category,
			coalesce((SELECT s.state FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), '')::text AS session_state,
			coalesce((SELECT s.role = 'review' AND s.state = 'done' AND s.review_verdict = 'approved'
				FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), false)::boolean AS review_approved,
			coalesce((SELECT s.review_verdict FROM agent_sessions s WHERE s.project_id = b.project_id AND s.issue_id = b.id AND NOT s.cancelled_before_start
				ORDER BY s.created_at DESC, s.id DESC LIMIT 1), '')::text AS review_verdict
		FROM issues b
		JOIN columns c ON c.project_id = b.project_id AND c.id = b.column_id
		JOIN projects p ON p.id = b.project_id
		WHERE b.project_id = $1 AND b.id = ANY($2::uuid[]) AND b.deleted_at IS NULL
		ORDER BY b.number, b.id`, projectID, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b store.ListIssueBlockersRow
		if err := rows.Scan(&b.ID, &b.IssueKey, &b.Title, &b.ColumnName, &b.Category,
			&b.SessionState, &b.ReviewApproved, &b.ReviewVerdict); err != nil {
			rows.Close()
			return nil, err
		}
		out[b.ID] = b
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return out, nil
}

// blockedOnCycle reports whether any prerequisite of issueID eventually points
// back to issueID through recorded blocked_on or issue_links blocking edges.
func blockedOnCycle(ctx context.Context, tx *change.Tx, issueID string) (bool, error) {
	var cycle bool
	err := tx.DB().QueryRow(ctx, `WITH RECURSIVE latest AS (
			SELECT DISTINCT ON (s.issue_id) s.issue_id, s.outcome, s.blocked_on
			FROM agent_sessions s
			WHERE s.project_id=$1 AND NOT s.cancelled_before_start
			ORDER BY s.issue_id, s.created_at DESC, s.id DESC
		), edges(src,dst) AS (
			SELECT l.issue_id, unnest(l.blocked_on) FROM latest l WHERE l.outcome='blocked'
			UNION
			SELECT l.target_id, l.source_id FROM issue_links l
			WHERE l.project_id=$1 AND l.kind='blocks' AND l.deleted_at IS NULL
		), reach(id) AS (
			SELECT dst FROM edges WHERE src=$2
			UNION
			SELECT e.dst FROM edges e JOIN reach r ON e.src=r.id
		)
		SELECT EXISTS(SELECT 1 FROM reach WHERE id=$2::uuid)`, tx.ProjectID, issueID).Scan(&cycle)
	return cycle, err
}

func issueRearmed(issue evalIssue) bool {
	return issue.AgentRearmedAt != nil && (issue.LatestCreatedAt == nil || issue.AgentRearmedAt.After(*issue.LatestCreatedAt)) &&
		issue.LatestState != string(api.AgentSessionQueued) && issue.LatestState != string(api.AgentSessionWorking) &&
		issue.LatestState != string(api.AgentSessionNeedsReply)
}

func reviewNewCycle(issue evalIssue) bool {
	return issueRearmed(issue) && issue.HasPriorWorkerPR &&
		(issue.LatestRole != string(api.AgentSessionRoleWorker) || issue.LatestState != string(api.AgentSessionDone))
}

func (e *evalContext) kindFor(issue evalIssue) string {
	if issue.Type == "epic" {
		return ""
	}
	if e.c.InProgressColumnId != nil && e.c.ReviewerAgentId != nil && strings.EqualFold(issue.ColumnID, *e.c.InProgressColumnId) &&
		issue.LatestRole == string(api.AgentSessionRoleReview) && issue.LatestState == string(api.AgentSessionDone) &&
		issue.LatestVerdict == string(api.AgentReviewChangesRequested) && issue.LatestOrigin == string(api.AgentSessionOriginAuto) {
		return "rework"
	}
	if e.c.ReviewColumnId != nil && e.c.ReviewerAgentId != nil && strings.EqualFold(issue.ColumnID, *e.c.ReviewColumnId) {
		return "review"
	}
	if e.c.ColumnId != nil && strings.EqualFold(issue.ColumnID, *e.c.ColumnId) {
		return "fresh"
	}
	return ""
}

func (e *evalContext) agentStatus(ctx context.Context, agentID string) (agentAvailability, error) {
	if a, ok := e.agents[agentID]; ok {
		return a, nil
	}
	a, err := e.service.agentAvailability(ctx, e.tx, e.c, agentID)
	if err != nil {
		return a, err
	}
	e.agents[agentID] = a
	return a, nil
}

func (e *evalContext) budgetReached(agentMaxCost int, kind string) bool {
	projected := e.projectedCents
	if kind == "review" || kind == "rework" {
		projected = e.finishProjectedCents
	}
	return dailyBudgetReached(e.c.DailyBudgetCents, projected, agentMaxCost)
}

func (e *evalContext) scopeMatches(issue evalIssue) bool {
	if !e.scopeOK {
		return false
	}
	switch e.c.ScopeKind {
	case api.AutoPickupScopeAll:
	case api.AutoPickupScopeType:
		if e.c.ScopeType == nil || issue.Type != string(*e.c.ScopeType) {
			return false
		}
	case api.AutoPickupScopeEpic:
		if e.c.ScopeEpicId == nil || issue.ParentID == nil || !strings.EqualFold(*issue.ParentID, *e.c.ScopeEpicId) {
			return false
		}
	case api.AutoPickupScopeAssignee:
		if e.c.ScopeAssigneeId == nil || issue.AssigneeID == nil || !strings.EqualFold(*issue.AssigneeID, *e.c.ScopeAssigneeId) {
			return false
		}
	case api.AutoPickupScopeLabel:
		if e.c.ScopeLabelId == nil {
			return false
		}
		found := false
		for _, id := range issue.LabelIDs {
			if strings.EqualFold(id, *e.c.ScopeLabelId) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	default:
		return false
	}
	if e.c.ActiveSprintOnly {
		if issue.SprintID == nil || !e.activeSprints[strings.ToLower(*issue.SprintID)] {
			return false
		}
	}
	return true
}

func (e *evalContext) evaluate(ctx context.Context, issue evalIssue, kind string, blockers []api.IssueAutoPickupBlocker, unresolved int, recoverBlocked bool) (api.IssueAutoPickup, error) {
	out := api.IssueAutoPickup{
		IssueId:        stringPtr(issue.ID),
		Key:            stringPtr(issue.Key),
		Title:          stringPtr(issue.Title),
		Held:           boolPtr(issue.Held),
		Flagged:        boolPtr(issue.Flagged),
		BlockerMode:    e.c.BlockerMode,
		MaxConcurrent:  e.c.MaxConcurrent,
		ActiveSessions: e.inFlightIssues,
		Blockers:       blockers,
	}
	if kind != "" {
		lane := api.IssueAutoPickupLane(kind)
		out.Lane = &lane
	}
	if out.MaxConcurrent < 1 {
		out.MaxConcurrent = 1
	}
	if out.BlockerMode == "" {
		out.BlockerMode = api.AutoPickupBlockerDoneColumn
	}
	if out.Blockers == nil {
		out.Blockers = []api.IssueAutoPickupBlocker{}
	}
	set := func(state api.IssueAutoPickupState, reason string) (api.IssueAutoPickup, error) {
		out.State = state
		if reason != "" {
			out.Reason = &reason
		}
		return out, nil
	}
	agentID := ""
	if kind == "review" {
		if e.c.ReviewerAgentId != nil {
			agentID = *e.c.ReviewerAgentId
		}
	} else if e.c.AgentId != nil {
		agentID = *e.c.AgentId
	}
	if agentID != "" && change.ValidID(agentID) {
		if a := e.agentInfo[agentID]; a != nil {
			copy := *a
			out.Agent = &copy
		}
	}
	if issue.Held {
		return set(api.AutoPickupOnHold, "The issue is on hold for agents.")
	}
	if issue.Flagged {
		return set(api.AutoPickupFlagged, "The issue is flagged.")
	}
	if e.workspacePaused {
		return set(api.AutoPickupWorkspacePaused, "Agents are paused for the workspace.")
	}
	allowUnderFailurePause := isFailurePause(e.c) && (kind == "review" || kind == "rework")
	if e.c.PausedAt != nil && !allowUnderFailurePause {
		reason := "Auto-pickup is paused."
		if e.c.PausedReason != nil {
			switch *e.c.PausedReason {
			case api.AutoPickupPausedReasonFailures:
				reason = "Auto-pickup is paused after repeated failures."
				if e.c.LastError != nil && strings.TrimSpace(*e.c.LastError) != "" {
					reason += " " + strings.TrimSpace(*e.c.LastError)
				}
			case api.AutoPickupPausedReasonBudget:
				reason = "Auto-pickup is paused because of the daily budget."
			}
		}
		return set(api.AutoPickupProjectPaused, reason)
	}
	if !e.c.Enabled {
		return set(api.AutoPickupUnavailable, "Auto-pickup is off.")
	}
	if kind == "" {
		return set(api.AutoPickupOutOfScope, "The issue is not in an auto-pickup column.")
	}
	if kind == "fresh" && !e.scopeMatches(issue) {
		return set(api.AutoPickupOutOfScope, "The issue is outside the auto-pickup scope.")
	}
	if issue.HasUnfinished {
		return set(api.AutoPickupAlreadyAttempted, "An agent session is already active on this issue.")
	}
	rearmed := issueRearmed(issue)
	switch kind {
	case "review":
		if !reviewNewCycle(issue) {
			if issue.LatestRole != string(api.AgentSessionRoleWorker) || issue.LatestState != string(api.AgentSessionDone) ||
				(issue.LatestOrigin != string(api.AgentSessionOriginAuto) && !issue.HasPR) {
				return set(api.AutoPickupAlreadyAttempted, "The latest session was not a finished automatic worker session.")
			}
			if issue.PriorReviewsInCycle >= e.c.MaxReviewRounds && !rearmed {
				return set(api.AutoPickupReviewLimitReached, "The issue reached the maximum number of automatic review rounds.")
			}
		}
	case "rework":
		if issue.LatestRole != string(api.AgentSessionRoleReview) || issue.LatestState != string(api.AgentSessionDone) ||
			issue.LatestVerdict != string(api.AgentReviewChangesRequested) || issue.LatestOrigin != string(api.AgentSessionOriginAuto) {
			return set(api.AutoPickupAlreadyAttempted, "The latest review was not an automatic request for changes.")
		}
		if issue.LatestReviewRound >= e.c.MaxReviewRounds {
			return set(api.AutoPickupReviewLimitReached, "The issue reached the maximum number of automatic review rounds.")
		}
	}
	if e.c.EnabledBy == nil {
		return set(api.AutoPickupUnavailable, "Auto-pickup has no person behind it.")
	}
	if agentID == "" || !change.ValidID(agentID) {
		return set(api.AutoPickupUnavailable, "Choose an agent for auto-pickup in the project settings.")
	}
	avail, err := e.agentStatus(ctx, agentID)
	if err != nil {
		return out, err
	}
	switch avail.state {
	case api.AutoPickupAgentPaused:
		if kind == "review" {
			return set(api.AutoPickupReviewerPaused, avail.reason)
		}
		return set(api.AutoPickupAgentPaused, avail.reason)
	case api.AutoPickupUnavailable:
		return set(api.AutoPickupUnavailable, avail.reason)
	}
	if e.budgetReached(avail.maxCost, kind) {
		return set(api.AutoPickupDailyBudgetReached, "The project's daily agent budget has been reached.")
	}
	if kind == "fresh" && e.c.PickupDelaySeconds > 0 {
		var recent bool
		if err := e.tx.DB().QueryRow(ctx, `SELECT $1::timestamptz > statement_timestamp() - make_interval(secs => $2::int)`,
			issue.GraceSince, e.c.PickupDelaySeconds).Scan(&recent); err != nil {
			return out, err
		}
		if recent {
			return set(api.AutoPickupGraceDelay, "The issue changed recently. Auto-pickup waits before picking it up.")
		}
	}
	if kind == "fresh" && unresolved > 0 {
		return set(api.AutoPickupWaitingOnBlockers, "")
	}
	if kind == "fresh" && issue.PriorSessionCount > 0 && !rearmed && !recoverBlocked {
		return set(api.AutoPickupAlreadyAttempted, "Auto-pickup already attempted this issue.")
	}
	busy := e.inFlightIssues
	if kind == "review" || kind == "rework" {
		busy = e.finishBusySessions
	}
	if busy >= e.c.MaxConcurrent {
		return set(api.AutoPickupWaitingForSlot, "Auto-pickup is waiting for a free session slot.")
	}
	return set(api.AutoPickupReady, "")
}

func loadScopeState(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup) (bool, map[string]bool, error) {
	active := map[string]bool{}
	if c.ActiveSprintOnly {
		rows, err := tx.DB().Query(ctx, `SELECT id::text FROM sprints WHERE project_id=$1 AND state='active'`, tx.ProjectID)
		if err != nil {
			return false, nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return false, nil, err
			}
			active[strings.ToLower(id)] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return false, nil, err
		}
		rows.Close()
	}
	switch c.ScopeKind {
	case api.AutoPickupScopeAll:
		return true, active, nil
	case api.AutoPickupScopeType:
		if c.ScopeType == nil {
			return false, active, nil
		}
		switch string(*c.ScopeType) {
		case "story", "task", "bug":
			return true, active, nil
		default:
			return false, active, nil
		}
	case api.AutoPickupScopeEpic:
		if c.ScopeEpicId == nil || !change.ValidID(*c.ScopeEpicId) {
			return false, active, nil
		}
		var ok bool
		err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM issues WHERE project_id=$1 AND id=$2 AND type='epic' AND deleted_at IS NULL)`,
			tx.ProjectID, *c.ScopeEpicId).Scan(&ok)
		return ok, active, err
	case api.AutoPickupScopeLabel:
		if c.ScopeLabelId == nil || !change.ValidID(*c.ScopeLabelId) {
			return false, active, nil
		}
		var ok bool
		err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM labels WHERE project_id=$1 AND id=$2)`,
			tx.ProjectID, *c.ScopeLabelId).Scan(&ok)
		return ok, active, err
	case api.AutoPickupScopeAssignee:
		if c.ScopeAssigneeId == nil || !change.ValidID(*c.ScopeAssigneeId) {
			return false, active, nil
		}
		var ok bool
		err := tx.DB().QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM projects p
			JOIN memberships m ON m.workspace_id=p.workspace_id AND m.user_id=$2 AND m.active
			JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
			WHERE p.id=$1 AND (p.visibility='workspace' OR EXISTS (
				SELECT 1 FROM project_access pa WHERE pa.project_id=p.id AND pa.user_id=m.user_id)))`,
			tx.ProjectID, *c.ScopeAssigneeId).Scan(&ok)
		return ok, active, err
	default:
		return false, active, nil
	}
}

func projectDailySpend(ctx context.Context, tx *change.Tx) (today, sevenDay, projected int64, err error) {
	err = tx.DB().QueryRow(ctx, `SELECT
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= date_trunc('day', statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0)::bigint,
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= statement_timestamp() - interval '7 days'),0)::bigint,
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= date_trunc('day', statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0)::bigint
			+ COALESCE(SUM(GREATEST(0, COALESCE((settings->>'maxCostCents')::int,0) - cost_cents)) FILTER (WHERE state IN ('queued','working','needs_reply')),0)::bigint
		FROM agent_sessions WHERE project_id=$1`, tx.ProjectID).Scan(&today, &sevenDay, &projected)
	return
}

// projectDailySpendFinish projects today's spend without reserving unstarted
// queued fresh workers, so bulk retries never starve review or rework of budget.
func projectDailySpendFinish(ctx context.Context, tx *change.Tx) (today, sevenDay, projected int64, err error) {
	err = tx.DB().QueryRow(ctx, `SELECT
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= date_trunc('day', statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0)::bigint,
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= statement_timestamp() - interval '7 days'),0)::bigint,
		COALESCE(SUM(cost_cents) FILTER (WHERE COALESCE(started_at,created_at) >= date_trunc('day', statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0)::bigint
			+ COALESCE(SUM(GREATEST(0, COALESCE((settings->>'maxCostCents')::int,0) - cost_cents)) FILTER (
				WHERE state IN ('working','needs_reply')
					OR (state='queued' AND NOT (role='worker' AND review_round=0 AND started_at IS NULL))
			),0)::bigint
		FROM agent_sessions WHERE project_id=$1`, tx.ProjectID).Scan(&today, &sevenDay, &projected)
	return
}

func dailyBudgetReached(budget *int, projected int64, agentMaxCost int) bool {
	if budget == nil {
		return false
	}
	b := int64(*budget)
	return projected >= b || projected+int64(agentMaxCost) > b
}
