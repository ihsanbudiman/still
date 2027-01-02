package agents

import (
	"context"

	"still/internal/access"
	"still/internal/api"
	"still/internal/change"
)

// FakeMissingKey is the key name the fake runner reports as absent, so a
// failed test can be shown without InstaBox. FakeRefusedKey is the same for the
// API key of a sandbox service.
const (
	FakeMissingKey = "missing_key"
	FakeRefusedKey = "refused-key"
)

func fakePing(c Connection) string {
	if c.Key == FakeRefusedKey {
		sandbox, _ := SandboxFor(c.Provider)
		return sandbox.Label + " refused the API key."
	}
	return ""
}

func fakeTest(ctx context.Context, tx *change.Tx, p api.AgentProfile) (api.AgentTestResult, error) {
	provider, err := activeSandbox(ctx, tx)
	if err != nil {
		return api.AgentTestResult{}, err
	}
	if sandbox, ok := SandboxFor(provider); ok && !sandbox.OrgSecrets {
		if problem, err := savedKeyProblem(ctx, tx, p, sandbox); err != nil || problem != "" {
			return api.AgentTestResult{Message: problem}, err
		}
	} else if p.KeyName == FakeMissingKey {
		return api.AgentTestResult{Message: "InstaBox has no key named " + p.KeyName + "."}, nil
	}
	return api.AgentTestResult{Ok: true, Message: p.Name + " is ready."}, nil
}

const fakePull = "https://example.test/still/pull/1"

var fakeReports = map[Step]Report{
	StepStart:    {Step: StepStart, Text: "Started a clean machine.", MachineID: "fake-machine"},
	StepNote:     {Step: StepNote, Text: "Read the issue and the code."},
	StepAction:   {Step: StepAction, Text: "Ran the tests."},
	StepQuestion: {Step: StepQuestion, Text: "Should the fix also cover older records?"},
	StepResult:   {Step: StepResult, Text: "Fixed the bug and added a test.", PullURL: fakePull},
	StepError:    {Step: StepError, Text: "The tests did not pass."},
}

// Usage depends only on the entry number, so a run always looks the same.
func fakeUsage(entries int) *Usage {
	return &Usage{InputTokens: int64(entries) * 1000, OutputTokens: int64(entries) * 100, CostCents: entries * 5, ActiveSeconds: entries * 60}
}

// advance moves a fake session by one step. Without a chosen step it follows
// a fixed script: start, ask a question, and finish once a person replies.
func (s *Service) advance(ctx context.Context, tx *change.Tx, in api.AdvanceAgentInput, id string) (any, error) {
	if s.options.Runner != RunnerFake {
		return nil, change.NotFound
	}
	if in.Step != nil && !in.Step.Valid() {
		return nil, change.Invalid("Choose a valid step.")
	}
	var agent, state string
	var attempt, entries int
	var answered bool
	err := tx.DB().QueryRow(ctx, `SELECT s.agent_id,s.state,s.attempt,count(a.id),coalesce(bool_or(a.kind='reply'),false)
		FROM agent_sessions s LEFT JOIN agent_activities a ON a.project_id=s.project_id AND a.session_id=s.id
		WHERE s.project_id=$1 AND s.id=$2 GROUP BY s.id`, tx.ProjectID, id).Scan(&agent, &state, &attempt, &entries, &answered)
	if err != nil {
		return nil, err
	}
	var step Step
	switch {
	case in.Step != nil:
		step = Step(*in.Step)
	case state == "queued":
		step = StepStart
	case state == "working" && !answered:
		step = StepQuestion
	default:
		step = StepResult
	}
	r := fakeReports[step]
	r.Usage = fakeUsage(entries)
	// The same transaction continues with the agent as the author.
	as := *tx
	as.Actor = access.Actor{WorkspaceID: tx.Actor.WorkspaceID, UserID: agent, Role: "member"}
	err = s.report(change.WithOrigin(ctx, change.Agent), &as, id, attempt, r)
	if err == ErrNotActive {
		return nil, change.Conflict("invalid_step", "The session cannot take this step now.")
	}
	if err != nil {
		return nil, err
	}
	return loadSession(ctx, tx, id)
}
