package agents

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/change"
	"still/internal/store"
)

const (
	// MaxRepositories is how many repositories one session can work on. More
	// would fill the machine and the agent's context.
	MaxRepositories = 8

	maxPickupConcurrent    = 5
	defaultMaxReviewRounds = 3
	maxReviewRoundsLimit   = 10
	defaultFailureLimit    = 3
	shownBlockers          = 25
)

// releaseAutoPickup turns auto-pickup off (or clears reviewer) where this agent
// may no longer work. It comes after the change to project_access.
func releaseAutoPickup(ctx context.Context, tx *change.Tx, agent string) error {
	if _, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup p SET enabled=false,agent_id=NULL,updated_at=statement_timestamp()
		WHERE p.workspace_id=$1 AND p.agent_id=$2
		AND NOT EXISTS(SELECT FROM project_access x WHERE x.workspace_id=p.workspace_id AND x.project_id=p.project_id AND x.user_id=p.agent_id)`,
		tx.Actor.WorkspaceID, agent); err != nil {
		return err
	}
	if err := cancelQueuedAutoWorkspace(ctx, tx); err != nil {
		return err
	}
	_, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup p SET reviewer_agent_id=NULL,updated_at=statement_timestamp()
		WHERE p.workspace_id=$1 AND p.reviewer_agent_id=$2
		AND NOT EXISTS(SELECT FROM project_access x WHERE x.workspace_id=p.workspace_id AND x.project_id=p.project_id AND x.user_id=p.reviewer_agent_id)`,
		tx.Actor.WorkspaceID, agent)
	return err
}

func activeSessions(ctx context.Context, tx *change.Tx) (int, error) {
	var active int
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions s
		JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		JOIN columns ic ON ic.project_id=i.project_id AND ic.id=i.column_id
		WHERE s.project_id=$1 AND s.`+unfinished+`
		AND i.deleted_at IS NULL
		AND NOT (s.state='queued' AND ic.category='done')
		AND NOT (s.state='queued' AND s.origin='auto' AND (i.flagged OR EXISTS (
			SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s.project_id AND h.issue_id=s.issue_id)
			OR NOT EXISTS (SELECT 1 FROM agent_profiles ap WHERE ap.id=s.agent_id AND NOT ap.paused AND ap.deleted_at IS NULL)))`, tx.ProjectID).Scan(&active)
	return active, err
}

// finishBusySessions counts sessions that occupy capacity ahead of review or
// rework pickup: running/leased sessions plus already-queued reviews or rework.
// Unclaimed queued fresh workers do not block reviews or rework from being
// queued and prioritized ahead of them.
func finishBusySessions(ctx context.Context, tx *change.Tx) (int, error) {
	var busy int
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions s
		JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		JOIN columns ic ON ic.project_id=i.project_id AND ic.id=i.column_id
		WHERE s.project_id=$1 AND s.`+unfinished+`
		AND i.deleted_at IS NULL
		AND NOT (s.state='queued' AND ic.category='done')
		AND NOT (s.state='queued' AND s.origin='auto' AND (i.flagged OR EXISTS (
			SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s.project_id AND h.issue_id=s.issue_id)
			OR NOT EXISTS (SELECT 1 FROM agent_profiles ap WHERE ap.id=s.agent_id AND NOT ap.paused AND ap.deleted_at IS NULL)))
		AND (
			s.state IN ('working','needs_reply')
			OR s.leased_until>statement_timestamp()
			OR s.role='review'
			OR s.review_round>0
		)`, tx.ProjectID).Scan(&busy)
	return busy, err
}

// inFlightIssues counts distinct issues in the project that hold a concurrency
// slot for fresh work: active sessions on live issues, issues waiting in the
// review column for a finished worker to be reviewed, and issues waiting in
// progress for rework. Held, flagged, failed/stopped/blocked/merge-failed,
// paused-agent, and unavailable-reviewer/worker issues hold no slot. Reviews
// and rework ignore the fresh scope filters; it only stops new fresh work while
// earlier issues are still in flight.
func (s *Service) inFlightIssues(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup) (int, error) {
	reviewCol, inProgress, reviewer, worker := "", "", "", ""
	if c.ReviewColumnId != nil {
		reviewCol = strings.ToLower(*c.ReviewColumnId)
	}
	if c.InProgressColumnId != nil {
		inProgress = strings.ToLower(*c.InProgressColumnId)
	}
	if c.ReviewerAgentId != nil {
		reviewer = strings.ToLower(*c.ReviewerAgentId)
	}
	if c.AgentId != nil {
		worker = strings.ToLower(*c.AgentId)
	}
	maxRounds := c.MaxReviewRounds
	if maxRounds < 1 {
		maxRounds = defaultMaxReviewRounds
	}
	inFlight := map[string]bool{}
	rows, err := tx.DB().Query(ctx, `SELECT DISTINCT s.issue_id::text FROM agent_sessions s
		JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		JOIN columns ic ON ic.project_id=i.project_id AND ic.id=i.column_id
		WHERE s.project_id=$1 AND s.`+unfinished+`
			AND i.deleted_at IS NULL
			AND NOT (s.state='queued' AND ic.category='done')
			AND NOT i.flagged
			AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s.project_id AND h.issue_id=s.issue_id)
			AND EXISTS (SELECT 1 FROM agent_profiles ap WHERE ap.id=s.agent_id AND NOT ap.paused AND ap.deleted_at IS NULL)`, tx.ProjectID)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		inFlight[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if reviewCol == "" && inProgress == "" {
		return len(inFlight), nil
	}
	type candidate struct {
		issue    evalIssue
		columnID string
	}
	crows, err := tx.DB().Query(ctx, `SELECT i.id::text,i.column_id::text,
			coalesce(latest.role,''),coalesce(latest.state,''),coalesce(latest.review_verdict,''),
			coalesce(latest.review_round,0),coalesce(latest.cycle,1),coalesce(latest.origin,''),
			latest.created_at,i.agent_rearmed_at,
			EXISTS(SELECT 1 FROM agent_session_repositories r WHERE r.project_id=i.project_id AND r.session_id=latest.id AND r.pull_url IS NOT NULL),
			EXISTS(SELECT 1 FROM agent_session_repositories r
				JOIN agent_sessions ws ON ws.project_id=r.project_id AND ws.id=r.session_id
				WHERE ws.project_id=i.project_id AND ws.issue_id=i.id AND ws.role='worker' AND ws.state='done'
					AND r.pull_url IS NOT NULL),
			coalesce((SELECT count(*) FROM agent_sessions rs WHERE rs.project_id=i.project_id AND rs.issue_id=i.id
				AND rs.role='review' AND rs.state='done' AND rs.cycle=coalesce(latest.cycle,1)),0)
		FROM issues i
		JOIN columns ccol ON ccol.project_id=i.project_id AND ccol.id=i.column_id AND ccol.category<>'done'
		LEFT JOIN LATERAL (
			SELECT s.id,s.role,s.state,s.review_verdict,s.review_round,s.cycle,s.origin,s.created_at
			FROM agent_sessions s
			WHERE s.project_id=i.project_id AND s.issue_id=i.id AND NOT s.cancelled_before_start
			ORDER BY s.created_at DESC,s.id DESC LIMIT 1
		) latest ON true
		WHERE i.project_id=$1 AND i.deleted_at IS NULL AND i.type<>'epic' AND NOT i.flagged
			AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
			AND NOT EXISTS (SELECT 1 FROM agent_sessions u WHERE u.project_id=i.project_id AND u.issue_id=i.id AND u.`+unfinished+`)
			AND (($2<>'' AND i.column_id=nullif($2,'')::uuid) OR ($3<>'' AND i.column_id=nullif($3,'')::uuid))`,
		tx.ProjectID, reviewCol, inProgress)
	if err != nil {
		return 0, err
	}
	var candidates []candidate
	for crows.Next() {
		var item candidate
		if err := crows.Scan(&item.issue.ID, &item.columnID,
			&item.issue.LatestRole, &item.issue.LatestState, &item.issue.LatestVerdict,
			&item.issue.LatestReviewRound, &item.issue.LatestCycle, &item.issue.LatestOrigin,
			&item.issue.LatestCreatedAt, &item.issue.AgentRearmedAt, &item.issue.HasPR,
			&item.issue.HasPriorWorkerPR, &item.issue.PriorReviewsInCycle); err != nil {
			crows.Close()
			return 0, err
		}
		item.issue.ColumnID = item.columnID
		candidates = append(candidates, item)
	}
	if err := crows.Err(); err != nil {
		crows.Close()
		return 0, err
	}
	crows.Close()
	avail := map[string]bool{}
	isAvailable := func(agentID string) (bool, error) {
		if !change.ValidID(agentID) {
			return false, nil
		}
		if v, ok := avail[agentID]; ok {
			return v, nil
		}
		a, err := s.agentAvailability(ctx, tx, c, agentID)
		if err != nil {
			return false, err
		}
		v := a.state == ""
		avail[agentID] = v
		return v, nil
	}
	for _, item := range candidates {
		issue := item.issue
		column := strings.ToLower(item.columnID)
		rearmed := issueRearmed(issue)
		lane := ""
		agentID := ""
		if inProgress != "" && column == inProgress && reviewer != "" &&
			issue.LatestRole == string(api.AgentSessionRoleReview) && issue.LatestState == string(api.AgentSessionDone) &&
			issue.LatestVerdict == string(api.AgentReviewChangesRequested) && issue.LatestOrigin == string(api.AgentSessionOriginAuto) &&
			issue.LatestReviewRound < maxRounds {
			lane, agentID = "rework", worker
		}
		if lane == "" && reviewCol != "" && column == reviewCol && reviewer != "" {
			normal := issue.LatestRole == string(api.AgentSessionRoleWorker) && issue.LatestState == string(api.AgentSessionDone) &&
				(issue.LatestOrigin == string(api.AgentSessionOriginAuto) || issue.HasPR) &&
				(issue.PriorReviewsInCycle < maxRounds || rearmed)
			if normal || reviewNewCycle(issue) {
				lane, agentID = "review", reviewer
			}
		}
		if lane == "" || agentID == "" {
			continue
		}
		ok, err := isAvailable(agentID)
		if err != nil {
			return 0, err
		}
		if ok {
			inFlight[issue.ID] = true
		}
	}
	return len(inFlight), nil
}

// moveIssueColumnIfIn moves a live issue to columnID only when its current
// column matches one of expectedColumnIDs. An empty expected list allows any
// current column. It reports whether the issue is in columnID afterwards,
// including when it was already there. When the issue is in another column it
// is left alone and false is returned.
func moveIssueColumnIfIn(ctx context.Context, tx *change.Tx, issueID, columnID string, expectedColumnIDs ...string) (bool, error) {
	if issueID == "" || columnID == "" {
		return false, nil
	}
	before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if strings.EqualFold(before.ColumnID, columnID) {
		return true, nil
	}
	if len(expectedColumnIDs) > 0 {
		matches := false
		for _, expected := range expectedColumnIDs {
			if expected != "" && strings.EqualFold(before.ColumnID, expected) {
				matches = true
				break
			}
		}
		if !matches {
			return false, nil
		}
	}
	category, err := tx.Q.ColumnCategory(ctx, store.ColumnCategoryParams{ProjectID: tx.ProjectID, ID: columnID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	done := category == string(api.Done)
	sprintID := before.SprintID
	if !done && sprintID != nil {
		var state string
		err := tx.DB().QueryRow(ctx, `SELECT state FROM sprints WHERE project_id=$1 AND id=$2`, tx.ProjectID, *sprintID).Scan(&state)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if state == string(api.SprintCompleted) {
			sprintID = nil
		}
	}
	var after store.Issue
	err = tx.DB().QueryRow(ctx, `UPDATE issues SET column_id=$3,sprint_id=$5,position_version=position_version+1,
			updated_at=statement_timestamp(),
			done_at=CASE WHEN $4 THEN coalesce(done_at,statement_timestamp()) ELSE NULL END
		WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL
		RETURNING id,workspace_id,project_id,number,title,''::text AS description,type,priority,
			column_id,assignee_id,reporter_id,rank,position_version,done_at,deleted_at,
			created_at,updated_at,parent_id,NULL::jsonb AS body,body_version,start_date,
			due_date,points,release_id,flagged,deletion_batch_id,sprint_id,delegate_id,agent_rearmed_at`,
		tx.ProjectID, issueID, columnID, done, sprintID).
		Scan(&after.ID, &after.WorkspaceID, &after.ProjectID, &after.Number, &after.Title, &after.Description,
			&after.Type, &after.Priority, &after.ColumnID, &after.AssigneeID, &after.ReporterID, &after.Rank,
			&after.PositionVersion, &after.DoneAt, &after.DeletedAt, &after.CreatedAt, &after.UpdatedAt,
			&after.ParentID, &after.Body, &after.BodyVersion, &after.StartDate, &after.DueDate, &after.Points,
			&after.ReleaseID, &after.Flagged, &after.DeletionBatchID, &after.SprintID, &after.DelegateID, &after.AgentRearmedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := tx.Record(ctx, "api", "move", change.Transition{Before: &before, After: after}); err != nil {
		return false, err
	}
	return true, nil
}

// agentAvailability checks whether one specific agent profile and the shared
// project/sandbox/GitHub prerequisites can start automatic sessions.
func (s *Service) agentAvailability(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup, agentID string) (agentAvailability, error) {
	no := func(reason string) (agentAvailability, error) {
		return agentAvailability{state: api.AutoPickupUnavailable, reason: reason}, nil
	}
	var paused bool
	settings := Settings{}
	var maxCost int
	err := tx.DB().QueryRow(ctx, `SELECT u.name,a.paused,a.tool,a.provider,a.model,a.key_name,a.max_cost_cents`+allowedAgents+`AND a.id=$3`,
		tx.Actor.WorkspaceID, tx.ProjectID, agentID).
		Scan(&settings.Name, &paused, &settings.Tool, &settings.Provider, &settings.Model, &settings.KeyName, &maxCost)
	if errors.Is(err, pgx.ErrNoRows) {
		return no("The auto-pickup agent may no longer work in this project. Choose another one in the project settings.")
	}
	if err != nil {
		return agentAvailability{}, err
	}
	if paused {
		return agentAvailability{state: api.AutoPickupAgentPaused, reason: settings.Name + " is paused.", maxCost: maxCost}, nil
	}
	if !s.available() {
		return no("Agents cannot run on this server yet.")
	}
	may := func(user string) (bool, error) {
		status, err := access.Check(ctx, tx.DB(), access.Actor{WorkspaceID: tx.Actor.WorkspaceID, UserID: user}, tx.ProjectID, issueWrite)
		return status == 0, err
	}
	if ok, err := may(agentID); err != nil {
		return agentAvailability{}, err
	} else if !ok {
		return no(settings.Name + " cannot edit issues in this project.")
	}
	if c.EnabledBy == nil {
		return no("Auto-pickup has no person behind it.")
	}
	var person bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM users WHERE id=$1 AND kind='person')`, c.EnabledBy.Id).Scan(&person)
	if err != nil {
		return agentAvailability{}, err
	}
	if ok, err := may(c.EnabledBy.Id); err != nil {
		return agentAvailability{}, err
	} else if !ok || !person {
		return no(c.EnabledBy.Name + " set up auto-pickup but can no longer edit issues here. Someone else must save it again.")
	}
	if settings.Endpoint, err = loadEndpoint(ctx, tx, settings.Provider, settings.Model); err != nil {
		return agentAvailability{}, err
	}
	if problem := settings.providerProblem(); problem != "" {
		return no(problem)
	}
	if s.options.Runner != RunnerAuto {
		return agentAvailability{maxCost: maxCost}, nil
	}

	provider, err := activeSandbox(ctx, tx)
	if err != nil {
		return agentAvailability{}, err
	}
	if provider == "" {
		return no("No sandbox is connected. An administrator can connect one in the agent settings.")
	}
	sandbox, _ := SandboxFor(provider)
	if problem := settings.Problem(sandbox); problem != "" {
		return no(problem)
	}
	if !sandbox.OrgSecrets {
		problem, err := savedKeyProblem(ctx, tx, api.AgentProfile{Provider: settings.Provider}, sandbox)
		if err != nil {
			return agentAvailability{}, err
		}
		if problem != "" {
			return no(problem)
		}
	}
	var connected bool
	var repositories int
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM github_connections WHERE workspace_id=$1 AND app_id IS NOT NULL),
		(SELECT count(*) FROM github_project_repositories pr JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
			WHERE pr.workspace_id=$1 AND pr.project_id=$2 AND r.available)`, tx.Actor.WorkspaceID, tx.ProjectID).Scan(&connected, &repositories)
	switch {
	case err != nil:
		return agentAvailability{}, err
	case !connected:
		return no("GitHub is not connected. Agents need it to read the code and open pull requests.")
	case repositories == 0:
		return no("This project has no linked GitHub repository.")
	case repositories > MaxRepositories:
		return no(fmt.Sprintf("This project has %d linked GitHub repositories, more than the limit of %d for an agent.", repositories, MaxRepositories))
	}
	return agentAvailability{maxCost: maxCost}, nil
}

// TickAutoPickup starts sessions on the issues that are ready, in every project
// with auto-pickup. It returns how many it started. A project that fails does not
// hold up the others: the first error comes back at the end. Several workers can
// run it together, because each project is locked for its turn.
func (s *Service) TickAutoPickup(ctx context.Context) (int, error) {
	if !s.available() {
		return 0, nil
	}
	if err := s.sweepQueuedAuto(ctx); err != nil {
		return 0, err
	}
	list, err := store.New(s.pool).ListEnabledAutoPickupProjects(ctx)
	if err != nil {
		return 0, err
	}
	var total int
	var first error
	for _, p := range list {
		if p.PausedAt.Valid && !(p.PausedReason.Valid && p.PausedReason.String == string(api.AutoPickupPausedReasonFailures)) {
			continue
		}
		started, err := s.pickUp(ctx, p)
		total += started
		if err != nil && first == nil {
			first = fmt.Errorf("auto-pickup in project %s: %w", p.ProjectID, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return total, first
}

type pickupCandidate struct {
	issueID string
	kind    string
}

func (s *Service) sweepQueuedAuto(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (s.project_id)
			s.workspace_id::text, s.project_id::text,
			coalesce((SELECT p.enabled_by FROM project_agent_auto_pickup p WHERE p.workspace_id=s.workspace_id AND p.project_id=s.project_id), s.delegated_by)::text
		FROM agent_sessions s
		WHERE s.state='queued' AND s.origin='auto'
			AND NOT EXISTS(SELECT 1 FROM project_agent_auto_pickup p
				WHERE p.workspace_id=s.workspace_id AND p.project_id=s.project_id AND p.enabled)
		ORDER BY s.project_id, s.created_at, s.id`)
	if err != nil {
		return err
	}
	type target struct{ WorkspaceID, ProjectID, ActorID string }
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[target])
	if err != nil {
		return err
	}
	for _, t := range targets {
		if err := change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, t.WorkspaceID, t.ActorID, t.ProjectID,
			func(ctx context.Context, tx *change.Tx) (bool, error) {
				var enabled bool
				if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_agent_auto_pickup
					WHERE workspace_id=$1 AND project_id=$2 AND enabled)`, tx.Actor.WorkspaceID, tx.ProjectID).Scan(&enabled); err != nil {
					return false, err
				}
				if enabled {
					return false, nil
				}
				srows, err := tx.DB().Query(ctx, `WITH stopped AS (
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
					return false, err
				}
				ids, err := pgx.CollectRows(srows, pgx.RowTo[string])
				if err != nil {
					return false, err
				}
				if len(ids) == 0 {
					return false, nil
				}
				return true, moveCancelledFreshBack(ctx, tx, ids)
			}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) pickupPrecheck(ctx context.Context, p store.ListEnabledAutoPickupProjectsRow) (bool, error) {
	if p.ColumnID == nil {
		return false, nil
	}
	failurePause := p.PausedAt.Valid && p.PausedReason.Valid && p.PausedReason.String == string(api.AutoPickupPausedReasonFailures)
	if p.PausedAt.Valid && !failurePause {
		return false, nil
	}
	cols := []string{}
	add := func(id *string) {
		if id != nil && change.ValidID(*id) {
			cols = append(cols, strings.ToLower(*id))
		}
	}
	if failurePause {
		if p.ReviewerAgentID != nil {
			add(p.ReviewColumnID)
			add(p.InProgressColumnID)
		}
	} else {
		add(p.ColumnID)
		if p.ReviewerAgentID != nil {
			add(p.ReviewColumnID)
			add(p.InProgressColumnID)
		}
	}
	if len(cols) == 0 {
		return false, nil
	}
	var wsPaused bool
	var consecutive int
	var candidate bool
	since := "coalesce((SELECT failures_since FROM project_agent_auto_pickup WHERE project_id=$2), statement_timestamp())"
	err := s.pool.QueryRow(ctx, `WITH `+failureStreakCTE("$2", since)+`
		SELECT
			EXISTS(SELECT 1 FROM agent_settings WHERE workspace_id=$1 AND starts_paused_at IS NOT NULL),
			(SELECT count FROM breaker),
			EXISTS(SELECT 1 FROM issues i
				WHERE i.project_id=$2 AND i.deleted_at IS NULL AND i.type<>'epic'
				AND i.column_id=ANY($3::uuid[]) AND NOT i.flagged
				AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
				AND NOT EXISTS (SELECT 1 FROM agent_sessions s WHERE s.project_id=i.project_id AND s.issue_id=i.id AND s.`+unfinished+`))`,
		p.WorkspaceID, p.ProjectID, cols).Scan(&wsPaused, &consecutive, &candidate)
	if err != nil {
		return false, err
	}
	if wsPaused {
		return false, nil
	}
	if !p.PausedAt.Valid && consecutive >= int(p.FailureLimit) {
		return true, nil
	}
	return candidate, nil
}

func (s *Service) pickUp(ctx context.Context, p store.ListEnabledAutoPickupProjectsRow) (int, error) {
	if p.ColumnID == nil {
		return 0, nil
	}
	if goOn, err := s.pickupPrecheck(ctx, p); err != nil || !goOn {
		return 0, err
	}
	var candidates []pickupCandidate
	err := change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, p.WorkspaceID, p.EnabledBy, p.ProjectID,
		func(ctx context.Context, tx *change.Tx) (bool, error) {
			c, err := loadAutoPickup(ctx, tx)
			if err != nil || !c.Enabled || c.EnabledBy == nil || c.EnabledBy.Id != tx.Actor.UserID {
				return false, err
			}
			if c.PausedAt != nil && !isFailurePause(c) {
				return false, nil
			}
			consecutive, err := consecutiveAutoFailures(ctx, tx)
			if err != nil {
				return false, err
			}
			if c.Enabled && c.PausedAt == nil && consecutive >= c.FailureLimit {
				errText := "Automatic sessions keep failing."
				if c.LastError != nil && strings.TrimSpace(*c.LastError) != "" {
					errText = strings.TrimSpace(*c.LastError)
				}
				if err := autoPauseProject(ctx, tx, "failures", errText); err != nil {
					return false, err
				}
				return true, nil
			}
			if c.AgentId == nil || c.ColumnId == nil {
				return false, nil
			}
			inFlight, err := s.inFlightIssues(ctx, tx, c)
			if err != nil {
				return false, err
			}
			finishBusy, err := finishBusySessions(ctx, tx)
			if err != nil {
				return false, err
			}
			if inFlight >= c.MaxConcurrent && finishBusy >= c.MaxConcurrent {
				return false, nil
			}
			evals, err := s.evaluateIssues(ctx, tx, c, "", true)
			if err != nil {
				return false, err
			}
			for _, kind := range []string{"review", "rework", "fresh"} {
				for _, e := range evals {
					if e.kind == kind && e.result.State == api.AutoPickupReady {
						candidates = append(candidates, pickupCandidate{issueID: e.issue.ID, kind: kind})
					}
				}
			}
			return false, nil
		})
	if err != nil {
		return 0, err
	}

	started := 0
	var firstErr error
	for _, cand := range candidates {
		if ctx.Err() != nil {
			break
		}
		startedOne := false
		err := change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, p.WorkspaceID, p.EnabledBy, p.ProjectID,
			func(ctx context.Context, tx *change.Tx) (bool, error) {
				c, err := loadAutoPickup(ctx, tx)
				if err != nil || !c.Enabled || c.EnabledBy == nil || c.EnabledBy.Id != tx.Actor.UserID {
					return false, err
				}
				if c.PausedAt != nil && !isFailurePause(c) {
					return false, nil
				}
				var busy int
				if cand.kind == "review" || cand.kind == "rework" {
					busy, err = finishBusySessions(ctx, tx)
				} else {
					busy, err = s.inFlightIssues(ctx, tx, c)
				}
				if err != nil || busy >= c.MaxConcurrent {
					return false, err
				}
				evals, err := s.evaluateIssues(ctx, tx, c, cand.issueID, false)
				if err != nil {
					return false, err
				}
				if len(evals) == 0 || evals[0].kind != cand.kind || evals[0].result.State != api.AutoPickupReady {
					return false, nil
				}
				if err := s.startEvaluated(ctx, tx, c, evals[0]); err != nil {
					if _, refused := change.Reason(err); refused {
						return false, nil
					}
					return false, err
				}
				startedOne = true
				return true, nil
			})
		if err != nil {
			msg := sanitizeError(err)
			_, _ = s.pool.Exec(ctx, `UPDATE project_agent_auto_pickup SET last_error=$2,last_error_at=statement_timestamp()
				WHERE workspace_id=$1 AND project_id=$3`, p.WorkspaceID, msg, p.ProjectID)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if startedOne {
			started++
		}
	}
	if firstErr == nil && started > 0 {
		if _, err := s.pool.Exec(ctx, `UPDATE project_agent_auto_pickup SET last_error='',last_error_at=NULL WHERE workspace_id=$1 AND project_id=$2`,
			p.WorkspaceID, p.ProjectID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return started, firstErr
}

// loadIssueAutoPickup explains what auto-pickup does with an issue. It returns
// nil only when auto-pickup is off and the issue is not held.
func (s *Service) loadIssueAutoPickup(ctx context.Context, tx *change.Tx, issue string) (*api.IssueAutoPickup, error) {
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return nil, err
	}
	var issueType, category string
	var held bool
	err = tx.DB().QueryRow(ctx, `SELECT i.type,col.category,
			EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
		FROM issues i JOIN columns col ON col.project_id=i.project_id AND col.id=i.column_id
		WHERE i.project_id=$1 AND i.id=$2`, tx.ProjectID, issue).Scan(&issueType, &category, &held)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if (issueType == "epic" || category == "done") && !held {
		return nil, nil
	}
	if !c.Enabled && !held {
		return nil, nil
	}
	evals, err := s.evaluateIssues(ctx, tx, c, issue, false)
	if err != nil || len(evals) == 0 {
		return nil, err
	}
	return &evals[0].result, nil
}

// resolved is the same rule as in the eligibility evaluation.
func resolved(b store.ListIssueBlockersRow, mode api.AutoPickupBlockerMode) bool {
	if b.Category == "done" {
		return true
	}
	return mode == api.AutoPickupBlockerSessionDone &&
		b.SessionState == string(api.AgentSessionDone) &&
		(b.ReviewVerdict == "" || b.ReviewVerdict == string(api.AgentReviewApproved))
}
