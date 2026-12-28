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
	shownBlockers          = 25
)

// loadAutoPickup returns the defaults if nobody has saved auto-pickup yet.
// Only a saved row has an EnabledBy.
func loadAutoPickup(ctx context.Context, tx *change.Tx) (api.ProjectAgentAutoPickup, error) {
	out := api.ProjectAgentAutoPickup{
		MaxConcurrent:   1,
		BlockerMode:     api.AutoPickupBlockerDoneColumn,
		MaxReviewRounds: defaultMaxReviewRounds,
		MergeOnApprove:  false,
	}
	var by api.Person
	err := tx.DB().QueryRow(ctx, `SELECT a.enabled,a.agent_id,a.column_id,a.in_progress_column_id,a.review_column_id,a.done_column_id,
			a.reviewer_agent_id,a.max_concurrent,a.blocker_mode,a.max_review_rounds,a.merge_on_approve,a.updated_at,u.id,u.name
		FROM project_agent_auto_pickup a JOIN users u ON u.id=a.enabled_by WHERE a.workspace_id=$1 AND a.project_id=$2`,
		tx.Actor.WorkspaceID, tx.ProjectID).
		Scan(&out.Enabled, &out.AgentId, &out.ColumnId, &out.InProgressColumnId, &out.ReviewColumnId, &out.DoneColumnId,
			&out.ReviewerAgentId, &out.MaxConcurrent, &out.BlockerMode, &out.MaxReviewRounds, &out.MergeOnApprove, &out.UpdatedAt, &by.Id, &by.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	out.EnabledBy = &by
	return out, err
}

// saveAutoPickup returns what the audit log says about the change. The person
// who saves is the one whom automatic sessions are recorded under.
func saveAutoPickup(ctx context.Context, tx *change.Tx, in api.ProjectAgentAutoPickupInput, settings api.ProjectAgentSettings) (string, error) {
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

	switch {
	case in.MaxConcurrent < 1 || in.MaxConcurrent > maxPickupConcurrent:
		return "", change.Invalid(fmt.Sprintf("Choose 1–%d sessions at a time for auto-pickup.", maxPickupConcurrent))
	case !in.BlockerMode.Valid():
		return "", change.Invalid("Choose when a blocking issue counts as resolved.")
	case maxRounds < 1 || maxRounds > maxReviewRoundsLimit:
		return "", change.Invalid(fmt.Sprintf("Choose 1–%d maximum review rounds.", maxReviewRoundsLimit))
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

	_, err := tx.DB().Exec(ctx, `INSERT INTO project_agent_auto_pickup(
			project_id,workspace_id,enabled,agent_id,column_id,in_progress_column_id,review_column_id,done_column_id,
			reviewer_agent_id,max_concurrent,blocker_mode,max_review_rounds,merge_on_approve,enabled_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (project_id) DO UPDATE SET
			enabled=excluded.enabled,agent_id=excluded.agent_id,column_id=excluded.column_id,
			in_progress_column_id=excluded.in_progress_column_id,review_column_id=excluded.review_column_id,
			done_column_id=excluded.done_column_id,reviewer_agent_id=excluded.reviewer_agent_id,
			max_concurrent=excluded.max_concurrent,blocker_mode=excluded.blocker_mode,
			max_review_rounds=excluded.max_review_rounds,merge_on_approve=excluded.merge_on_approve,
			enabled_by=excluded.enabled_by,updated_at=statement_timestamp()`,
		tx.ProjectID, tx.Actor.WorkspaceID, in.Enabled, in.AgentId, in.ColumnId,
		in.InProgressColumnId, in.ReviewColumnId, in.DoneColumnId, in.ReviewerAgentId,
		in.MaxConcurrent, in.BlockerMode, maxRounds, mergeOnApprove, tx.Actor.UserID)
	if err != nil {
		return "", err
	}
	if !in.Enabled {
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

// releaseAutoPickup turns auto-pickup off (or clears reviewer) where this agent
// may no longer work. It comes after the change to project_access.
func releaseAutoPickup(ctx context.Context, tx *change.Tx, agent string) error {
	if _, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup p SET enabled=false,agent_id=NULL,updated_at=statement_timestamp()
		WHERE p.workspace_id=$1 AND p.agent_id=$2
		AND NOT EXISTS(SELECT FROM project_access x WHERE x.workspace_id=p.workspace_id AND x.project_id=p.project_id AND x.user_id=p.agent_id)`,
		tx.Actor.WorkspaceID, agent); err != nil {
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
	err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE project_id=$1 AND `+unfinished, tx.ProjectID).Scan(&active)
	return active, err
}

// moveIssueColumn moves a live issue to another column inside an existing
// project-locked transaction and records the move in issue history.
func moveIssueColumn(ctx context.Context, tx *change.Tx, issueID, columnID string) error {
	if issueID == "" || columnID == "" {
		return nil
	}
	before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) || strings.EqualFold(before.ColumnID, columnID) {
		return nil
	}
	if err != nil {
		return err
	}
	category, err := tx.Q.ColumnCategory(ctx, store.ColumnCategoryParams{ProjectID: tx.ProjectID, ID: columnID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	done := category == string(api.Done)
	sprintID := before.SprintID
	if !done && sprintID != nil {
		var status string
		err := tx.DB().QueryRow(ctx, `SELECT status FROM sprints WHERE project_id=$1 AND id=$2`, tx.ProjectID, *sprintID).Scan(&status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if status == string(api.SprintCompleted) {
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
			due_date,points,release_id,flagged,deletion_batch_id,sprint_id,delegate_id`,
		tx.ProjectID, issueID, columnID, done, sprintID).
		Scan(&after.ID, &after.WorkspaceID, &after.ProjectID, &after.Number, &after.Title, &after.Description,
			&after.Type, &after.Priority, &after.ColumnID, &after.AssigneeID, &after.ReporterID, &after.Rank,
			&after.PositionVersion, &after.DoneAt, &after.DeletedAt, &after.CreatedAt, &after.UpdatedAt,
			&after.ParentID, &after.Body, &after.BodyVersion, &after.StartDate, &after.DueDate, &after.Points,
			&after.ReleaseID, &after.Flagged, &after.DeletionBatchID, &after.SprintID, &after.DelegateID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Record(ctx, "api", "move", change.Transition{Before: &before, After: after})
}

// agentPickupProblem checks whether one specific agent profile and the shared
// project/sandbox/GitHub prerequisites can start automatic sessions.
func (s *Service) agentPickupProblem(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup, agentID string) (state api.IssueAutoPickupState, reason string, err error) {
	no := func(reason string) (api.IssueAutoPickupState, string, error) {
		return api.AutoPickupUnavailable, reason, nil
	}
	var paused bool
	settings := Settings{}
	err = tx.DB().QueryRow(ctx, `SELECT u.name,a.paused,a.tool,a.provider,a.model,a.key_name`+allowedAgents+`AND a.id=$3`,
		tx.Actor.WorkspaceID, tx.ProjectID, agentID).
		Scan(&settings.Name, &paused, &settings.Tool, &settings.Provider, &settings.Model, &settings.KeyName)
	if errors.Is(err, pgx.ErrNoRows) {
		return no("The auto-pickup agent may no longer work in this project. Choose another one in the project settings.")
	}
	if err != nil {
		return "", "", err
	}
	if paused {
		return api.AutoPickupPaused, "", nil
	}
	if !s.available() {
		return no("Agents cannot run on this server yet.")
	}
	may := func(user string) (bool, error) {
		status, err := access.Check(ctx, tx.DB(), access.Actor{WorkspaceID: tx.Actor.WorkspaceID, UserID: user}, tx.ProjectID, issueWrite)
		return status == 0, err
	}
	if ok, err := may(agentID); err != nil {
		return "", "", err
	} else if !ok {
		return no(settings.Name + " cannot edit issues in this project.")
	}
	var person bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM users WHERE id=$1 AND kind='person')`, c.EnabledBy.Id).Scan(&person)
	if err != nil {
		return "", "", err
	}
	if ok, err := may(c.EnabledBy.Id); err != nil {
		return "", "", err
	} else if !ok || !person {
		return no(c.EnabledBy.Name + " set up auto-pickup but can no longer edit issues here. Someone else must save it again.")
	}
	if settings.Endpoint, err = loadEndpoint(ctx, tx, settings.Provider, settings.Model); err != nil {
		return "", "", err
	}
	if problem := settings.providerProblem(); problem != "" {
		return no(problem)
	}
	if s.options.Runner != RunnerAuto {
		return "", "", nil
	}

	provider, err := activeSandbox(ctx, tx)
	if err != nil {
		return "", "", err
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
			return "", "", err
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
		return "", "", err
	case !connected:
		return no("GitHub is not connected. Agents need it to read the code and open pull requests.")
	case repositories == 0:
		return no("This project has no linked GitHub repository.")
	case repositories > MaxRepositories:
		return no(fmt.Sprintf("This project has %d linked GitHub repositories, more than the limit of %d for an agent.", repositories, MaxRepositories))
	}
	return "", "", nil
}

// pickupProblem tells why auto-pickup starts nothing in this project at all: its
// agent is paused, or something is unavailable and reason says what. A session
// that must fail is not worth starting, because an issue is only picked up once.
// The state is empty if nothing is in the way. Everyone in the project may read
// the reason.
func (s *Service) pickupProblem(ctx context.Context, tx *change.Tx, c api.ProjectAgentAutoPickup) (state api.IssueAutoPickupState, reason string, err error) {
	no := func(reason string) (api.IssueAutoPickupState, string, error) {
		return api.AutoPickupUnavailable, reason, nil
	}
	if !c.Enabled || c.AgentId == nil || c.ColumnId == nil || c.EnabledBy == nil {
		return no("Auto-pickup is off.")
	}
	var open bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM columns WHERE project_id=$1 AND id=$2 AND category<>'done')`,
		tx.ProjectID, *c.ColumnId).Scan(&open)
	if err != nil {
		return "", "", err
	}
	if !open {
		return no("The auto-pickup column is not available. Choose another one in the project settings.")
	}
	return s.agentPickupProblem(ctx, tx, c, *c.AgentId)
}

// TickAutoPickup starts sessions on the issues that are ready, in every project
// with auto-pickup. It returns how many it started. A project that fails does not
// hold up the others: the first error comes back at the end. Several workers can
// run it together, because each project is locked for its turn.
func (s *Service) TickAutoPickup(ctx context.Context) (int, error) {
	if !s.available() {
		return 0, nil
	}
	list, err := store.New(s.pool).ListEnabledAutoPickupProjects(ctx)
	if err != nil {
		return 0, err
	}
	var total int
	var first error
	for _, p := range list {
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

func (s *Service) hasPickupCandidate(ctx context.Context, p store.ListEnabledAutoPickupProjectsRow) (bool, error) {
	q := store.New(s.pool)
	if p.ReviewerAgentID != nil && p.ReviewColumnID != nil && p.DoneColumnID != nil && p.InProgressColumnID != nil {
		reviews, err := q.ListEligibleReviewPickupIssues(ctx, store.ListEligibleReviewPickupIssuesParams{
			ProjectID: p.ProjectID, ReviewColumnID: *p.ReviewColumnID, MaxReviewRounds: p.MaxReviewRounds, Slots: 1,
		})
		if err != nil {
			return false, err
		}
		if len(reviews) > 0 {
			return true, nil
		}
		rework, err := q.ListEligibleReworkPickupIssues(ctx, store.ListEligibleReworkPickupIssuesParams{
			ProjectID: p.ProjectID, InProgressColumnID: *p.InProgressColumnID, MaxReviewRounds: p.MaxReviewRounds, Slots: 1,
		})
		if err != nil {
			return false, err
		}
		if len(rework) > 0 {
			return true, nil
		}
	}
	if p.ColumnID != nil {
		some, err := q.ListEligibleAutoPickupIssues(ctx, store.ListEligibleAutoPickupIssuesParams{
			ProjectID: p.ProjectID, ColumnID: *p.ColumnID, BlockerMode: p.BlockerMode, Slots: 1,
		})
		if err != nil {
			return false, err
		}
		return len(some) > 0, nil
	}
	return false, nil
}

func (s *Service) pickUp(ctx context.Context, p store.ListEnabledAutoPickupProjectsRow) (int, error) {
	if p.ColumnID == nil {
		return 0, nil
	}
	// Most of the time there is nothing to do. Find that out without the lock,
	// which people's own changes in the project would have to wait for.
	hasWork, err := s.hasPickupCandidate(ctx, p)
	if err != nil || !hasWork {
		return 0, err
	}
	started := 0
	err = change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, p.WorkspaceID, p.EnabledBy, p.ProjectID,
		func(ctx context.Context, tx *change.Tx) (bool, error) {
			c, err := loadAutoPickup(ctx, tx)
			// Someone else may have saved the settings just now. The next tick runs
			// under their name.
			if err != nil || !c.Enabled || c.EnabledBy == nil || c.EnabledBy.Id != tx.Actor.UserID {
				return false, err
			}
			active, err := activeSessions(ctx, tx)
			if err != nil || active >= c.MaxConcurrent {
				return false, err
			}

			// 1. Review sessions first so in-flight PRs finish and unblock dependents.
			if active < c.MaxConcurrent && c.ReviewerAgentId != nil && c.ReviewColumnId != nil && c.DoneColumnId != nil && c.InProgressColumnId != nil {
				if state, _, err := s.agentPickupProblem(ctx, tx, c, *c.ReviewerAgentId); err != nil {
					return false, err
				} else if state == "" {
					reviews, err := tx.Q.ListEligibleReviewPickupIssues(ctx, store.ListEligibleReviewPickupIssuesParams{
						ProjectID: tx.ProjectID, ReviewColumnID: *c.ReviewColumnId, MaxReviewRounds: int32(c.MaxReviewRounds), Slots: int32(c.MaxConcurrent - active),
					})
					if err != nil {
						return false, err
					}
					for _, issue := range reviews {
						round := int(issue.PriorReviews) + 1
						o := startOptions{
							verb:        "Auto-picked for review by",
							suffix:      fmt.Sprintf(" (round %d)", round),
							action:      "agent.review_picked",
							role:        api.AgentSessionRoleReview,
							reviewRound: round,
						}
						_, err := s.startSessionWith(ctx, tx, issue.ID, *c.ReviewerAgentId, "", o)
						if _, refused := change.Reason(err); refused {
							continue
						}
						if err != nil {
							return false, err
						}
						started++
						active++
					}
				}
			}

			if active >= c.MaxConcurrent {
				return started > 0, nil
			}
			if state, _, err := s.pickupProblem(ctx, tx, c); err != nil || state != "" {
				return started > 0, err
			}

			// 2. Worker rework sessions for tickets sent back to In progress by reviewer.
			if c.ReviewerAgentId != nil && c.InProgressColumnId != nil {
				rework, err := tx.Q.ListEligibleReworkPickupIssues(ctx, store.ListEligibleReworkPickupIssuesParams{
					ProjectID: tx.ProjectID, InProgressColumnID: *c.InProgressColumnId, MaxReviewRounds: int32(c.MaxReviewRounds), Slots: int32(c.MaxConcurrent - active),
				})
				if err != nil {
					return false, err
				}
				for _, issue := range rework {
					o := startOptions{
						verb:        "Auto-picked for rework by",
						suffix:      fmt.Sprintf(" (after review round %d)", issue.ReviewRound),
						action:      "agent.rework_picked",
						role:        api.AgentSessionRoleWorker,
						reviewRound: int(issue.ReviewRound),
					}
					_, err := s.startSessionWith(ctx, tx, issue.ID, *c.AgentId, "", o)
					if _, refused := change.Reason(err); refused {
						continue
					}
					if err != nil {
						return false, err
					}
					started++
					active++
				}
			}

			// 3. Fresh tickets from the pickup column.
			if active < c.MaxConcurrent {
				ready, err := tx.Q.ListEligibleAutoPickupIssues(ctx, store.ListEligibleAutoPickupIssuesParams{
					ProjectID: tx.ProjectID, ColumnID: *c.ColumnId, BlockerMode: string(c.BlockerMode), Slots: int32(c.MaxConcurrent - active),
				})
				if err != nil {
					return false, err
				}
				for _, issue := range ready {
					o := startOptions{verb: "Auto-picked by", action: "agent.auto_picked", role: api.AgentSessionRoleWorker}
					if issue.Blockers > 0 {
						o.suffix = " (all blockers resolved)"
					}
					_, err := s.startSessionWith(ctx, tx, issue.ID, *c.AgentId, "", o)
					if _, refused := change.Reason(err); refused {
						continue // Nothing was written.
					}
					if err != nil {
						return false, err
					}
					if c.InProgressColumnId != nil {
						if err := moveIssueColumn(ctx, tx, issue.ID, *c.InProgressColumnId); err != nil {
							return false, err
						}
					}
					started++
					active++
				}
			}
			return started > 0, nil
		})
	if err != nil {
		return 0, err // Everything was rolled back.
	}
	return started, nil
}

// loadIssueAutoPickup explains what auto-pickup does with an issue that has no
// session yet. It returns nil if the issue is none of its business.
func (s *Service) loadIssueAutoPickup(ctx context.Context, tx *change.Tx, issue string) (*api.IssueAutoPickup, error) {
	c, err := loadAutoPickup(ctx, tx)
	if err != nil || !c.Enabled || c.AgentId == nil || c.ColumnId == nil {
		return nil, err
	}
	out := &api.IssueAutoPickup{BlockerMode: c.BlockerMode, MaxConcurrent: c.MaxConcurrent, Blockers: []api.IssueAutoPickupBlocker{}}
	var agent api.Agent
	var concerned bool
	err = tx.DB().QueryRow(ctx, `SELECT i.type<>'epic' AND i.column_id=$3,u.id,u.name,coalesce(u.avatar_color,'') FROM issues i,users u
		WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL AND u.id=$4`, tx.ProjectID, issue, *c.ColumnId, *c.AgentId).
		Scan(&concerned, &agent.Id, &agent.Name, &agent.AvatarColor)
	if err != nil || !concerned {
		return nil, err
	}
	out.Agent = &agent
	if out.ActiveSessions, err = activeSessions(ctx, tx); err != nil {
		return nil, err
	}
	blockers, err := tx.Q.ListIssueBlockers(ctx, store.ListIssueBlockersParams{ProjectID: tx.ProjectID, IssueID: issue})
	if err != nil {
		return nil, err
	}
	for _, b := range blockers {
		if resolved(b, c.BlockerMode) || len(out.Blockers) == shownBlockers {
			continue
		}
		shown := api.IssueAutoPickupBlocker{Id: b.ID, Key: b.IssueKey, Title: b.Title, ColumnName: b.ColumnName}
		if b.SessionState != "" {
			state := api.AgentSessionState(b.SessionState)
			shown.SessionState = &state
		}
		out.Blockers = append(out.Blockers, shown)
	}
	state, reason, err := s.pickupProblem(ctx, tx, c)
	if err != nil {
		return nil, err
	}
	switch {
	case state != "":
		out.State = state
		if reason != "" {
			out.Reason = &reason
		}
	case len(out.Blockers) > 0:
		out.State = api.AutoPickupWaitingOnBlockers
	case out.ActiveSessions >= c.MaxConcurrent:
		out.State = api.AutoPickupAtCapacity
	default:
		out.State = api.AutoPickupReady
	}
	return out, nil
}

// resolved is the same rule as in ListEligibleAutoPickupIssues.
func resolved(b store.ListIssueBlockersRow, mode api.AutoPickupBlockerMode) bool {
	if b.Category == "done" {
		return true
	}
	return mode == api.AutoPickupBlockerSessionDone &&
		b.SessionState == string(api.AgentSessionDone) &&
		(b.ReviewVerdict == "" || b.ReviewVerdict == string(api.AgentReviewApproved))
}
