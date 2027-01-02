package agents

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/httpx"
)

type mergeRetryRepo struct {
	FullName   string
	PullURL    string
	BaseCommit string
}

type mergeRetryPlan struct {
	WorkspaceID string
	ProjectID   string
	IssueID     string
	IssueKey    string
	Title       string
	SessionID   string
	Repos       []mergeRetryRepo
}

func (s *Service) delegateHandler(w http.ResponseWriter, r *http.Request) {
	var in api.DelegateIssueInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	id := strings.ToLower(r.PathValue("id"))
	if in.RetryOf != nil {
		handled, err := s.retryMerge(w, r, id, in)
		if handled {
			if err != nil {
				change.Respond(w, http.StatusOK, nil, err)
			}
			return
		}
	}
	change.WritePrepared(w, r, s.pool, change.Mutation{
		Input: &in, Permission: issueWrite, Status: http.StatusCreated, Resolve: resolveIssue(id),
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) { return s.delegate(ctx, tx, in, id) },
	})
}

// retryMerge handles the one server-owned action that must not hold the project
// lock while talking to GitHub. It returns handled=false for every other action
// so the ordinary transaction path handles it.
func (s *Service) retryMerge(w http.ResponseWriter, r *http.Request, issueID string, in api.DelegateIssueInput) (bool, error) {
	ctx := r.Context()
	retry := strings.ToLower(strings.TrimSpace(in.RetryOf.String()))
	if !change.ValidID(retry) {
		return false, nil
	}
	value, err := change.ReadValue(ctx, s.pool, func(ctx context.Context, tx *change.Tx) (any, error) {
		project, err := resolveIssue(issueID)(ctx, tx)
		if err != nil {
			return nil, err
		}
		tx.ProjectID = project
		if err := tx.Check(ctx, project, issueWrite); err != nil {
			return nil, err
		}
		latest, err := scanSession(tx.DB().QueryRow(ctx, sessionQuery+`AND s.issue_id=$2 AND NOT s.cancelled_before_start ORDER BY s.created_at DESC,s.id DESC LIMIT 1`, tx.ProjectID, issueID))
		if err != nil {
			return nil, err
		}
		if latest.Id != retry {
			return nil, nil
		}
		col, err := loadIssueColumnState(ctx, tx, issueID)
		if err != nil {
			return nil, err
		}
		c, err := loadAutoPickup(ctx, tx)
		if err != nil {
			return nil, err
		}
		paused, err := workspacePaused(ctx, tx)
		if err != nil {
			return nil, err
		}
		action := computeNextAction(nextActionInput{
			session: &latest, columnID: col.columnID, columnCategory: col.category, pickup: c,
			workspacePaused: paused, held: col.held, flagged: col.flagged, available: s.available(),
			maxReviewRounds: c.MaxReviewRounds,
		})
		if action == nil || action.Kind != api.AgentActionRetryMerge {
			return nil, nil
		}
		plan := &mergeRetryPlan{
			WorkspaceID: tx.Actor.WorkspaceID, ProjectID: tx.ProjectID, IssueID: issueID,
			IssueKey: latest.IssueKey, SessionID: latest.Id,
		}
		if err := tx.DB().QueryRow(ctx, `SELECT title FROM issues WHERE project_id=$1 AND id=$2`, tx.ProjectID, issueID).Scan(&plan.Title); err != nil {
			return nil, err
		}
		rows, err := tx.DB().Query(ctx, `SELECT r.full_name,r.pull_url,r.base_commit FROM agent_session_repositories r
			WHERE r.project_id=$1 AND r.session_id=$2 AND r.pull_url IS NOT NULL ORDER BY r.position`, tx.ProjectID, latest.Id)
		if err != nil {
			return nil, err
		}
		plan.Repos, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (mergeRetryRepo, error) {
			var repo mergeRetryRepo
			return repo, row.Scan(&repo.FullName, &repo.PullURL, &repo.BaseCommit)
		})
		if err != nil {
			return nil, err
		}
		return plan, nil
	})
	if err != nil {
		return false, nil
	}
	plan, _ := value.(*mergeRetryPlan)
	if plan == nil {
		return false, nil
	}

	mergeErr := s.mergePlanRepos(ctx, plan)
	if mergeErr != nil {
		actor := auth.Actor(ctx)
		var coded interface{ ErrorCode() string }
		if errors.As(mergeErr, &coded) && coded.ErrorCode() == "head_changed" {
			// Drop the stale approval so the next action becomes Retry review on the new head.
			note := mergeErr.Error()
			_ = change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, plan.WorkspaceID, actor.UserID, plan.ProjectID,
				func(ctx context.Context, tx *change.Tx) (bool, error) {
					tag, err := tx.DB().Exec(ctx, `UPDATE agent_sessions SET state='stopped',outcome=NULL,review_verdict=NULL,
							updated_at=statement_timestamp(),version=version+1
						WHERE project_id=$1 AND id=$2 AND role='review' AND outcome='merge_failed'`,
						tx.ProjectID, plan.SessionID)
					if err != nil || tag.RowsAffected() == 0 {
						return false, err
					}
					return true, addActivity(ctx, tx, plan.SessionID, api.AgentActivityNote, note)
				})
			return true, change.Conflict("head_changed", note)
		}
		// Record the failure as a note without changing the approval or outcome.
		note := "Retry merge failed: " + clipLastError(mergeErr.Error())
		_ = change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, plan.WorkspaceID, actor.UserID, plan.ProjectID,
			func(ctx context.Context, tx *change.Tx) (bool, error) {
				var exists bool
				if err := tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE project_id=$1 AND id=$2)`,
					tx.ProjectID, plan.SessionID).Scan(&exists); err != nil || !exists {
					return false, err
				}
				if err := addActivity(ctx, tx, plan.SessionID, api.AgentActivityNote, note); err != nil {
					return false, err
				}
				_, err := tx.DB().Exec(ctx, `UPDATE agent_sessions SET updated_at=statement_timestamp(),version=version+1
					WHERE project_id=$1 AND id=$2`, tx.ProjectID, plan.SessionID)
				return err == nil, err
			})
		return true, change.Conflict("merge_failed", "Still could not merge the pull request. "+clipLastError(mergeErr.Error()))
	}

	change.WritePrepared(w, r, s.pool, change.Mutation{
		Input: &in, Permission: issueWrite, Status: http.StatusCreated, Resolve: resolveIssue(issueID),
		Apply: func(ctx context.Context, tx *change.Tx) (any, error) {
			return s.completeRetryMerge(ctx, tx, plan, in)
		},
	})
	return true, nil
}

type mergeFailure struct{ message string }

func (e mergeFailure) Error() string { return e.message }

func (s *Service) mergePlanRepos(ctx context.Context, plan *mergeRetryPlan) error {
	if s.merger == nil {
		return mergeFailure{message: "GitHub is not connected."}
	}
	names := make([]string, len(plan.Repos))
	urls := make([]string, len(plan.Repos))
	commits := make([]string, len(plan.Repos))
	for i, repo := range plan.Repos {
		names[i], urls[i], commits[i] = repo.FullName, repo.PullURL, repo.BaseCommit
	}
	return s.merger.MergePullURLs(ctx, plan.WorkspaceID, plan.ProjectID, plan.IssueKey, clip(plan.IssueKey+" "+plan.Title), names, urls, commits)
}

func (s *Service) completeRetryMerge(ctx context.Context, tx *change.Tx, plan *mergeRetryPlan, in api.DelegateIssueInput) (any, error) {
	col, err := loadIssueColumnState(ctx, tx, plan.IssueID)
	if err != nil {
		return nil, err
	}
	if col.category == string(api.Done) {
		return nil, change.Invalid("Done issues cannot be retried. Move the issue out of Done first.")
	}
	latest, err := scanSession(tx.DB().QueryRow(ctx, sessionQuery+`AND s.issue_id=$2 AND NOT s.cancelled_before_start ORDER BY s.created_at DESC,s.id DESC LIMIT 1`, tx.ProjectID, plan.IssueID))
	if err != nil {
		return nil, err
	}
	if latest.Id != plan.SessionID {
		return nil, change.Conflict("stale_session", "Only the latest session on this issue can be retried.")
	}
	if latest.Role != api.AgentSessionRoleReview || latest.Outcome == nil || *latest.Outcome != api.AgentOutcomeMergeFailed ||
		latest.ReviewVerdict == nil || *latest.ReviewVerdict != api.AgentReviewApproved {
		return nil, change.Conflict("stale_session", "The review session changed while the pull request was merging.")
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
	if _, err := tx.DB().Exec(ctx, `UPDATE agent_sessions SET state='done',outcome=NULL,finished_at=statement_timestamp(),
			updated_at=statement_timestamp(),version=version+1
		WHERE project_id=$1 AND id=$2`, tx.ProjectID, plan.SessionID); err != nil {
		return nil, err
	}
	if err := postAgentComment(ctx, tx, plan.IssueID, "Pull request merged on GitHub."); err != nil {
		return nil, err
	}
	c, err := loadAutoPickup(ctx, tx)
	if err != nil {
		return nil, err
	}
	if c.DoneColumnId != nil && c.ReviewColumnId != nil {
		if _, err := moveIssueColumnIfIn(ctx, tx, plan.IssueID, *c.DoneColumnId, *c.ReviewColumnId); err != nil {
			return nil, err
		}
	}
	if err := record(ctx, tx, "agent.merge_retried", plan.IssueKey, "Merged pull request after retry"); err != nil {
		return nil, err
	}
	return s.loadDelegation(ctx, tx, plan.IssueID)
}
