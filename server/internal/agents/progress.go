package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/api"
	"still/internal/change"
	"still/internal/collab"
	"still/internal/notify"
	"still/internal/richtext"
	"still/internal/store"
	"still/internal/tokens"
)

// ErrNotActive means the session no longer accepts this report: it finished,
// was stopped, started again on another machine, or is in another state. The
// runner must drop the report and clean up its machine.
var ErrNotActive = errors.New("the agent session does not accept this report")

const maxAttempts = 2

// Step is what a runner reports about a session.
type Step string

const (
	StepStart    Step = "start"    // queued → working
	StepNote     Step = "note"     // stays working
	StepAction   Step = "action"   // stays working
	StepQuestion Step = "question" // working → needs_reply
	StepResult   Step = "result"   // working → done
	StepError    Step = "error"    // any unfinished state → failed
)

// Usage is the running total for the session, not the change since last time.
type Usage struct {
	InputTokens, OutputTokens int64
	CostCents, ActiveSeconds  int
}

type Report struct {
	Step Step
	Text string
	// MachineID is accepted with StepStart and PullURL with StepResult.
	MachineID, PullURL string
	Usage              *Usage
	// Lease refuses a report from a worker that lost its claim. LogOffset is
	// how far the tool's log is covered by this report. Both are optional.
	Lease, LogOffset int64
	// StillOpen is accepted with StepStart: an earlier create request, or a lost
	// machine, that this machine does not settle.
	StillOpen *time.Time
}

// transition lists the states a step is accepted in, the state it leads to
// ("" keeps the current one), the entry it writes and the Inbox alert.
type transition struct {
	from  []string
	to    string
	entry api.AgentActivityKind
	alert string
}

var transitions = map[Step]transition{
	StepStart:    {[]string{"queued"}, "working", api.AgentActivityNote, ""},
	StepNote:     {[]string{"working"}, "", api.AgentActivityNote, ""},
	StepAction:   {[]string{"working"}, "", api.AgentActivityAction, ""},
	StepQuestion: {[]string{"working"}, "needs_reply", api.AgentActivityQuestion, "agent_question"},
	StepResult:   {[]string{"working"}, "done", api.AgentActivityResult, "agent_done"},
	StepError:    {[]string{"queued", "working", "needs_reply"}, "failed", api.AgentActivityError, "agent_failed"},
}

// Report records progress as the agent. attempt is the one the runner was
// given when it started the session.
func (s *Service) Report(ctx context.Context, session string, attempt int, r Report) error {
	return s.asAgent(ctx, session, func(ctx context.Context, tx *change.Tx) (bool, error) {
		return transitions[r.Step].to != "", report(ctx, tx, session, attempt, r)
	})
}

// asAgent runs one change with the agent as the actor, in the lock order of
// every project write.
func (s *Service) asAgent(ctx context.Context, session string, apply func(context.Context, *change.Tx) (bool, error)) error {
	var workspace, project, agent string
	err := s.pool.QueryRow(ctx, `SELECT workspace_id,project_id,agent_id FROM agent_sessions WHERE id=$1`, session).Scan(&workspace, &project, &agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotActive
	}
	if err != nil {
		return err
	}
	return change.RunSystem(change.WithOrigin(ctx, change.Agent), s.pool, workspace, agent, project, apply)
}

// report applies one step. tx.Actor is the agent and the project is locked.
func report(ctx context.Context, tx *change.Tx, session string, attempt int, r Report) error {
	t, ok := transitions[r.Step]
	if !ok {
		return errors.New("unknown agent step")
	}
	if r.MachineID != "" && r.Step != StepStart || r.PullURL != "" && r.Step != StepResult || r.StillOpen != nil && r.Step != StepStart {
		return errors.New("unexpected detail for this agent step")
	}
	if r.PullURL != "" && !validPull(r.PullURL) {
		return errors.New("invalid pull request link")
	}
	text := clean(r.Text)
	if text == "" {
		return errors.New("an agent step needs a text")
	}
	usage := r.Usage
	if usage == nil {
		usage = &Usage{}
	}
	// Totals only grow, so a late or repeated report cannot lower them.
	var issue, owner, key, name, assignee string
	var role api.AgentSessionRole
	err := tx.DB().QueryRow(ctx, `UPDATE agent_sessions s SET state=coalesce(nullif($5,''),s.state),
			machine_id=coalesce(nullif($6,''),s.machine_id),pull_url=coalesce(nullif($7,''),s.pull_url),
			input_tokens=greatest(s.input_tokens,$8),output_tokens=greatest(s.output_tokens,$9),
			cost_cents=greatest(s.cost_cents,$10),active_seconds=greatest(s.active_seconds,$11),
			started_at=CASE WHEN $5='working' THEN coalesce(s.started_at,statement_timestamp()) ELSE s.started_at END,
			attempt_started_at=CASE WHEN $4::text[]=ARRAY['queued'] THEN statement_timestamp() ELSE s.attempt_started_at END,
			finished_at=CASE WHEN $5 IN ('done','failed') THEN statement_timestamp() END,
			leased_until=CASE WHEN $5 IN ('done','failed') THEN NULL ELSE s.leased_until END,
			due_at=CASE WHEN $5 IN ('done','failed') THEN statement_timestamp() ELSE s.due_at END,
			failures=0,log_offset=greatest(s.log_offset,$12),waiting_since=NULL,
			create_requested_at=CASE WHEN $6='' THEN s.create_requested_at ELSE $14::timestamptz END,
			updated_at=statement_timestamp(),version=s.version+1
		FROM issues i JOIN projects p ON p.id=i.project_id
		WHERE s.project_id=$1 AND s.id=$2 AND s.attempt=$3 AND s.state=ANY($4) AND ($13=0 OR s.leases=$13)
			AND i.project_id=s.project_id AND i.id=s.issue_id
		RETURNING s.issue_id,s.delegated_by,p.key||'-'||i.number,s.settings->>'name',coalesce(i.assignee_id::text,''),s.role`,
		tx.ProjectID, session, attempt, t.from, t.to, r.MachineID, r.PullURL,
		usage.InputTokens, usage.OutputTokens, usage.CostCents, usage.ActiveSeconds,
		r.LogOffset, r.Lease, r.StillOpen).Scan(&issue, &owner, &key, &name, &assignee, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotActive
	}
	if err != nil {
		return err
	}
	if err := addActivity(ctx, tx, session, t.entry, text); err != nil {
		return err
	}
	if r.Step == StepResult || r.Step == StepError {
		if err := tokens.RevokeAgentSession(ctx, tx.DB(), session); err != nil {
			return err
		}
		if r.Step == StepResult && role == api.AgentSessionRoleWorker {
			if c, err := loadAutoPickup(ctx, tx); err != nil {
				return err
			} else if c.Enabled && c.ReviewColumnId != nil {
				if err := moveIssueColumn(ctx, tx, issue, *c.ReviewColumnId); err != nil {
					return err
				}
			}
		}
		action, detail := "agent.finished", name+" finished"
		if r.Step == StepError {
			action, detail = "agent.failed", name+" failed"
		}
		if err := record(ctx, tx, action, key, detail); err != nil {
			return err
		}
	}
	if t.alert == "" {
		return nil
	}
	return notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, notify.Event{IssueID: issue, Kind: t.alert, OwnerID: owner, AlsoOwnerID: assignee, Watch: true})
}

// CompleteReview finishes a review session, posts the reviewer's feedback as a
// comment on the issue, and moves the issue to Done or back to In progress.
func (s *Service) CompleteReview(ctx context.Context, session string, attempt int, r Report, verdict api.AgentReviewVerdict, commentMD string) error {
	if verdict != api.AgentReviewApproved && verdict != api.AgentReviewChangesRequested {
		return errors.New("invalid review verdict")
	}
	return s.asAgent(ctx, session, func(ctx context.Context, tx *change.Tx) (bool, error) {
		text := clean(r.Text)
		if text == "" {
			return false, errors.New("a review result needs a text")
		}
		usage := r.Usage
		if usage == nil {
			usage = &Usage{}
		}
		var issue, owner, key, name, assignee string
		var reviewRound int
		err := tx.DB().QueryRow(ctx, `UPDATE agent_sessions s SET state='done',review_verdict=$5,
				input_tokens=greatest(s.input_tokens,$6),output_tokens=greatest(s.output_tokens,$7),
				cost_cents=greatest(s.cost_cents,$8),active_seconds=greatest(s.active_seconds,$9),
				finished_at=statement_timestamp(),leased_until=NULL,due_at=statement_timestamp(),
				failures=0,log_offset=greatest(s.log_offset,$10),waiting_since=NULL,
				updated_at=statement_timestamp(),version=s.version+1
			FROM issues i JOIN projects p ON p.id=i.project_id
			WHERE s.project_id=$1 AND s.id=$2 AND s.attempt=$3 AND s.role='review' AND s.state='working' AND ($4=0 OR s.leases=$4)
				AND i.project_id=s.project_id AND i.id=s.issue_id
			RETURNING s.issue_id,s.delegated_by,p.key||'-'||i.number,s.settings->>'name',coalesce(i.assignee_id::text,''),s.review_round`,
			tx.ProjectID, session, attempt, r.Lease, verdict,
			usage.InputTokens, usage.OutputTokens, usage.CostCents, usage.ActiveSeconds, r.LogOffset).
			Scan(&issue, &owner, &key, &name, &assignee, &reviewRound)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotActive
		}
		if err != nil {
			return false, err
		}
		if err := addActivity(ctx, tx, session, api.AgentActivityResult, text); err != nil {
			return false, err
		}
		if err := tokens.RevokeAgentSession(ctx, tx.DB(), session); err != nil {
			return false, err
		}
		c, err := loadAutoPickup(ctx, tx)
		if err != nil {
			return false, err
		}
		bodyMD := strings.TrimSpace(commentMD)
		if bodyMD == "" {
			bodyMD = text
		}
		if verdict == api.AgentReviewChangesRequested && c.Enabled && reviewRound >= c.MaxReviewRounds {
			bodyMD += fmt.Sprintf("\n\n---\nReached the limit of %d automatic review rounds. Fix manually or delegate again.", c.MaxReviewRounds)
		}
		if err := postReviewComment(ctx, tx, issue, bodyMD); err != nil {
			return false, err
		}
		switch verdict {
		case api.AgentReviewApproved:
			if c.DoneColumnId != nil {
				if err := moveIssueColumn(ctx, tx, issue, *c.DoneColumnId); err != nil {
					return false, err
				}
			}
			if err := record(ctx, tx, "agent.review_approved", key, name+" approved the pull request"); err != nil {
				return false, err
			}
		case api.AgentReviewChangesRequested:
			if c.InProgressColumnId != nil {
				if err := moveIssueColumn(ctx, tx, issue, *c.InProgressColumnId); err != nil {
					return false, err
				}
			}
			if err := record(ctx, tx, "agent.review_changes_requested", key, name+" requested changes"); err != nil {
				return false, err
			}
		}
		return true, notify.Send(ctx, tx.DB(), tx.Actor, tx.ProjectID, notify.Event{
			IssueID: issue, Kind: "agent_done", OwnerID: owner, AlsoOwnerID: assignee, Watch: true,
		})
	})
}

const reviewCommentLimit = 10000

func postReviewComment(ctx context.Context, tx *change.Tx, issueID, markdown string) error {
	markdown = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(markdown, ""), "\x00", ""))
	if markdown == "" {
		return nil
	}
	if runes := []rune(markdown); len(runes) > reviewCommentLimit {
		markdown = strings.TrimSpace(string(runes[:reviewCommentLimit-1])) + "…"
	}
	doc, err := richtext.FromMarkdown(markdown, false)
	if err != nil {
		doc = richtext.Plain(markdown)
	}
	if _, err := collab.Validate(ctx, tx, doc, reviewCommentLimit, collab.Target{IssueID: issueID}); err != nil {
		doc = richtext.Plain(markdown)
		if _, err2 := collab.Validate(ctx, tx, doc, reviewCommentLimit, collab.Target{IssueID: issueID}); err2 != nil {
			return err2
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if _, err := tx.DB().Exec(ctx, `INSERT INTO comments(workspace_id,project_id,issue_id,author_id,body) VALUES ($1,$2,$3,$4,$5)`,
		tx.Actor.WorkspaceID, tx.ProjectID, issueID, tx.Actor.UserID, raw); err != nil {
		return err
	}
	before, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	after := before
	if err := tx.DB().QueryRow(ctx, `UPDATE issues SET updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 RETURNING updated_at`,
		tx.ProjectID, issueID).Scan(&after.UpdatedAt); err != nil {
		return err
	}
	return tx.Record(ctx, "api", "comment.create", change.Transition{Before: &before, After: after})
}

// Text and links come from a machine that may be under the control of
// whoever wrote the ticket. Store them as bounded plain text.
func clean(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(text, "�"), "\x00", ""))
	if utf8.RuneCountInString(text) > 10000 {
		text = strings.TrimSpace(string([]rune(text)[:9999])) + "…"
	}
	return text
}

func validPull(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 500 && strings.HasPrefix(raw, "https://") && u.Host != "" && u.User == nil
}

// Retry handles a lost machine. It queues the session again from the start
// once, then fails it. The new attempt number shuts out the lost machine. left
// means that the sandbox service may still have that machine. Its ID is no longer saved, so
// it holds the key like a create request, until the runner's sweep settles that.
// Without it, an earlier request that is still open stays on record.
func (s *Service) Retry(ctx context.Context, session string, attempt int, left bool) error {
	return s.asAgent(ctx, session, func(ctx context.Context, tx *change.Tx) (bool, error) {
		if attempt >= maxAttempts {
			return true, report(ctx, tx, session, attempt, Report{Step: StepError, Text: "The machine was lost twice. Delegate the issue again to start over."})
		}
		tag, err := tx.DB().Exec(ctx, `UPDATE agent_sessions SET state='queued',attempt=attempt+1,machine_id=NULL,
			leased_until=NULL,due_at=statement_timestamp(),failures=0,attempt_started_at=NULL,log_offset=0,waiting_since=NULL,
			repository_id=NULL,base_branch=NULL,base_commit=NULL,pull_url=NULL,create_requested_at=CASE WHEN $4 THEN statement_timestamp() ELSE create_requested_at END,
			version=version+1,updated_at=statement_timestamp() WHERE project_id=$1 AND id=$2 AND attempt=$3 AND state IN ('working','needs_reply')`,
			tx.ProjectID, session, attempt, left)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return false, ErrNotActive
		}
		if err := tokens.RevokeAgentSession(ctx, tx.DB(), session); err != nil {
			return false, err
		}
		// The next attempt starts from new code, on its own branches. Pull requests
		// of this one can only exist if it opened some of several.
		rows, err := tx.DB().Query(ctx, `WITH old AS (DELETE FROM agent_session_repositories WHERE project_id=$1 AND session_id=$2 RETURNING position,pull_url)
			SELECT pull_url FROM old WHERE pull_url IS NOT NULL ORDER BY position`, tx.ProjectID, session)
		if err != nil {
			return false, err
		}
		pulls, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return false, err
		}
		text := "The machine was lost. Starting again."
		if len(pulls) > 0 {
			text += " These draft pull requests from the first attempt stay open: " + strings.Join(pulls, ", ")
		}
		return true, addActivity(ctx, tx, session, api.AgentActivityNote, text)
	})
}

type Machine struct{ SessionID, MachineID string }

// Leftover is a machine to delete.
type Leftover struct {
	Machine
	// Tries counts this one too.
	Tries int
	// KeyChanged means the machine was made with an earlier connection. "Not
	// found" can then also mean that the new one belongs to another account.
	KeyChanged bool
	// Provider is the service that has the machine.
	Provider api.AgentSandboxProvider
}

const (
	// Every machine is asked to delete itself after at most a day, counted from
	// before the attempt starts. The extra hour is for clocks that differ.
	machineGone = 25 * time.Hour
	// manyTries is when administrators hear that a machine cannot be deleted.
	manyTries = 3
)

// Leftovers claims machines whose session has finished, oldest first. Stopping
// a session only changes its state, so this is what gets its machine deleted.
// A machine that is not reported through MachineDeleted comes back later, until
// the service must have deleted it by itself. Without that end, Still would ask
// forever once the key is gone. Should such a machine exist after all, the
// runner's sweep still finds it by its labels.
func (s *Service) Leftovers(ctx context.Context, limit int) ([]Leftover, error) {
	if _, err := s.pool.Exec(ctx, `UPDATE agent_sessions SET machine_deleted_at=statement_timestamp()
		WHERE finished_at IS NOT NULL AND machine_id IS NOT NULL AND machine_deleted_at IS NULL
		AND coalesce(attempt_started_at,finished_at)<=statement_timestamp()-$1::interval`, machineGone); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `WITH due AS (
			SELECT id FROM agent_sessions WHERE finished_at IS NOT NULL AND machine_id IS NOT NULL AND machine_deleted_at IS NULL
			AND due_at<=statement_timestamp() ORDER BY finished_at,id LIMIT $1 FOR UPDATE SKIP LOCKED
		) UPDATE agent_sessions s SET due_at=statement_timestamp()+least(60,1<<least(s.failures,6))*interval '1 minute',failures=s.failures+1
		FROM due WHERE s.id=due.id RETURNING s.id,s.machine_id,s.failures,
			coalesce((SELECT c.connected_at>s.attempt_started_at FROM agent_settings c WHERE c.workspace_id=s.workspace_id),false),
			coalesce(s.sandbox_provider,(SELECT c.provider FROM agent_settings c WHERE c.workspace_id=s.workspace_id),'')`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Leftover, error) {
		var l Leftover
		return l, row.Scan(&l.SessionID, &l.MachineID, &l.Tries, &l.KeyChanged, &l.Provider)
	})
}

// MachineDeleted records that a leftover machine is gone. That frees a place
// in the service, so a session that waits for one is due at once: first one whose
// machine is paused, then the one that waits longest.
func (s *Service) MachineDeleted(ctx context.Context, m Machine) error {
	_, err := s.pool.Exec(ctx, `WITH gone AS (
			UPDATE agent_sessions SET machine_deleted_at=statement_timestamp()
			WHERE id=$1 AND machine_id=$2 AND finished_at IS NOT NULL AND machine_deleted_at IS NULL RETURNING workspace_id
		), next AS (
			SELECT s.id FROM agent_sessions s JOIN gone ON gone.workspace_id=s.workspace_id
			WHERE s.state IN ('queued','working') AND s.waiting_since IS NOT NULL AND s.leased_until IS NULL
			ORDER BY s.state='queued',s.created_at,s.id LIMIT 1 FOR UPDATE OF s SKIP LOCKED
		) UPDATE agent_sessions s SET due_at=least(s.due_at,statement_timestamp()) FROM next WHERE s.id=next.id`, m.SessionID, m.MachineID)
	return err
}

// MachineKept puts a machine that Still cannot delete into the audit log, once.
// why is a short code from the service. The entry belongs to the workspace, so it does
// not name the issue: administrators may have no access to its project.
func (s *Service) MachineKept(ctx context.Context, l Leftover, why string) error {
	if l.Tries < manyTries {
		return nil
	}
	sandbox, _ := SandboxFor(l.Provider)
	detail := "Still cannot delete this machine (" + why + "). "
	if l.Provider == api.SandboxInstaBox {
		detail += "It may cost money until InstaBox deletes it, at most a day after it started. Check that the API key has the machines:delete scope."
	} else {
		detail += "It keeps running until " + sandbox.Label + " deletes it, at most a day after it started. Check that the server answers and accepts the API key."
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO audit_log(workspace_id,actor_id,source,category,action,subject,detail,after_state)
		SELECT workspace_id,agent_id,$3,'workspace','agent.machine.kept',$4,$5,jsonb_build_object('detail',$5::text) FROM agent_sessions s
		WHERE id=$1 AND machine_id=$2 AND machine_deleted_at IS NULL AND NOT EXISTS(
			SELECT FROM audit_log a WHERE a.workspace_id=s.workspace_id AND a.action='agent.machine.kept' AND a.subject=$4)`,
		l.SessionID, l.MachineID, change.Agent, sandbox.Label+" machine "+l.MachineID, detail)
	return err
}
