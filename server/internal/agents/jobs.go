package agents

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/change"
	"still/internal/richtext"
	"still/internal/store"
	"still/internal/tokens"
)

const (
	// MaxRunning is how many sessions of one workspace have a machine at the
	// same time. The others wait in the queue.
	MaxRunning = 3
	// LeaseTime is how long a claim holds without Renew. After a crash another
	// worker picks the session up once it has passed.
	LeaseTime = 2 * time.Minute
	// MaxWait is how long a queued session waits until the sandbox service
	// starts a machine for it. Every machine is gone after a day and the daily limits start again,
	// so waiting longer means that something else is wrong.
	MaxWait = 24 * time.Hour
)

var (
	// ErrNoConnection means that the workspace has no sandbox service, or no
	// longer the one that has the session's machine.
	ErrNoConnection = errors.New("no sandbox is connected")
	// ErrNoModelKey means that no key is saved with the session's AI provider.
	ErrNoModelKey = errors.New("the AI provider has no saved key")
	// ErrProviderMoved means that the AI provider has another host by now. Its
	// key belongs there, not to the host that the session was started with.
	ErrProviderMoved = errors.New("the AI provider has another host now")
)

// Source is one repository that an attempt works on.
type Source struct {
	// Repository is GitHub's ID.
	Repository int64
	FullName   string
	// Dir is the folder in the workspace, which DirNames chose.
	Dir          string
	Base, Commit string
	// Notes say what the project uses the repository for.
	Notes string
	// PullURL is empty until this attempt has opened a pull request there.
	PullURL string
	// Branch is the Git head branch name for this repository in this session.
	Branch string
	// Continued reports whether this session continues an earlier session's branch.
	Continued bool
	// StackedOnKey is the issue whose unmerged branch Base is. It is empty if the
	// code starts from the project's base branch.
	StackedOnKey string
	// MultipleUnmergedBlockers describe the branches that this copy lacks, because
	// it could only have started from one of them.
	MultipleUnmergedBlockers []string
}

// LinkedDoc is a page of the project that is linked to the issue.
type LinkedDoc struct{ Title, Text string }

// SiblingIssue is a lightweight summary of another issue in the same project
// so a worker agent can spot unlinked prerequisites before writing code.
type SiblingIssue struct {
	Key, Title, Column, Category string
}

// BlockerContext is an issue that blocks the one of the session.
type BlockerContext struct {
	Key, Title, Column string
	// Done means that the issue is in a done column.
	Done bool
	// ReviewApprovedUnmerged is true when the blocker was approved by a reviewer
	// while the project does not auto-merge PRs on approval, so its PR may still
	// be open and unmerged even though the ticket is in Done.
	ReviewApprovedUnmerged bool
	// Branches are what its latest session published, if that session is done.
	Branches []BlockerBranch
}

// ReviewRepo describes one repository from the latest finished worker session
// that a review session inspects.
type ReviewRepo struct {
	Repository int64
	FullName   string
	Dir        string
	Base       string
	Commit     string
	Notes      string
	Branch     string
	PullURL    string
}

// BlockerBranch is a branch with a pull request. It may be merged by now.
type BlockerBranch struct {
	Repository                int64
	FullName, Branch, PullURL string
}

// PriorBranch is where an earlier session on the same issue left its work.
type PriorBranch struct {
	Branch string
	// PullURL is the open pull request on that branch, if any.
	PullURL string
	// StackedBase is the other issue's branch that it started from, if any.
	StackedBase string
}

// Job is one claimed session. Attempt and Lease identify the claim.
type Job struct {
	SessionID, WorkspaceID, ProjectID, IssueID string
	Attempt                                    int
	Lease                                      int64
	Role                                       api.AgentSessionRole
	ReviewRound                                int
	Cycle                                      int
	// A queued session has no machine yet. MachineID and Started are zero.
	MachineID string
	Started   time.Time
	Failures  int
	LogOffset int64
	// CreateRequested is an open create request, or a lost machine, at the time
	// of the claim. Nil means none.
	CreateRequested *time.Time
	// Sources are empty until the attempt has chosen its code. From then on they
	// stay the same.
	Sources  []Source
	Settings Settings
	// Sandbox is the service that the session uses. The worker sets it.
	Sandbox api.AgentSandboxProvider
	// The ticket as it is now, written by anyone who can edit it.
	IssueKey, Title, Description string
	LinkedDocs                   []LinkedDoc
	Blockers                     []BlockerContext
	ProjectIssues                []SiblingIssue
	MoreProjectIssues            bool
	// BlockerMode is the project's rule for when a blocker counts as resolved.
	BlockerMode api.AutoPickupBlockerMode
	// MergeOnApprove reports whether approving a review should merge open PRs on GitHub.
	MergeOnApprove bool
	// MaxReviewRounds is the project's automatic review round limit.
	MaxReviewRounds int
	// ReviewFeedback carries the latest requested-changes review for worker rework.
	ReviewFeedback string
	// WorkerSummary and ReviewRepos carry the latest worker PR context for review sessions.
	WorkerSummary string
	ReviewRepos   []ReviewRepo
}

// lockClaims makes other claims wait until the transaction ends.
const lockClaims = `SELECT pg_advisory_xact_lock(hashtextextended(current_schema()||'/agent-claim',0))`

func (s *Service) availableAutoAgents(ctx context.Context, tx pgx.Tx) (reviewOK, workerOK []string, err error) {
	reviewOK, workerOK = []string{}, []string{}
	rows, err := tx.Query(ctx, `SELECT DISTINCT p.workspace_id::text,p.project_id::text
		FROM project_agent_auto_pickup p
		JOIN agent_sessions s ON s.project_id=p.project_id
		WHERE p.enabled AND s.state='queued' AND s.origin='auto' AND s.role='worker' AND s.review_round=0`)
	if err != nil {
		return nil, nil, err
	}
	type project struct{ workspace, id string }
	var projects []project
	for rows.Next() {
		var p project
		if err := rows.Scan(&p.workspace, &p.id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()
	for _, p := range projects {
		wrap := change.Wrap(access.Actor{WorkspaceID: p.workspace}, p.id, tx)
		c, err := loadAutoPickup(ctx, wrap)
		if err != nil {
			return nil, nil, err
		}
		if c.EnabledBy == nil {
			continue
		}
		if c.ReviewerAgentId != nil && change.ValidID(*c.ReviewerAgentId) {
			a, err := s.agentAvailability(ctx, wrap, c, *c.ReviewerAgentId)
			if err != nil {
				return nil, nil, err
			}
			if a.state == "" {
				reviewOK = append(reviewOK, p.id)
			}
		}
		if c.AgentId != nil && change.ValidID(*c.AgentId) {
			a, err := s.agentAvailability(ctx, wrap, c, *c.AgentId)
			if err != nil {
				return nil, nil, err
			}
			if a.state == "" {
				workerOK = append(workerOK, p.id)
			}
		}
	}
	return reviewOK, workerOK, nil
}

// Claim takes the next session that needs a worker, or returns nil. A session
// that already has a machine comes first, so a restart carries on before it
// starts anything new.
func (s *Service) Claim(ctx context.Context) (*Job, error) {
	var j Job
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Two workers must not both count a free place. The lock is taken in its
		// own statement so the next one sees what the other worker committed.
		if _, err := tx.Exec(ctx, lockClaims); err != nil {
			return err
		}
		var started *time.Time
		var machine *string
		var plain string
		var body api.RichText
		reviewOK, workerOK, err := s.availableAutoAgents(ctx, tx)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `WITH running AS (
				SELECT workspace_id,count(*) AS total FROM agent_sessions
				WHERE state IN ('working','needs_reply') OR state='queued' AND leased_until>statement_timestamp() GROUP BY workspace_id
			), project_running AS (
				SELECT project_id,count(*) FILTER (WHERE state IN ('working','needs_reply') OR state='queued' AND leased_until>statement_timestamp()) AS total
				FROM agent_sessions
				WHERE state IN ('working','needs_reply') OR state='queued' AND leased_until>statement_timestamp()
				GROUP BY project_id
			), candidate AS (
				SELECT s.id FROM agent_sessions s
				JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
				LEFT JOIN columns ic ON ic.project_id=i.project_id AND ic.id=i.column_id
				LEFT JOIN project_agent_auto_pickup p ON p.project_id=s.project_id
				LEFT JOIN running r ON r.workspace_id=s.workspace_id
				LEFT JOIN project_running pr ON pr.project_id=s.project_id
				WHERE (s.state='working' OR (
					s.state='queued' AND coalesce(r.total,0)<$1
					AND EXISTS (SELECT 1 FROM agent_profiles ap WHERE ap.id=s.agent_id AND NOT ap.paused AND ap.deleted_at IS NULL)
					AND NOT EXISTS (SELECT 1 FROM agent_settings st WHERE st.workspace_id=s.workspace_id AND st.starts_paused_at IS NOT NULL)
					AND (
						s.origin <> 'auto'
						OR (
							p.project_id IS NOT NULL AND p.enabled
							AND (p.paused_at IS NULL OR (p.paused_reason='failures' AND (s.role='review' OR s.review_round>0)))
							AND coalesce(pr.total,0)<p.max_concurrent
							AND i.deleted_at IS NULL AND NOT i.flagged
							AND coalesce(ic.category,'')<>'done'
							AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s.project_id AND h.issue_id=s.issue_id)
							AND (
								s.role='review' OR s.review_round>0
								OR (
									-- Fresh automatic work waits for all finish work in the project,
									-- including reviews/rework queued in machine wait or locked rows.
									NOT EXISTS (
										SELECT 1 FROM agent_sessions fs
										JOIN issues fi ON fi.project_id=fs.project_id AND fi.id=fs.issue_id
										JOIN columns fc ON fc.project_id=fi.project_id AND fc.id=fi.column_id AND fc.category<>'done'
										JOIN agent_profiles fa ON fa.id=fs.agent_id AND NOT fa.paused AND fa.deleted_at IS NULL
										WHERE fs.project_id=p.project_id AND fs.state='queued'
											AND (fs.role='review' OR fs.review_round>0)
											AND ((fs.role='review' AND p.project_id=ANY($3::uuid[])) OR (fs.role='worker' AND fs.review_round>0 AND p.project_id=ANY($4::uuid[])))
											AND fi.deleted_at IS NULL AND NOT fi.flagged
											AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=fs.project_id AND h.issue_id=fs.issue_id)
									)
									AND NOT EXISTS (
										SELECT 1 FROM issues fi
										JOIN columns fc ON fc.project_id=fi.project_id AND fc.id=fi.column_id AND fc.category<>'done'
										LEFT JOIN LATERAL (
											SELECT fs.id,fs.role,fs.state,fs.review_verdict,fs.review_round,fs.cycle,fs.origin,fs.created_at
											FROM agent_sessions fs
											WHERE fs.project_id=fi.project_id AND fs.issue_id=fi.id AND NOT fs.cancelled_before_start
											ORDER BY fs.created_at DESC,fs.id DESC LIMIT 1
										) fl ON true
										WHERE fi.project_id=p.project_id AND fi.deleted_at IS NULL AND fi.type<>'epic' AND NOT fi.flagged
											AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=fi.project_id AND h.issue_id=fi.id)
											AND NOT EXISTS (SELECT 1 FROM agent_sessions fu WHERE fu.project_id=fi.project_id AND fu.issue_id=fi.id AND fu.`+unfinished+`)
											AND (
												(p.review_column_id IS NOT NULL AND fi.column_id=p.review_column_id AND p.reviewer_agent_id IS NOT NULL
													AND p.project_id=ANY($3::uuid[])
													AND (
														(fl.role='worker' AND fl.state='done'
															AND (fl.origin='auto' OR EXISTS (SELECT 1 FROM agent_session_repositories r
																WHERE r.project_id=fi.project_id AND r.session_id=fl.id AND r.pull_url IS NOT NULL))
															AND (coalesce((SELECT count(*) FROM agent_sessions rs WHERE rs.project_id=fi.project_id AND rs.issue_id=fi.id
																AND rs.role='review' AND rs.state='done' AND rs.cycle=coalesce(fl.cycle,1)),0) < p.max_review_rounds
																OR (fi.agent_rearmed_at IS NOT NULL AND fl.created_at < fi.agent_rearmed_at)))
														OR
														(fi.agent_rearmed_at IS NOT NULL AND fl.created_at < fi.agent_rearmed_at
															AND fl.state NOT IN ('queued','working','needs_reply')
															AND NOT (fl.role='worker' AND fl.state='done')
															AND EXISTS (SELECT 1 FROM agent_session_repositories r
																JOIN agent_sessions ws ON ws.project_id=r.project_id AND ws.id=r.session_id
																WHERE ws.project_id=fi.project_id AND ws.issue_id=fi.id AND ws.role='worker' AND ws.state='done'
																	AND r.pull_url IS NOT NULL))
													)
												)
												OR
												(p.in_progress_column_id IS NOT NULL AND fi.column_id=p.in_progress_column_id AND p.agent_id IS NOT NULL
													AND p.project_id=ANY($4::uuid[])
													AND fl.role='review' AND fl.state='done' AND fl.review_verdict='changes_requested' AND fl.origin='auto'
													AND fl.review_round < p.max_review_rounds)
											)
									)
									AND (
										SELECT count(*) FROM (
											SELECT s2.issue_id FROM agent_sessions s2
											JOIN issues i2 ON i2.project_id=s2.project_id AND i2.id=s2.issue_id
											JOIN columns ic2 ON ic2.project_id=i2.project_id AND ic2.id=i2.column_id
											WHERE s2.project_id=p.project_id AND s2.`+unfinished+`
												AND s2.issue_id<>s.issue_id
												AND i2.deleted_at IS NULL
												AND NOT (s2.state='queued' AND ic2.category='done')
												AND NOT (s2.state='queued' AND s2.origin='auto' AND s2.role='worker' AND s2.review_round=0 AND s2.started_at IS NULL)
												AND NOT i2.flagged
												AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s2.project_id AND h.issue_id=s2.issue_id)
												AND EXISTS (SELECT 1 FROM agent_profiles ap WHERE ap.id=s2.agent_id AND NOT ap.paused AND ap.deleted_at IS NULL)
											UNION
											SELECT fi.id FROM issues fi
											JOIN columns fc ON fc.project_id=fi.project_id AND fc.id=fi.column_id AND fc.category<>'done'
											LEFT JOIN LATERAL (
												SELECT fs.id,fs.role,fs.state,fs.review_verdict,fs.review_round,fs.cycle,fs.origin,fs.created_at
												FROM agent_sessions fs
												WHERE fs.project_id=fi.project_id AND fs.issue_id=fi.id AND NOT fs.cancelled_before_start
												ORDER BY fs.created_at DESC,fs.id DESC LIMIT 1
											) fl ON true
											WHERE fi.project_id=p.project_id AND fi.deleted_at IS NULL AND fi.type<>'epic' AND NOT fi.flagged
												AND fi.id<>s.issue_id
												AND NOT EXISTS (SELECT 1 FROM agent_issue_holds h WHERE h.project_id=fi.project_id AND h.issue_id=fi.id)
												AND NOT EXISTS (SELECT 1 FROM agent_sessions fu WHERE fu.project_id=fi.project_id AND fu.issue_id=fi.id AND fu.`+unfinished+`)
												AND (
													(p.review_column_id IS NOT NULL AND fi.column_id=p.review_column_id AND p.reviewer_agent_id IS NOT NULL
														AND p.project_id=ANY($3::uuid[])
														AND (
															(fl.role='worker' AND fl.state='done'
																AND (fl.origin='auto' OR EXISTS (SELECT 1 FROM agent_session_repositories r
																	WHERE r.project_id=fi.project_id AND r.session_id=fl.id AND r.pull_url IS NOT NULL))
																AND (coalesce((SELECT count(*) FROM agent_sessions rs WHERE rs.project_id=fi.project_id AND rs.issue_id=fi.id
																	AND rs.role='review' AND rs.state='done' AND rs.cycle=coalesce(fl.cycle,1)),0) < p.max_review_rounds
																	OR (fi.agent_rearmed_at IS NOT NULL AND fl.created_at < fi.agent_rearmed_at)))
															OR
															(fi.agent_rearmed_at IS NOT NULL AND fl.created_at < fi.agent_rearmed_at
																AND fl.state NOT IN ('queued','working','needs_reply')
																AND NOT (fl.role='worker' AND fl.state='done')
																AND EXISTS (SELECT 1 FROM agent_session_repositories r
																	JOIN agent_sessions ws ON ws.project_id=r.project_id AND ws.id=r.session_id
																	WHERE ws.project_id=fi.project_id AND ws.issue_id=fi.id AND ws.role='worker' AND ws.state='done'
																		AND r.pull_url IS NOT NULL))
														)
													)
													OR
													(p.in_progress_column_id IS NOT NULL AND fi.column_id=p.in_progress_column_id AND p.agent_id IS NOT NULL
														AND p.project_id=ANY($4::uuid[])
														AND fl.role='review' AND fl.state='done' AND fl.review_verdict='changes_requested' AND fl.origin='auto'
														AND fl.review_round < p.max_review_rounds)
												)
										) inflight
									) < p.max_concurrent
									AND (p.daily_budget_cents IS NULL OR (
										(SELECT
											COALESCE(SUM(bs.cost_cents) FILTER (WHERE COALESCE(bs.started_at,bs.created_at) >= date_trunc('day', statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0)::bigint
											+ COALESCE(SUM(GREATEST(0, COALESCE((bs.settings->>'maxCostCents')::int,0) - bs.cost_cents)) FILTER (
												WHERE bs.state IN ('working','needs_reply')
													OR (bs.state='queued' AND NOT (bs.role='worker' AND bs.review_round=0 AND bs.started_at IS NULL))
											),0)::bigint
											FROM agent_sessions bs WHERE bs.project_id=p.project_id AND bs.id<>s.id)
										+ COALESCE((s.settings->>'maxCostCents')::int,0)
									) <= p.daily_budget_cents)
								)
							)
						)
					)
				))
				AND s.due_at<=statement_timestamp() AND (s.leased_until IS NULL OR s.leased_until<=statement_timestamp())
				ORDER BY s.state='queued',coalesce(pr.total,0),CASE WHEN s.role='review' THEN 0 WHEN s.review_round>0 THEN 1 ELSE 2 END,s.created_at,s.id LIMIT 1 FOR UPDATE OF s SKIP LOCKED
			), claimed AS (
				UPDATE agent_sessions s SET leases=s.leases+1,leased_until=statement_timestamp()+$2
				FROM candidate c WHERE s.id=c.id RETURNING s.*
			)
			SELECT s.id,s.workspace_id,s.project_id,s.issue_id,s.attempt,s.leases,s.role,s.review_round,s.cycle,s.machine_id,s.attempt_started_at,s.failures,s.log_offset,
				s.create_requested_at,s.settings,p.key||'-'||i.number,i.title,i.description,i.body
			FROM claimed s JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id JOIN projects p ON p.id=s.project_id`,
			MaxRunning, LeaseTime, reviewOK, workerOK).
			Scan(&j.SessionID, &j.WorkspaceID, &j.ProjectID, &j.IssueID, &j.Attempt, &j.Lease, &j.Role, &j.ReviewRound, &j.Cycle, &machine, &started, &j.Failures, &j.LogOffset,
				&j.CreateRequested, &j.Settings, &j.IssueKey, &j.Title, &plain, &body)
		if err != nil {
			return err
		}
		if machine != nil {
			j.MachineID = *machine
		}
		if started != nil {
			j.Started = *started
		}
		repoRows, err := store.New(tx).ListAgentSessionRepositories(ctx, store.ListAgentSessionRepositoriesParams{
			ProjectID: j.ProjectID,
			SessionID: j.SessionID,
		})
		if err != nil {
			return err
		}
		j.Sources = make([]Source, len(repoRows))
		for i, r := range repoRows {
			j.Sources[i] = Source{
				Repository: r.RepositoryID,
				FullName:   r.FullName,
				Dir:        r.DirName,
				Base:       r.BaseBranch,
				Commit:     r.BaseCommit,
				Notes:      r.Notes,
				PullURL:    r.PullUrl,
				Branch:     r.Branch,
			}
		}
		// Markdown keeps code blocks and links, which the plain text loses.
		if j.Description, err = richtext.ToMarkdown(body); err != nil {
			j.Description = plain
		}
		return loadContext(ctx, tx, &j)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

const (
	// Together they leave most of the agent's context for its work.
	linkedDocs         = 5
	linkedDocRunes     = 20000
	linkedDocsRunes    = 40000
	projectIssuesLimit = 60
)

// loadContext adds the pages and blockers of the issue as they are now.
func loadContext(ctx context.Context, tx pgx.Tx, j *Job) error {
	q := store.New(tx)
	docs, err := q.ListIssueLinkedDocs(ctx, store.ListIssueLinkedDocsParams{ProjectID: j.ProjectID, IssueID: j.IssueID, MaxDocs: linkedDocs})
	if err != nil {
		return err
	}
	left := linkedDocsRunes
	for _, d := range docs {
		var body api.RichText
		text := d.PlainText
		if json.Unmarshal(d.Body, &body) == nil {
			if markdown, err := richtext.ToMarkdown(body); err == nil {
				text = markdown
			}
		}
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		if runes := []rune(text); len(runes) > min(left, linkedDocRunes) {
			text = string(runes[:min(left, linkedDocRunes)]) + "\n\n[The rest of this page was left out because of its length.]"
		}
		left = max(left-utf8.RuneCountInString(text), 0)
		j.LinkedDocs = append(j.LinkedDocs, LinkedDoc{Title: d.Title, Text: text})
	}

	err = tx.QueryRow(ctx, `SELECT coalesce((SELECT blocker_mode FROM project_agent_auto_pickup WHERE project_id=$1),'done_column'),
		coalesce((SELECT enabled AND merge_on_approve FROM project_agent_auto_pickup WHERE project_id=$1),false),
		coalesce((SELECT max_review_rounds FROM project_agent_auto_pickup WHERE project_id=$1),3)`, j.ProjectID).
		Scan(&j.BlockerMode, &j.MergeOnApprove, &j.MaxReviewRounds)
	if err != nil {
		return err
	}
	if j.Role == api.AgentSessionRoleReview {
		repos, err := q.LatestWorkerSessionRepos(ctx, store.LatestWorkerSessionReposParams{ProjectID: j.ProjectID, IssueID: j.IssueID})
		if err != nil {
			return err
		}
		for _, r := range repos {
			if j.WorkerSummary == "" && r.WorkerSummary != "" {
				j.WorkerSummary = r.WorkerSummary
			}
			j.ReviewRepos = append(j.ReviewRepos, ReviewRepo{
				Repository: r.RepositoryID,
				FullName:   r.FullName,
				Dir:        r.DirName,
				Base:       r.BaseBranch,
				Commit:     r.BaseCommit,
				Notes:      r.Notes,
				Branch:     r.Branch,
				PullURL:    r.PullUrl,
			})
		}
	} else {
		feedback, err := q.LatestReviewFeedback(ctx, store.LatestReviewFeedbackParams{ProjectID: j.ProjectID, IssueID: j.IssueID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && feedback.ReviewVerdict == string(api.AgentReviewChangesRequested) && strings.TrimSpace(feedback.Feedback) != "" {
			j.ReviewFeedback = strings.TrimSpace(feedback.Feedback)
		}
		rows, err := tx.Query(ctx, `WITH cur AS (
				SELECT number, parent_id FROM issues WHERE project_id=$1 AND id=$2
			), matched AS (
				SELECT (p.key||'-'||i.number)::text AS issue_key, i.number, i.title, c.name AS column_name, c.category,
					count(*) OVER() AS total,
					row_number() OVER (ORDER BY
						(cur.parent_id IS NOT NULL AND i.parent_id=cur.parent_id) DESC,
						(i.number < cur.number AND c.category <> 'done') DESC,
						abs(i.number - cur.number) ASC,
						i.number ASC) AS rn
				FROM issues i
				JOIN projects p ON p.id=i.project_id
				JOIN columns c ON c.project_id=i.project_id AND c.id=i.column_id
				CROSS JOIN cur
				WHERE i.project_id=$1 AND i.id<>$2 AND i.deleted_at IS NULL AND i.type<>'epic'
			), ranked AS (
				SELECT issue_key, number, title, column_name, category, total
				FROM matched ORDER BY rn LIMIT $3
			)
			SELECT issue_key, title, column_name, category, total FROM ranked ORDER BY number ASC`,
			j.ProjectID, j.IssueID, projectIssuesLimit)
		if err != nil {
			return err
		}
		type siblingRow struct {
			SiblingIssue
			total int
		}
		rowsOut, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (siblingRow, error) {
			var s siblingRow
			return s, row.Scan(&s.Key, &s.Title, &s.Column, &s.Category, &s.total)
		})
		if err != nil {
			return err
		}
		siblings := make([]SiblingIssue, len(rowsOut))
		for i, r := range rowsOut {
			siblings[i] = r.SiblingIssue
			if r.total > projectIssuesLimit {
				j.MoreProjectIssues = true
			}
		}
		j.ProjectIssues = siblings
	}
	blockers, err := q.ListIssueBlockers(ctx, store.ListIssueBlockersParams{ProjectID: j.ProjectID, IssueID: j.IssueID})
	if err != nil {
		return err
	}
	branches, err := q.ListBlockerSessionBranches(ctx, store.ListBlockerSessionBranchesParams{ProjectID: j.ProjectID, IssueID: j.IssueID})
	if err != nil {
		return err
	}
	// A blocked worker recorded prerequisite tickets in blocked_on. When the
	// project stacks on session_done blockers, include those branches too.
	if j.BlockerMode == api.AutoPickupBlockerSessionDone && j.Role != api.AgentSessionRoleReview {
		var blockedOn []string
		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT array_agg(x::text) FROM unnest(s.blocked_on) x),'{}')
			FROM agent_sessions s
			WHERE s.project_id=$1 AND s.issue_id=$2 AND s.id<>$3 AND NOT s.cancelled_before_start
			ORDER BY s.created_at DESC,s.id DESC LIMIT 1`, j.ProjectID, j.IssueID, j.SessionID).Scan(&blockedOn)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if len(blockedOn) > 0 {
			seen := map[string]bool{}
			for _, b := range blockers {
				seen[b.ID] = true
			}
			statuses, err := loadIssueStatusRows(ctx, tx, j.ProjectID, blockedOn)
			if err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT b.id, r.repository_id, r.full_name, r.branch::text, r.pull_url::text
				FROM issues b
				JOIN LATERAL (
					SELECT s.id, s.state FROM agent_sessions s
					WHERE s.project_id=b.project_id AND s.issue_id=b.id AND s.role='worker' AND NOT s.cancelled_before_start
					ORDER BY s.created_at DESC, s.id DESC LIMIT 1
				) latest ON latest.state='done'
				JOIN agent_session_repositories r ON r.project_id=b.project_id AND r.session_id=latest.id
				WHERE b.project_id=$1 AND b.id=ANY($2::uuid[])
					AND r.branch IS NOT NULL AND r.pull_url IS NOT NULL
				ORDER BY b.number, b.id, r.position`, j.ProjectID, blockedOn)
			if err != nil {
				return err
			}
			type branchRow struct {
				IssueID, FullName, Branch, PullURL string
				RepositoryID                       int64
			}
			branchRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (branchRow, error) {
				var b branchRow
				return b, row.Scan(&b.IssueID, &b.RepositoryID, &b.FullName, &b.Branch, &b.PullURL)
			})
			if err != nil {
				return err
			}
			for _, id := range blockedOn {
				if seen[id] {
					continue
				}
				b, ok := statuses[id]
				if !ok {
					continue
				}
				seen[id] = true
				blocker := BlockerContext{
					Key:                    b.IssueKey,
					Title:                  b.Title,
					Column:                 b.ColumnName,
					Done:                   b.Category == "done",
					ReviewApprovedUnmerged: b.ReviewApproved && !j.MergeOnApprove,
				}
				for _, r := range branchRows {
					if r.IssueID == b.ID {
						blocker.Branches = append(blocker.Branches, BlockerBranch{Repository: r.RepositoryID, FullName: r.FullName, Branch: r.Branch, PullURL: r.PullURL})
					}
				}
				j.Blockers = append(j.Blockers, blocker)
			}
		}
	}
	for _, b := range blockers {
		blocker := BlockerContext{
			Key:                    b.IssueKey,
			Title:                  b.Title,
			Column:                 b.ColumnName,
			Done:                   b.Category == "done",
			ReviewApprovedUnmerged: b.ReviewApproved && !j.MergeOnApprove,
		}
		for _, r := range branches {
			if r.IssueID == b.ID {
				blocker.Branches = append(blocker.Branches, BlockerBranch{Repository: r.RepositoryID, FullName: r.FullName, Branch: r.Branch, PullURL: r.PullUrl})
			}
		}
		j.Blockers = append(j.Blockers, blocker)
	}
	return nil
}

func (s *Service) updateJob(ctx context.Context, j *Job, set string, args ...any) error {
	tag, err := s.pool.Exec(ctx, `UPDATE agent_sessions SET `+set+` WHERE id=$1 AND attempt=$2 AND leases=$3 AND `+unfinished,
		append([]any{j.SessionID, j.Attempt, j.Lease}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotActive
	}
	return err
}

// Renew keeps the claim. It returns ErrNotActive once a person stopped the
// session or another worker took over: the caller must stop at once.
func (s *Service) Renew(ctx context.Context, j *Job) error {
	return s.updateJob(ctx, j, `leased_until=statement_timestamp()+$4`, LeaseTime)
}

// MayMerge checks live whether an approved review session may still merge its
// pull requests. It returns a reason when the session is active but auto-merge
// no longer applies, and ErrNotActive when the session no longer accepts work.
func (s *Service) MayMerge(ctx context.Context, j *Job) (bool, string, error) {
	var enabled, mergeOnApprove, live, notPaused, workspaceOpen, notHeld bool
	var columnID, reviewColumnID string
	var origin api.AgentSessionOrigin
	err := s.pool.QueryRow(ctx, `SELECT coalesce(p.enabled,false),coalesce(p.merge_on_approve,false),
			i.deleted_at IS NULL AND NOT i.flagged,i.column_id::text,coalesce(p.review_column_id::text,''),
			p.paused_at IS NULL OR (p.paused_reason='failures' AND p.paused_by IS NULL),
			NOT EXISTS(SELECT 1 FROM agent_settings st WHERE st.workspace_id=s.workspace_id AND st.starts_paused_at IS NOT NULL),
			NOT EXISTS(SELECT 1 FROM agent_issue_holds h WHERE h.project_id=s.project_id AND h.issue_id=s.issue_id),
			s.origin
		FROM agent_sessions s
		JOIN issues i ON i.project_id=s.project_id AND i.id=s.issue_id
		LEFT JOIN project_agent_auto_pickup p ON p.project_id=s.project_id
		WHERE s.id=$1 AND s.attempt=$2 AND s.leases=$3 AND s.state='working' AND s.role='review'`,
		j.SessionID, j.Attempt, j.Lease).Scan(&enabled, &mergeOnApprove, &live, &columnID, &reviewColumnID,
		&notPaused, &workspaceOpen, &notHeld, &origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", ErrNotActive
	}
	if err != nil {
		return false, "", err
	}
	switch {
	case !enabled:
		return false, "auto-pickup is off", nil
	case !mergeOnApprove:
		return false, "auto-merge on approve is off", nil
	case origin != api.AgentSessionOriginAuto:
		return false, "the session is not automatic", nil
	case !notPaused:
		return false, "auto-pickup is paused", nil
	case !workspaceOpen:
		return false, "agents are paused for the workspace", nil
	case !notHeld:
		return false, "the issue is on hold", nil
	case !live:
		return false, "the issue was deleted or flagged", nil
	case reviewColumnID != "" && columnID != reviewColumnID:
		return false, "the issue was moved out of the review column", nil
	}
	return true, "", nil
}

// Healthy forgets earlier errors once the machine answers again.
func (s *Service) Healthy(ctx context.Context, j *Job) error {
	return s.updateJob(ctx, j, `failures=0`)
}

// Release gives the session back. It is due again after wait.
func (s *Service) Release(ctx context.Context, j *Job, wait time.Duration, failed bool) error {
	return s.updateJob(ctx, j, `leased_until=NULL,due_at=statement_timestamp()+$4,failures=failures+CASE WHEN $5 THEN 1 ELSE 0 END`, wait, failed)
}

// Wait gives the session back because the sandbox service cannot start its machine for now,
// or wake it. The people on the issue see that once. A queued session fails after
// MaxWait. A working one has its time limit, which the caller watches.
func (s *Service) Wait(ctx context.Context, j *Job, wait time.Duration) error {
	sandbox, _ := SandboxFor(j.Sandbox)
	limits := "Check in " + sandbox.Label + " how many machines exist and how many your plan may have and start"
	if !sandbox.billed {
		limits = "Check which machines run on the " + sandbox.Label + " server and how much room it has"
	}
	return s.asAgent(ctx, j.SessionID, func(ctx context.Context, tx *change.Tx) (bool, error) {
		var first, over, paused bool
		// The service answered, so earlier errors are over.
		err := tx.DB().QueryRow(ctx, `UPDATE agent_sessions SET leased_until=NULL,due_at=statement_timestamp()+$5,failures=0,
				waiting_since=coalesce(waiting_since,statement_timestamp())
			WHERE project_id=$1 AND id=$2 AND attempt=$3 AND leases=$4 AND state IN ('queued','working')
			RETURNING waiting_since=statement_timestamp(),state='queued' AND waiting_since<=statement_timestamp()-$6::interval,state='working'`,
			tx.ProjectID, j.SessionID, j.Attempt, j.Lease, wait, MaxWait).Scan(&first, &over, &paused)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return false, ErrNotActive
		case err != nil:
			return false, err
		case over:
			return true, s.report(ctx, tx, j.SessionID, j.Attempt, Report{Step: StepError, Lease: j.Lease,
				Text: sandbox.Label + " could not start a machine for 24 hours, so the agent never started. " + limits + ", then delegate the issue again."})
		case first && paused:
			return true, addActivity(ctx, tx, j.SessionID, api.AgentActivityNote, sandbox.Label+" paused the machine and cannot wake it yet, because of its limits or free capacity. The agent continues as soon as it can.")
		case first:
			return true, addActivity(ctx, tx, j.SessionID, api.AgentActivityNote, sandbox.Label+" cannot start another machine yet, because of its limits or free capacity. The agent starts as soon as it can.")
		}
		return false, nil
	})
}

// SetSources records the code before a machine receives it. It replaces what an
// earlier attempt worked on.
func (s *Service) SetSources(ctx context.Context, j *Job, sources []Source) error {
	if len(sources) == 0 {
		return errors.New("a session needs a repository")
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		first := sources[0]
		tag, err := tx.Exec(ctx, `UPDATE agent_sessions SET repository_id=$4,base_branch=$5,base_commit=$6,pull_url=coalesce(pull_url,nullif($7,''))
			WHERE id=$1 AND attempt=$2 AND leases=$3 AND `+unfinished, j.SessionID, j.Attempt, j.Lease, first.Repository, first.Base, first.Commit, first.PullURL)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotActive
		}
		if _, err := tx.Exec(ctx, `DELETE FROM agent_session_repositories WHERE project_id=$1 AND session_id=$2`, j.ProjectID, j.SessionID); err != nil {
			return err
		}
		for i, source := range sources {
			if _, err := tx.Exec(ctx, `INSERT INTO agent_session_repositories(project_id,session_id,position,repository_id,full_name,dir_name,base_branch,base_commit,notes,branch,pull_url)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,''),nullif($11,''))`, j.ProjectID, j.SessionID, i, source.Repository, source.FullName, source.Dir,
				source.Base, source.Commit, source.Notes, source.Branch, source.PullURL); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		j.Sources = sources
	}
	return err
}

// PriorBranches returns the latest branch used by a prior session on this
// issue for each repository ID.
func (s *Service) PriorBranches(ctx context.Context, projectID, issueID, excludeSessionID string) (map[int64]PriorBranch, error) {
	rows, err := store.New(s.pool).LatestIssueSessionBranches(ctx, store.LatestIssueSessionBranchesParams{
		ProjectID: projectID,
		IssueID:   issueID,
		ID:        excludeSessionID,
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int64]PriorBranch, len(rows))
	for _, r := range rows {
		out[r.RepositoryID] = PriorBranch{Branch: r.Branch, PullURL: r.PullUrl, StackedBase: r.StackedBase}
	}
	return out, nil
}

// MintSessionToken issues a short-lived, issue-scoped MCP bearer token for an
// active agent session.
func (s *Service) MintSessionToken(ctx context.Context, sessionID string, ttl time.Duration) (string, error) {
	return tokens.MintAgentSession(ctx, s.pool, sessionID, ttl)
}

// RevokeSessionTokens revokes all MCP session tokens belonging to sessionID.
func (s *Service) RevokeSessionTokens(ctx context.Context, sessionID string) error {
	return tokens.RevokeAgentSession(ctx, s.pool, sessionID)
}

// SweepSessionTokens cleans up long-expired or long-revoked agent session tokens.
func (s *Service) SweepSessionTokens(ctx context.Context) error {
	return tokens.SweepExpiredAgentSessions(ctx, s.pool)
}

// PullOpened records a pull request at once, so that it stays known whatever
// happens to the rest of the session. That includes a person who stops the
// session in this moment: the link is saved, and the answer is ErrNotActive.
func (s *Service) PullOpened(ctx context.Context, j *Job, source *Source, link string) error {
	if !validPull(link) {
		return errors.New("invalid pull request link")
	}
	var active bool
	err := s.pool.QueryRow(ctx, `WITH session AS (
			UPDATE agent_sessions SET pull_url=coalesce(pull_url,$4),updated_at=statement_timestamp()
			WHERE id=$1 AND attempt=$2 AND leases=$3 RETURNING project_id,id,finished_at
		) UPDATE agent_session_repositories r SET pull_url=$4 FROM session s
		WHERE r.project_id=s.project_id AND r.session_id=s.id AND r.repository_id=$5 RETURNING s.finished_at IS NULL`,
		j.SessionID, j.Attempt, j.Lease, link, source.Repository).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotActive
	}
	if err != nil {
		return err
	}
	source.PullURL = link
	if !active {
		return ErrNotActive
	}
	return nil
}

// CreateRequested records that the sandbox service is about to be asked for a
// machine. From then on the saved connection is needed until the machine's ID is saved or it is clear
// that there is none. It returns the time of an earlier request that is still
// open, for CreateRefused.
func (s *Service) CreateRequested(ctx context.Context, j *Job) (*time.Time, error) {
	var earlier *time.Time
	err := s.pool.QueryRow(ctx, `WITH before AS (
			SELECT id,create_requested_at FROM agent_sessions
			WHERE id=$1 AND attempt=$2 AND leases=$3 AND state='queued' AND leased_until>statement_timestamp() FOR UPDATE
		) UPDATE agent_sessions s SET create_requested_at=statement_timestamp(),sandbox_provider=coalesce(nullif($4,''),s.sandbox_provider) FROM before WHERE s.id=before.id
		RETURNING before.create_requested_at`, j.SessionID, j.Attempt, j.Lease, j.Sandbox).Scan(&earlier)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotActive
	}
	return earlier, err
}

// CreateRefused takes the last CreateRequested back: there is no
// machine.
// An earlier open request stays on record. A stopped session accepts this, too.
func (s *Service) CreateRefused(ctx context.Context, j *Job, earlier *time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE agent_sessions SET create_requested_at=$4 WHERE id=$1 AND attempt=$2 AND leases=$3`,
		j.SessionID, j.Attempt, j.Lease, earlier)
	return err
}

// Listing is what a look at the machines of a sandbox service came to.
type Listing struct {
	// Session limits it to one session. Empty means the whole workspace.
	Session string
	// Age is the time since the list was requested.
	Age time.Duration
	// Deleted machines are gone now. Left names the sessions that still have one.
	Deleted []Found
	Left    []string
}

// Listed closes the create requests that a look at the service settled: their
// machine was found and deleted, or the list was made after createTime and has
// no machine of that session.
func (s *Service) Listed(ctx context.Context, workspace string, l Listing) error {
	var deleted []string
	var attempts []int
	for _, f := range l.Deleted {
		deleted, attempts = append(deleted, f.SessionID), append(attempts, f.Attempt)
	}
	_, err := s.pool.Exec(ctx, `UPDATE agent_sessions s SET create_requested_at=NULL
		WHERE s.workspace_id=$1 AND s.create_requested_at IS NOT NULL AND ($2='' OR s.id::text=$2)
		AND NOT s.id::text=ANY(coalesce($3::text[],'{}')) AND (
			s.create_requested_at<=statement_timestamp()-$4::interval
			OR EXISTS(SELECT FROM unnest($5::text[],$6::int[]) AS d(session,attempt) WHERE d.session=s.id::text AND d.attempt=s.attempt))`,
		workspace, l.Session, l.Left, createTime+l.Age, deleted, attempts)
	return err
}

// Connection returns the sandbox service for a session. A machine in another
// one is out of reach, so that counts as no connection.
func (s *Service) Connection(ctx context.Context, session string) (Connection, error) {
	var c Connection
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT c.workspace_id,c.provider,c.config,c.credentials_ciphertext FROM agent_sessions s
		JOIN agent_settings c ON c.workspace_id=s.workspace_id AND c.provider IS NOT NULL
			AND (s.machine_id IS NULL OR coalesce(s.sandbox_provider,c.provider)=c.provider) WHERE s.id=$1`, session).
		Scan(&c.WorkspaceID, &c.Provider, &c.Config, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNoConnection
	}
	if err != nil {
		return c, err
	}
	c.Key, err = openCredentials(c.WorkspaceID, sealed)
	return c, err
}

// Connections lists the workspaces whose sandbox service Still can use.
func (s *Service) Connections(ctx context.Context) ([]Connection, error) {
	rows, err := s.pool.Query(ctx, `SELECT workspace_id,provider,config,credentials_ciphertext FROM agent_settings WHERE provider IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	var out []Connection
	for rows.Next() {
		var c Connection
		var sealed []byte
		if err := rows.Scan(&c.WorkspaceID, &c.Provider, &c.Config, &sealed); err != nil {
			rows.Close()
			return nil, err
		}
		if c.Key, err = openCredentials(c.WorkspaceID, sealed); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// ModelKey decrypts the key saved with the session's AI provider. It must never
// become part of Settings, a log or anything else that is stored.
func (s *Service) ModelKey(ctx context.Context, j *Job) (string, error) {
	var base string
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT base_url,api_key_ciphertext FROM agent_providers WHERE workspace_id=$1 AND id=$2`,
		j.WorkspaceID, j.Settings.Provider).Scan(&base, &sealed)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && len(sealed) == 0:
		return "", ErrNoModelKey
	case err != nil:
		return "", err
	case j.Settings.Endpoint == nil || (Endpoint{BaseURL: base}).Host() != j.Settings.Endpoint.Host():
		return "", ErrProviderMoved
	}
	return open(j.WorkspaceID, providerKeyUse(j.Settings.Provider), sealed)
}

// Found is a machine seen in a sandbox service with the labels Still gave it.
type Found struct {
	Machine
	Attempt int
}

// Forgotten picks the machines no session needs any more: the session
// finished, moved on to another attempt, or runs on a different machine.
// Machines of sessions this database does not know are left alone, because
// another Still may share the account or server. They delete themselves.
func (s *Service) Forgotten(ctx context.Context, workspace string, found []Found) ([]Found, error) {
	var sessions, machines []string
	var attempts []int
	for _, f := range found {
		if change.ValidID(f.SessionID) && f.MachineID != "" {
			sessions, machines, attempts = append(sessions, f.SessionID), append(machines, f.MachineID), append(attempts, f.Attempt)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT f.session,f.machine,f.attempt FROM unnest($2::text[],$3::text[],$4::int[]) AS f(session,machine,attempt)
		JOIN agent_sessions s ON s.workspace_id=$1 AND s.id=f.session::uuid
		WHERE s.finished_at IS NOT NULL OR s.attempt>f.attempt OR s.attempt=f.attempt AND s.machine_id<>f.machine`,
		workspace, sessions, machines, attempts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Found])
}

// InstaBox gives the machine each key under its own name, as an environment
// variable, so only such names can exist there.
var variablePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Problem explains why these settings cannot run in this sandbox, or is empty.
func (s Settings) Problem(sandbox Sandbox) string {
	switch {
	case s.Tool != api.AgentToolClaudeCode && s.Tool != api.AgentToolPi:
		return "Still can only run Claude Code and Pi for now. Choose one of them for this agent."
	case s.providerProblem() != "":
		return s.providerProblem()
	case !sandbox.OrgSecrets:
	case s.KeyName == "":
		return "This agent has no InstaBox key name. Save the AI provider's key in InstaBox, and enter its name in the agent's settings."
	case !variablePattern.MatchString(s.KeyName):
		return "InstaBox key names use only letters, digits and underscores, and do not start with a digit. Save the key as CALVIN_KEY, for example, and use that name here."
	}
	return ""
}

// savedKeyProblem is for sandboxes that get the AI key from Still.
func savedKeyProblem(ctx context.Context, tx *change.Tx, p api.AgentProfile, sandbox Sandbox) (string, error) {
	list, err := loadProviders(ctx, tx, p.Provider)
	if err != nil || len(list) == 0 || list[0].HasApiKey {
		return "", err
	}
	return "Save an API key with the AI provider " + list[0].Name + " first. " + sandbox.Label + " gets it from there.", nil
}

// sandboxTest checks what Still knows without starting a machine, which may cost
// money. problem is what the service answered to asked, if it was asked.
func sandboxTest(ctx context.Context, tx *change.Tx, p api.AgentProfile, asked Connection, problem string) (api.AgentTestResult, error) {
	no := func(message string) (api.AgentTestResult, error) { return api.AgentTestResult{Message: message}, nil }
	var none api.AgentTestResult
	endpoint, err := loadEndpoint(ctx, tx, p.Provider, p.Model)
	if err != nil {
		return none, err
	}
	saved, unreadable := loadConnection(ctx, tx)
	if unreadable != nil && !errors.Is(unreadable, ErrNoConnection) && !errors.Is(unreadable, ErrKeyUnavailable) {
		return none, unreadable
	}
	sandbox, _ := SandboxFor(saved.Provider)
	settings := Settings{Tool: p.Tool, Provider: p.Provider, Model: p.Model, KeyName: p.KeyName, Endpoint: endpoint}
	if problem := settings.Problem(sandbox); problem != "" {
		return no(problem)
	}
	switch {
	case errors.Is(unreadable, ErrNoConnection):
		return no("No sandbox is connected. Connect InstaBox or OpenSandbox first.")
	case unreadable != nil:
		return no("Still cannot read the saved " + sandbox.Label + " key. Save it again.")
	case !sandbox.OrgSecrets && saved != asked:
		return no("The sandbox connection has just changed. Test again.")
	case problem != "":
		return no(problem)
	}
	if !sandbox.OrgSecrets {
		if problem, err := savedKeyProblem(ctx, tx, p, sandbox); err != nil || problem != "" {
			return api.AgentTestResult{Message: problem}, err
		}
	}
	var kept int
	if err := tx.DB().QueryRow(ctx, `SELECT count(*) FROM agent_sessions s WHERE s.workspace_id=$1 AND `+heldMachine+` AND s.finished_at IS NOT NULL AND s.failures>=$3
		AND coalesce(s.sandbox_provider,$4)=$4`, tx.Actor.WorkspaceID, machineGone, manyTries, saved.Provider).Scan(&kept); err != nil {
		return none, err
	}
	switch {
	case kept > 0 && saved.Provider == api.SandboxInstaBox:
		return no("Still cannot delete machines of finished sessions in InstaBox. Save an API key with the scopes machines:read, machines:write and machines:delete.")
	case kept > 0:
		return no("Still cannot delete machines of finished sessions in " + sandbox.Label + ". Check the server.")
	}
	var connected, linked bool
	err = tx.DB().QueryRow(ctx, `SELECT EXISTS(SELECT FROM github_connections WHERE workspace_id=$1 AND app_id IS NOT NULL),
		EXISTS(SELECT FROM github_project_repositories pr
			JOIN github_repositories r ON r.workspace_id=pr.workspace_id AND r.id=pr.repository_id
			JOIN project_access x ON x.project_id=pr.project_id AND x.user_id=$2
			WHERE pr.workspace_id=$1 AND r.available)`,
		tx.Actor.WorkspaceID, p.Id).Scan(&connected, &linked)
	switch {
	case err != nil:
		return none, err
	case !connected:
		return no("GitHub is not connected. " + p.Name + " needs it to read code and open pull requests.")
	case !linked:
		return no("None of " + p.Name + "'s projects has a linked GitHub repository.")
	}
	what := "the key " + p.KeyName
	if !sandbox.OrgSecrets {
		what = "the saved key of " + endpoint.Name
	}
	return api.AgentTestResult{Ok: true, Message: p.Name + " is set up. The first session checks " + what + ", because that needs a machine."}, nil
}
