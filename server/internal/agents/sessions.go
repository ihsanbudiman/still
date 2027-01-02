package agents

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/change"
	"still/internal/notify"
	"still/internal/store"
)

const (
	activityLimit = 200
	replyLimit    = 5000
	promptLimit   = 5000
)

func resolveIssue(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		return tx.Q.IssueProject(ctx, store.IssueProjectParams{WorkspaceID: tx.Actor.WorkspaceID, ID: id})
	}
}

// A session belongs to its issue: it disappears while the issue is deleted.
func resolveSession(id string) func(context.Context, *change.Tx) (string, error) {
	return func(ctx context.Context, tx *change.Tx) (string, error) {
		if !change.ValidID(id) {
			return "", change.NotFound
		}
		var project string
		err := tx.DB().QueryRow(ctx, `SELECT s.project_id FROM agent_sessions s JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
			WHERE s.workspace_id=$1 AND s.id=$2 AND i.deleted_at IS NULL`, tx.Actor.WorkspaceID, id).Scan(&project)
		return project, err
	}
}

func authorizeRead(ctx context.Context, tx *change.Tx, resolve func(context.Context, *change.Tx) (string, error)) error {
	project, err := resolve(ctx, tx)
	if err != nil {
		return err
	}
	tx.ProjectID = project
	return tx.Check(ctx, project, projectRead)
}

// Members see what runs and who receives the code. The instructions and the
// key name stay with administrators.
const sessionQuery = `SELECT s.id,s.issue_id,p.key||'-'||i.number,a.id,a.name,a.avatar_color,d.id,d.name,s.state,s.role,s.review_verdict,s.review_round,
	s.origin,s.cycle,
	s.settings->>'tool',s.settings->>'provider',s.settings->>'model',(s.settings->>'maxMinutes')::int,(s.settings->>'maxCostCents')::int,nullif(s.settings->>'prompt',''),
	s.input_tokens,s.output_tokens,s.cost_cents,s.active_seconds,s.pull_url,
	coalesce((SELECT jsonb_agg(jsonb_build_object('repository',r.full_name,'url',r.pull_url) ORDER BY r.position) FROM agent_session_repositories r
		WHERE r.project_id=s.project_id AND r.session_id=s.id AND r.pull_url IS NOT NULL),'[]'),s.outcome,s.version,s.created_at,s.started_at,s.updated_at,s.finished_at
	FROM agent_sessions s JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id JOIN projects p ON p.id=s.project_id
	JOIN users a ON a.id=s.agent_id JOIN users d ON d.id=s.delegated_by WHERE s.project_id=$1 `

func scanSession(row pgx.Row) (api.AgentSession, error) {
	var s api.AgentSession
	err := row.Scan(&s.Id, &s.IssueId, &s.IssueKey, &s.Agent.Id, &s.Agent.Name, &s.Agent.AvatarColor, &s.DelegatedBy.Id, &s.DelegatedBy.Name, &s.State,
		&s.Role, &s.ReviewVerdict, &s.ReviewRound, &s.Origin, &s.Cycle,
		&s.Tool, &s.Provider, &s.Model, &s.MaxMinutes, &s.MaxCostCents, &s.Prompt,
		&s.Usage.InputTokens, &s.Usage.OutputTokens, &s.Usage.CostCents, &s.Usage.ActiveSeconds, &s.PullUrl, &s.Pulls, &s.Outcome, &s.Version,
		&s.CreatedAt, &s.StartedAt, &s.UpdatedAt, &s.FinishedAt)
	return s, err
}

func loadSession(ctx context.Context, tx *change.Tx, id string) (api.AgentSession, error) {
	return scanSession(tx.DB().QueryRow(ctx, sessionQuery+`AND s.id=$2`, tx.ProjectID, id))
}

func loadDetail(ctx context.Context, tx *change.Tx, id string, after int) (api.AgentSessionDetail, error) {
	var out api.AgentSessionDetail
	var err error
	if out.Session, err = loadSession(ctx, tx, id); err != nil {
		return out, err
	}
	rows, err := tx.DB().Query(ctx, `SELECT a.id,a.seq,a.kind,a.body,u.id,u.name,a.created_at FROM agent_activities a JOIN users u ON u.id=a.author_id
		WHERE a.project_id=$1 AND a.session_id=$2 AND a.seq>$3 ORDER BY a.seq LIMIT $4`, tx.ProjectID, id, after, activityLimit+1)
	if err != nil {
		return out, err
	}
	out.Activities, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.AgentActivity, error) {
		var a api.AgentActivity
		err := row.Scan(&a.Id, &a.Seq, &a.Kind, &a.Text, &a.Author.Id, &a.Author.Name, &a.CreatedAt)
		return a, err
	})
	if len(out.Activities) > activityLimit {
		out.Activities = out.Activities[:activityLimit]
		out.NextAfter = &out.Activities[activityLimit-1].Seq
	}
	return out, err
}

func (s *Service) session(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	id := strings.ToLower(r.PathValue("id"))
	if err := authorizeRead(ctx, tx, resolveSession(id)); err != nil {
		return nil, err
	}
	invalid := change.Invalid("Use a valid activity cursor.")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) > 1 || len(query) == 1 && len(query["after"]) != 1 {
		return nil, invalid
	}
	after := 0
	if query.Has("after") {
		after, err = strconv.Atoi(query.Get("after"))
		if err != nil || after < 0 || after > 1<<31-1 {
			return nil, invalid
		}
	}
	return loadDetail(ctx, tx, id, after)
}

// Only agents allowed in this project are offered, so the others stay unknown
// to people who are not administrators.
const allowedAgents = ` FROM agent_profiles a JOIN users u ON u.id=a.id
	JOIN memberships m ON m.workspace_id=a.workspace_id AND m.user_id=a.id AND m.active
	JOIN project_access x ON x.workspace_id=a.workspace_id AND x.user_id=a.id AND x.project_id=$2
	WHERE a.workspace_id=$1 AND a.deleted_at IS NULL `

// ForProject lists the agents that people can delegate to in a project.
func ForProject(ctx context.Context, tx *change.Tx, project string) ([]api.ProjectAgent, error) {
	rows, err := tx.DB().Query(ctx, `SELECT a.id,u.name,u.avatar_color,a.paused`+allowedAgents+`ORDER BY lower(u.name),a.id`,
		tx.Actor.WorkspaceID, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.ProjectAgent, error) {
		var a api.ProjectAgent
		err := row.Scan(&a.Id, &a.Name, &a.AvatarColor, &a.Paused)
		return a, err
	})
}

func (s *Service) loadDelegation(ctx context.Context, tx *change.Tx, issue string) (api.IssueDelegation, error) {
	out := api.IssueDelegation{Available: s.available()}
	var id, name, color *string
	var columnID, category string
	var flagged bool
	err := tx.DB().QueryRow(ctx, `SELECT u.id,u.name,u.avatar_color,i.column_id::text,coalesce(col.category,''),i.flagged,
			EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=i.project_id AND h.issue_id=i.id)
		FROM issues i LEFT JOIN users u ON u.id=i.delegate_id
		LEFT JOIN columns col ON col.project_id=i.project_id AND col.id=i.column_id
		WHERE i.project_id=$1 AND i.id=$2 AND i.deleted_at IS NULL`, tx.ProjectID, issue).
		Scan(&id, &name, &color, &columnID, &category, &flagged, &out.Held)
	if err != nil {
		return out, err
	}
	if id != nil && name != nil && color != nil {
		out.Delegate = &api.Agent{Id: *id, Name: *name, AvatarColor: *color}
	}
	rows, err := tx.DB().Query(ctx, `SELECT a.id,u.name,u.avatar_color,a.tool,a.provider,a.model,a.paused`+allowedAgents+`ORDER BY lower(u.name),a.id`,
		tx.Actor.WorkspaceID, tx.ProjectID)
	if err != nil {
		return out, err
	}
	out.Agents, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.AgentOption, error) {
		var a api.AgentOption
		err := row.Scan(&a.Id, &a.Name, &a.AvatarColor, &a.Tool, &a.Provider, &a.Model, &a.Paused)
		return a, err
	})
	if err != nil {
		return out, err
	}
	latest, err := scanSession(tx.DB().QueryRow(ctx, sessionQuery+`AND s.issue_id=$2 AND NOT s.cancelled_before_start ORDER BY s.created_at DESC,s.id DESC LIMIT 1`, tx.ProjectID, issue))
	if errors.Is(err, pgx.ErrNoRows) {
		out.AutoPickup, err = s.loadIssueAutoPickup(ctx, tx, issue)
		return out, err
	}
	if err != nil {
		return out, err
	}
	out.Session = &latest
	out.AutoPickup, err = s.loadIssueAutoPickup(ctx, tx, issue)
	if err != nil {
		return out, err
	}
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return out, err
	}
	paused, err := workspacePaused(ctx, tx)
	if err != nil {
		return out, err
	}
	hasPR, rearmed, err := loadIssueRearmFlags(ctx, tx, issue, &latest)
	if err != nil {
		return out, err
	}
	out.NextAction = computeNextAction(nextActionInput{
		session: &latest, columnID: columnID, columnCategory: category, pickup: c,
		workspacePaused: paused, held: out.Held, flagged: flagged, available: s.available(),
		maxReviewRounds: c.MaxReviewRounds, hasPR: hasPR, rearmed: rearmed,
	})
	return out, nil
}

func (s *Service) issueDelegation(ctx context.Context, tx *change.Tx, r *http.Request) (any, error) {
	id := strings.ToLower(r.PathValue("id"))
	if err := authorizeRead(ctx, tx, resolveIssue(id)); err != nil {
		return nil, err
	}
	return s.loadDelegation(ctx, tx, id)
}

func (s *Service) delegate(ctx context.Context, tx *change.Tx, in api.DelegateIssueInput, issue string) (any, error) {
	prompt := ""
	if in.Prompt != nil {
		prompt = strings.TrimSpace(*in.Prompt)
	}
	if utf8.RuneCountInString(prompt) > promptLimit || strings.ContainsRune(prompt, 0) {
		return nil, change.Invalid("Keep the additional instructions within 5,000 characters.")
	}
	if in.RetryOf != nil {
		retry := strings.ToLower(strings.TrimSpace(in.RetryOf.String()))
		if !change.ValidID(retry) {
			return nil, change.Invalid("Choose a finished session of this issue to retry.")
		}
		latest, err := scanSession(tx.DB().QueryRow(ctx, sessionQuery+`AND s.issue_id=$2 AND NOT s.cancelled_before_start ORDER BY s.created_at DESC,s.id DESC LIMIT 1`, tx.ProjectID, issue))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, change.Invalid("Choose a finished session of this issue to retry.")
		}
		if err != nil {
			return nil, err
		}
		if latest.Id != retry {
			return nil, change.Conflict("stale_session", "Only the latest session on this issue can be retried.")
		}
		if latest.State != api.AgentSessionDone && latest.State != api.AgentSessionFailed && latest.State != api.AgentSessionStopped {
			return nil, change.Invalid("Only a finished session can be retried.")
		}
		col, err := loadIssueColumnState(ctx, tx, issue)
		if err != nil {
			return nil, err
		}
		if col.category == string(api.Done) {
			return nil, change.Invalid("Done issues cannot be retried. Move the issue out of Done first.")
		}
		if in.Resume != nil && *in.Resume {
			tag, err := tx.DB().Exec(ctx, `UPDATE project_agent_auto_pickup SET paused_at=NULL,paused_by=NULL,paused_reason=NULL,
					failures_since=statement_timestamp(),last_error='',last_error_at=NULL,updated_at=statement_timestamp()
				WHERE workspace_id=$1 AND project_id=$2`, tx.Actor.WorkspaceID, tx.ProjectID)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() > 0 {
				if err := record(ctx, tx, "project.agents.resumed", "Auto-pickup", "Resumed"); err != nil {
					return nil, err
				}
			}
		}
		c, err := loadAutoPickup(ctx, tx)
		if err != nil {
			return nil, err
		}
		paused, err := workspacePaused(ctx, tx)
		if err != nil {
			return nil, err
		}
		hasPR, rearmed, err := loadIssueRearmFlags(ctx, tx, issue, &latest)
		if err != nil {
			return nil, err
		}
		action := computeNextAction(nextActionInput{
			session: &latest, columnID: col.columnID, columnCategory: col.category, pickup: c,
			workspacePaused: paused, held: col.held, flagged: col.flagged, available: s.available(),
			maxReviewRounds: c.MaxReviewRounds, hasPR: hasPR, rearmed: rearmed,
		})
		if action == nil {
			return nil, change.Invalid("This session has no next action to run.")
		}
		if action.Kind == api.AgentActionRetryMerge {
			return nil, change.Conflict("merge_retry_unavailable", "Retry merge must be requested through the delegation action.")
		}
		if latest.Origin == api.AgentSessionOriginAuto {
			if paused {
				return nil, change.Conflict("workspace_paused", "Agents are paused for the workspace. Resume them before retrying.")
			}
			if !c.Enabled && action.Kind != api.AgentActionSendToReview {
				return nil, change.Conflict("auto_pickup_off", "Auto-pickup is off in this project. Enable it or delegate manually instead.")
			}
			if c.PausedAt != nil && pauseBlocksAction(c, action.Kind, &latest) {
				return nil, change.Conflict("auto_pickup_paused", "Auto-pickup is paused. Resume auto-pickup before retrying.")
			}
			if col.held {
				return nil, change.Conflict("issue_held", "This issue is on hold for agents. Release the hold before retrying.")
			}
			if col.flagged {
				return nil, change.Conflict("issue_flagged", "This issue is flagged. Unflag it before retrying.")
			}
		}
		var maxCycle int
		if err := tx.DB().QueryRow(ctx, `SELECT coalesce(max(cycle),1) FROM agent_sessions WHERE project_id=$1 AND issue_id=$2`,
			tx.ProjectID, issue).Scan(&maxCycle); err != nil {
			return nil, err
		}
		if maxCycle < latest.Cycle {
			maxCycle = latest.Cycle
		}
		origin := latest.Origin
		if action.Kind == api.AgentActionSendToReview {
			if c.ReviewColumnId != nil {
				var expected []string
				if c.InProgressColumnId != nil {
					expected = append(expected, *c.InProgressColumnId)
				} else if c.ColumnId != nil {
					expected = append(expected, *c.ColumnId)
				}
				if _, err := moveIssueColumnIfIn(ctx, tx, issue, *c.ReviewColumnId, expected...); err != nil {
					return nil, err
				}
			}
			if c.ReviewColumnId != nil && c.ReviewerAgentId != nil && c.Enabled && !paused &&
				(c.PausedAt == nil || isFailurePause(c)) {
				evals, err := s.evaluateIssues(ctx, tx, c, issue, false)
				if err != nil {
					return nil, err
				}
				for _, e := range evals {
					if e.kind == "review" && e.result.State == api.AutoPickupReady {
						if err := s.startEvaluated(ctx, tx, c, e); err != nil {
							if _, refused := change.Reason(err); !refused {
								return nil, err
							}
						}
						break
					}
				}
			}
			return s.loadDelegation(ctx, tx, issue)
		}
		o := startOptions{origin: origin, action: "agent.retried"}
		var agentID string
		switch action.Kind {
		case api.AgentActionStartReview:
			agentID = stringValue(c.ReviewerAgentId)
			if agentID == "" {
				agentID = in.AgentId
			}
			o.verb, o.role = "Retried review with", api.AgentSessionRoleReview
			if rearmed && hasPR && latest.Role == api.AgentSessionRoleReview {
				o.cycle = maxCycle + 1
				o.reviewRound = 1
			} else {
				o.cycle = latest.Cycle
				if err := tx.DB().QueryRow(ctx, `SELECT coalesce(max(review_round),0)+1 FROM agent_sessions
					WHERE project_id=$1 AND issue_id=$2 AND role='review' AND cycle=$3 AND NOT cancelled_before_start`,
					tx.ProjectID, issue, max(latest.Cycle, 1)).Scan(&o.reviewRound); err != nil {
					return nil, err
				}
			}
			if c.Enabled && (latest.Origin == api.AgentSessionOriginManual || latest.Origin == api.AgentSessionOriginComment) {
				o.origin = api.AgentSessionOriginAuto
			}
		case api.AgentActionRetryReview:
			agentID = stringValue(c.ReviewerAgentId)
			if agentID == "" {
				agentID = in.AgentId
			}
			o.verb, o.role = "Retried review with", api.AgentSessionRoleReview
			o.cycle = max(latest.Cycle, 1)
			o.reviewRound = max(latest.ReviewRound, 1)
		case api.AgentActionStartRework:
			agentID = stringValue(c.AgentId)
			if agentID == "" {
				agentID = in.AgentId
			}
			o.verb, o.role = "Retried with", api.AgentSessionRoleWorker
			maxRounds := c.MaxReviewRounds
			if maxRounds < 1 {
				maxRounds = defaultMaxReviewRounds
			}
			if latest.ReviewRound < maxRounds {
				o.cycle = max(latest.Cycle, 1)
				o.reviewRound = max(latest.ReviewRound, 1)
			} else {
				o.cycle = maxCycle + 1
				o.reviewRound = 1
			}
		case api.AgentActionRunAnyway, api.AgentActionRetryWorker:
			agentID = stringValue(c.AgentId)
			if agentID == "" {
				agentID = in.AgentId
			}
			o.verb, o.role = "Retried with", api.AgentSessionRoleWorker
			o.cycle = maxCycle + 1
			o.reviewRound = latest.ReviewRound
		default:
			return nil, change.Invalid("This session has no next action to run.")
		}
		out, err := s.startSessionWith(ctx, tx, issue, agentID, prompt, o)
		if err != nil {
			return nil, err
		}
		moved := false
		switch action.Kind {
		case api.AgentActionStartReview, api.AgentActionRetryReview:
			if c.ReviewColumnId != nil {
				moved, err = moveIssueColumnIfIn(ctx, tx, issue, *c.ReviewColumnId)
			}
		case api.AgentActionStartRework:
			if c.InProgressColumnId != nil {
				moved, err = moveIssueColumnIfIn(ctx, tx, issue, *c.InProgressColumnId)
			}
		case api.AgentActionRunAnyway, api.AgentActionRetryWorker:
			if origin == api.AgentSessionOriginAuto && c.ColumnId != nil && c.InProgressColumnId != nil &&
				!strings.EqualFold(*c.ColumnId, *c.InProgressColumnId) {
				moved, err = moveIssueColumnIfIn(ctx, tx, issue, *c.InProgressColumnId, *c.ColumnId)
			}
		}
		if err != nil {
			return nil, err
		}
		if moved {
			fresh, err := s.loadDelegation(ctx, tx, issue)
			if err != nil {
				return nil, err
			}
			out = fresh
		}
		return out, nil
	}
	return s.startSession(ctx, tx, issue, in.AgentId, prompt, "")
}

// startSession opens a session that a person asked for.
func (s *Service) startSession(ctx context.Context, tx *change.Tx, issue, agentID, prompt, from string) (api.IssueDelegation, error) {
	return s.startSessionWith(ctx, tx, issue, agentID, prompt, startOptions{verb: "Delegated to", suffix: from, action: "agent.delegated"})
}

// startOptions say how a session came about. Its first entry reads verb, the
// agent's name and suffix. action is for the audit log.
type startOptions struct {
	verb, suffix, action string
	role                 api.AgentSessionRole
	origin               api.AgentSessionOrigin
	cycle                int
	reviewRound          int
}

// startSessionWith opens one session with a frozen copy of the agent's settings.
// The assignee does not change: a person still owns the result. The worker
// looks for queued sessions by itself, so nothing has to wake it. A refusal
// that change.Reason explains has written nothing.
func (s *Service) startSessionWith(ctx context.Context, tx *change.Tx, issue, agentID, prompt string, o startOptions) (api.IssueDelegation, error) {
	var none api.IssueDelegation
	before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issue})
	if err != nil {
		return none, err
	}
	invalid := change.Invalid("Choose an agent that is allowed in this project.")
	if !change.ValidID(agentID) {
		return none, invalid
	}
	var agent string
	var paused bool
	frozen := Settings{Prompt: prompt}
	err = tx.DB().QueryRow(ctx, `SELECT a.id,u.name,a.paused,a.tool,a.provider,a.model,a.key_name,a.instructions,a.max_minutes,a.max_cost_cents,a.version,
		(SELECT agent_instructions FROM projects WHERE id=$2)`+
		allowedAgents+`AND a.id=$3`, tx.Actor.WorkspaceID, tx.ProjectID, agentID).
		Scan(&agent, &frozen.Name, &paused, &frozen.Tool, &frozen.Provider, &frozen.Model, &frozen.KeyName, &frozen.Instructions,
			&frozen.MaxMinutes, &frozen.MaxCostCents, &frozen.ProfileVersion, &frozen.ProjectInstructions)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, invalid
	}
	if err != nil {
		return none, err
	}
	// The agent works under the same access rules as a person.
	status, err := access.Check(ctx, tx.DB(), access.Actor{WorkspaceID: tx.Actor.WorkspaceID, UserID: agent}, tx.ProjectID, issueWrite)
	if err != nil {
		return none, err
	}
	if status != 0 {
		return none, invalid
	}
	if !s.available() {
		return none, unavailable()
	}
	var workspacePaused bool
	if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_settings WHERE workspace_id=$1 AND starts_paused_at IS NOT NULL)`,
		tx.Actor.WorkspaceID).Scan(&workspacePaused); err != nil {
		return none, err
	}
	if workspacePaused {
		return none, change.Conflict("workspace_paused", "Agents are paused for this workspace.")
	}
	if paused {
		return none, change.Conflict("agent_paused", frozen.Name+" is paused and accepts no new work.")
	}
	// Without a usable provider the worker ends the session and says why.
	if frozen.Endpoint, err = loadEndpoint(ctx, tx, frozen.Provider, frozen.Model); err != nil {
		return none, err
	}
	role := o.role
	if role == "" {
		role = api.AgentSessionRoleWorker
	}
	origin := o.origin
	if origin == "" {
		origin = api.AgentSessionOriginManual
	}
	cycle := o.cycle
	if cycle < 1 {
		cycle = 1
	}
	// The project lock already puts two delegations in order. The unique index
	// holds even for code that forgets it.
	var session string
	err = tx.DB().QueryRow(ctx, `INSERT INTO agent_sessions(workspace_id,project_id,issue_id,agent_id,delegated_by,settings,role,review_round,origin,cycle)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (issue_id) WHERE `+unfinished+` DO NOTHING RETURNING id`,
		tx.Actor.WorkspaceID, tx.ProjectID, before.ID, agent, tx.Actor.UserID, frozen, role, o.reviewRound, origin, cycle).Scan(&session)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, change.Conflict("session_active", "An agent is already working on this issue. Stop that session first.")
	}
	if err != nil {
		return none, err
	}
	after := before
	after.DelegateID = &agent
	err = tx.DB().QueryRow(ctx, `UPDATE issues SET delegate_id=$3,updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 RETURNING updated_at`,
		tx.ProjectID, before.ID, agent).Scan(&after.UpdatedAt)
	if err != nil {
		return none, err
	}
	if err := tx.Record(ctx, "api", "delegate", change.Transition{Before: &before, After: after}); err != nil {
		return none, err
	}
	if err := addActivity(ctx, tx, session, api.AgentActivityNote, o.verb+" "+frozen.Name+o.suffix+"."); err != nil {
		return none, err
	}
	out, err := s.loadDelegation(ctx, tx, before.ID)
	if err != nil {
		return none, err
	}
	if err := record(ctx, tx, o.action, out.Session.IssueKey, o.verb+" "+frozen.Name); err != nil {
		return none, err
	}
	// The assignee still owns the result, so tell them as well as the watchers.
	event := notify.Event{IssueID: before.ID, Kind: "delegated", Watch: true}
	if before.AssigneeID != nil {
		event.OwnerID = *before.AssigneeID
	}
	return out, notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, event)
}

func (s *Service) reply(ctx context.Context, tx *change.Tx, in api.ReplyAgentInput, id string) (any, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" || utf8.RuneCountInString(text) > replyLimit || strings.ContainsRune(text, 0) {
		return nil, change.Invalid("Enter a reply of 1–5,000 characters.")
	}
	if in.ExpectedVersion < 1 {
		return nil, change.Invalid("Provide the session version.")
	}
	current, err := loadSession(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if current.State != api.AgentSessionNeedsReply {
		return nil, change.Conflict("session_not_waiting", "The agent is not waiting for a reply.")
	}
	if current.Version != in.ExpectedVersion {
		return nil, change.Conflict("version_conflict", "This session has changed. Refresh and read the latest question.")
	}
	if err := postReply(ctx, tx, id, text); err != nil {
		return nil, err
	}
	return loadSession(ctx, tx, id)
}

// postReply answers a session that waits for a reply. The caller has checked that.
func postReply(ctx context.Context, tx *change.Tx, id, text string) error {
	if err := addActivity(ctx, tx, id, api.AgentActivityReply, text); err != nil {
		return err
	}
	_, err := tx.DB().Exec(ctx, `UPDATE agent_sessions SET state='working',version=version+1,updated_at=statement_timestamp()
		WHERE project_id=$1 AND id=$2`, tx.ProjectID, id)
	return err
}

// stop needs no version: progress must never make a person miss the chance.
// The runner sees the state, and deletes the machine.
func (s *Service) stop(ctx context.Context, tx *change.Tx, _ struct{}, id string) (any, error) {
	current, err := loadSession(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	stopped, err := stopWhere(ctx, tx, `s.id=$4`, "Stopped.", id)
	if err != nil {
		return nil, err
	}
	if stopped == 0 {
		return nil, change.Conflict("session_finished", "This session has already finished.")
	}
	if err := record(ctx, tx, "agent.stopped", current.IssueKey, "Stopped "+current.Agent.Name); err != nil {
		return nil, err
	}
	return loadSession(ctx, tx, id)
}

// StopIssues ends the sessions of issues that are being deleted. The caller
// holds the project lock and has already deleted the issues.
func StopIssues(ctx context.Context, tx *change.Tx, ids []string) error {
	_, err := stopWhere(ctx, tx, `s.issue_id=ANY($4::text[]::uuid[])`, "The issue was deleted.", ids)
	return err
}

// stopWhere ends every unfinished session that matches. Condition is a fixed
// fragment about s that uses only $4. The caller holds the project lock, or
// the exclusive workspace lock when the sessions span projects.
func stopWhere(ctx context.Context, tx *change.Tx, condition, reason string, arg any) (int, error) {
	return stopWhereWithOptions(ctx, tx, condition, reason, arg, false)
}

// stopWhereWithOptions ends matching unfinished sessions. When
// cancelQueuedBeforeStart is true, queued sessions that never started are
// marked cancelled_before_start so pausing/stopping does not strand them.
func stopWhereWithOptions(ctx context.Context, tx *change.Tx, condition, reason string, arg any, cancelQueuedBeforeStart bool) (int, error) {
	cancelExpr := `s.cancelled_before_start`
	if cancelQueuedBeforeStart {
		cancelExpr = `CASE WHEN s.state='queued' AND s.started_at IS NULL THEN true ELSE s.cancelled_before_start END`
	}
	rows, err := tx.DB().Query(ctx, `WITH stopped AS (
			UPDATE agent_sessions s SET state='stopped',finished_at=statement_timestamp(),updated_at=statement_timestamp(),version=s.version+1,
				cancelled_before_start=`+cancelExpr+`,
				leased_until=NULL,due_at=statement_timestamp(),failures=0
			WHERE s.workspace_id=$1 AND s.`+unfinished+` AND `+condition+`
			RETURNING s.id,s.workspace_id,s.project_id,s.issue_id,s.delegated_by
		), revoked AS (
			UPDATE agent_session_tokens SET revoked_at=statement_timestamp()
			WHERE session_id IN (SELECT id FROM stopped) AND revoked_at IS NULL
		), noted AS (
			INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
			SELECT workspace_id,project_id,id,(SELECT coalesce(max(seq),0)+1 FROM agent_activities a WHERE a.session_id=stopped.id),'note',$2,$3 FROM stopped
		)
		SELECT id,project_id,issue_id,delegated_by FROM stopped`, tx.Actor.WorkspaceID, reason, tx.Actor.UserID, arg)
	if err != nil {
		return 0, err
	}
	type target struct{ ID, Project, Issue, Owner string }
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[target])
	if err != nil {
		return 0, err
	}
	ids := make([]string, len(targets))
	for i, t := range targets {
		ids[i] = t.ID
		if err := notify.Send(ctx, tx.DB(), tx.Actor, t.Project, notify.Event{IssueID: t.Issue, Kind: "agent_stopped", OwnerID: t.Owner}); err != nil {
			return 0, err
		}
	}
	if cancelQueuedBeforeStart {
		if err := moveCancelledFreshBack(ctx, tx, ids); err != nil {
			return 0, err
		}
	}
	return len(targets), nil
}

// addActivity appends one entry. The caller holds the project lock, so the
// next number cannot be taken twice.
func addActivity(ctx context.Context, tx *change.Tx, session string, kind api.AgentActivityKind, text string) error {
	_, err := tx.DB().Exec(ctx, `INSERT INTO agent_activities(workspace_id,project_id,session_id,seq,kind,body,author_id)
		SELECT $1,$2,$3,coalesce(max(seq),0)+1,$4,$5,$6 FROM agent_activities WHERE session_id=$3`,
		tx.Actor.WorkspaceID, tx.ProjectID, session, kind, text, tx.Actor.UserID)
	return err
}
