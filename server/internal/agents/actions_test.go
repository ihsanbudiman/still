package agents

import (
	"testing"
	"time"

	"still/internal/api"
)

func strPtr(s string) *string                                       { return &s }
func outcomePtr(v api.AgentSessionOutcome) *api.AgentSessionOutcome { return &v }
func verdictPtr(v api.AgentReviewVerdict) *api.AgentReviewVerdict   { return &v }
func newTime() *time.Time                                           { t := time.Now(); return &t }
func reasonPtr(v api.ProjectAgentAutoPickupPausedReason) *api.ProjectAgentAutoPickupPausedReason {
	return &v
}

func TestComputeNextActionTable(t *testing.T) {
	const (
		pickupCol     = "col-pickup"
		inProgressCol = "col-progress"
		reviewCol     = "col-review"
		doneCol       = "col-done"
		workerID      = "worker-1"
		reviewerID    = "reviewer-1"
	)
	basePickup := api.ProjectAgentAutoPickup{
		Enabled:            true,
		AgentId:            strPtr(workerID),
		ColumnId:           strPtr(pickupCol),
		InProgressColumnId: strPtr(inProgressCol),
		ReviewColumnId:     strPtr(reviewCol),
		DoneColumnId:       strPtr(doneCol),
		ReviewerAgentId:    strPtr(reviewerID),
		MaxReviewRounds:    3,
	}
	worker := func(state api.AgentSessionState) *api.AgentSession {
		return &api.AgentSession{Role: api.AgentSessionRoleWorker, State: state, Origin: api.AgentSessionOriginAuto, Agent: api.Agent{Id: workerID}}
	}
	review := func(state api.AgentSessionState) *api.AgentSession {
		return &api.AgentSession{Role: api.AgentSessionRoleReview, State: state, Origin: api.AgentSessionOriginAuto, Agent: api.Agent{Id: reviewerID}}
	}
	pausedManual := basePickup
	pausedManual.PausedAt = newTime()
	pausedManual.PausedReason = reasonPtr(api.AutoPickupPausedReasonManual)
	pausedFailures := basePickup
	pausedFailures.PausedAt = newTime()
	pausedFailures.PausedReason = reasonPtr(api.AutoPickupPausedReasonFailures)
	disabledPickup := basePickup
	disabledPickup.Enabled = false

	type tc struct {
		name      string
		session   *api.AgentSession
		column    string
		category  string
		pickup    api.ProjectAgentAutoPickup
		wsPaused  bool
		held      bool
		flagged   bool
		available bool
		wantKind  api.AgentNextActionKind
		wantNil   bool
		wantLabel string
		wantAgent *string
		wantDis   string
	}
	cases := []tc{
		{name: "no session", session: nil, column: pickupCol, available: true, wantNil: true},
		{name: "done column", session: worker(api.AgentSessionDone), column: doneCol, category: "done", available: true, wantNil: true},
		{name: "queued stop", session: worker(api.AgentSessionQueued), column: pickupCol, available: true, wantKind: api.AgentActionStop, wantLabel: "Stop"},
		{name: "working stop", session: worker(api.AgentSessionWorking), column: inProgressCol, available: true, wantKind: api.AgentActionStop, wantLabel: "Stop"},
		{name: "needs reply stop", session: worker(api.AgentSessionNeedsReply), column: inProgressCol, available: true, wantKind: api.AgentActionStop, wantLabel: "Stop"},
		{name: "merge failed retry merge", session: func() *api.AgentSession {
			s := review(api.AgentSessionFailed)
			s.Outcome = outcomePtr(api.AgentOutcomeMergeFailed)
			s.ReviewVerdict = verdictPtr(api.AgentReviewApproved)
			return s
		}(), column: reviewCol, available: true, wantKind: api.AgentActionRetryMerge, wantLabel: "Retry merge"},
		{name: "worker done in review starts review", session: worker(api.AgentSessionDone), column: reviewCol, available: true, wantKind: api.AgentActionStartReview, wantLabel: "Start review", wantAgent: strPtr(reviewerID)},
		{name: "worker done in progress sends to review", session: worker(api.AgentSessionDone), column: inProgressCol, available: true, wantKind: api.AgentActionSendToReview, wantLabel: "Send to review", wantAgent: strPtr(reviewerID)},
		{name: "worker done elsewhere retries", session: worker(api.AgentSessionDone), column: pickupCol, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantAgent: strPtr(workerID)},
		{name: "blocked worker runs anyway", session: func() *api.AgentSession {
			s := worker(api.AgentSessionFailed)
			s.Outcome = outcomePtr(api.AgentOutcomeBlocked)
			return s
		}(), column: pickupCol, available: true, wantKind: api.AgentActionRunAnyway, wantLabel: "Run anyway", wantAgent: strPtr(workerID)},
		{name: "failed worker retries", session: worker(api.AgentSessionFailed), column: pickupCol, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantAgent: strPtr(workerID)},
		{name: "stopped worker retries", session: worker(api.AgentSessionStopped), column: inProgressCol, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantAgent: strPtr(workerID)},
		{name: "changes requested under limit reworks", session: func() *api.AgentSession {
			s := review(api.AgentSessionDone)
			s.ReviewVerdict = verdictPtr(api.AgentReviewChangesRequested)
			s.ReviewRound = 2
			return s
		}(), column: inProgressCol, available: true, wantKind: api.AgentActionStartRework, wantLabel: "Start rework", wantAgent: strPtr(workerID)},
		{name: "changes requested at limit extends", session: func() *api.AgentSession {
			s := review(api.AgentSessionDone)
			s.ReviewVerdict = verdictPtr(api.AgentReviewChangesRequested)
			s.ReviewRound = 3
			return s
		}(), column: inProgressCol, available: true, wantKind: api.AgentActionStartRework, wantLabel: "Run another rework round", wantAgent: strPtr(workerID)},
		{name: "failed review retries review", session: review(api.AgentSessionFailed), column: reviewCol, available: true, wantKind: api.AgentActionRetryReview, wantLabel: "Retry review", wantAgent: strPtr(reviewerID)},
		{name: "stopped review retries review", session: review(api.AgentSessionStopped), column: reviewCol, available: true, wantKind: api.AgentActionRetryReview, wantLabel: "Retry review", wantAgent: strPtr(reviewerID)},
		{name: "approved review not done retries review", session: func() *api.AgentSession {
			s := review(api.AgentSessionDone)
			s.ReviewVerdict = verdictPtr(api.AgentReviewApproved)
			return s
		}(), column: reviewCol, available: true, wantKind: api.AgentActionRetryReview, wantLabel: "Retry review", wantAgent: strPtr(reviewerID)},
		{name: "workspace paused disables start", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: basePickup, wsPaused: true, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantDis: "Agents are paused for the workspace."},
		{name: "held disables start", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: basePickup, held: true, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantDis: "Release the hold on this issue first."},
		{name: "flagged disables start", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: basePickup, flagged: true, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantDis: "Unflag this issue first."},
		{name: "unavailable disables start", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: basePickup, available: false, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantDis: "Agents cannot run on this server yet."},
		{name: "manual pause offers resume and retry", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: pausedManual, available: true, wantKind: api.AgentActionResumeAndRetry, wantLabel: "Resume and retry", wantAgent: strPtr(workerID)},
		{name: "failure pause keeps review action", session: worker(api.AgentSessionDone), column: reviewCol, pickup: pausedFailures, available: true, wantKind: api.AgentActionStartReview, wantLabel: "Start review", wantAgent: strPtr(reviewerID)},
		{name: "failure pause offers resume and retry for fresh", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: pausedFailures, available: true, wantKind: api.AgentActionResumeAndRetry, wantLabel: "Resume and retry", wantAgent: strPtr(workerID)},
		{name: "paused retry merge stays merge action", session: func() *api.AgentSession {
			s := review(api.AgentSessionFailed)
			s.Outcome = outcomePtr(api.AgentOutcomeMergeFailed)
			s.ReviewVerdict = verdictPtr(api.AgentReviewApproved)
			return s
		}(), column: reviewCol, pickup: pausedManual, available: true, wantKind: api.AgentActionRetryMerge, wantLabel: "Retry merge"},
		{name: "auto pickup off retry merge still allowed", session: func() *api.AgentSession {
			s := review(api.AgentSessionFailed)
			s.Outcome = outcomePtr(api.AgentOutcomeMergeFailed)
			s.ReviewVerdict = verdictPtr(api.AgentReviewApproved)
			return s
		}(), column: reviewCol, pickup: disabledPickup, available: true, wantKind: api.AgentActionRetryMerge, wantLabel: "Retry merge"},
		{name: "auto pickup off disables retry worker", session: worker(api.AgentSessionFailed), column: pickupCol, pickup: disabledPickup, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantDis: "Auto-pickup is off in this project. Enable it in project settings first."},
		{name: "failure pause keeps failed rework retry", session: func() *api.AgentSession {
			s := worker(api.AgentSessionFailed)
			s.ReviewRound = 1
			return s
		}(), column: pickupCol, pickup: pausedFailures, available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantAgent: strPtr(workerID)},
		{name: "missing reviewer worker done retries", session: worker(api.AgentSessionDone), column: reviewCol, pickup: func() api.ProjectAgentAutoPickup {
			c := basePickup
			c.ReviewerAgentId = nil
			return c
		}(), available: true, wantKind: api.AgentActionRetryWorker, wantLabel: "Retry", wantAgent: strPtr(workerID)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pickup := tc.pickup
			if pickup.MaxReviewRounds == 0 {
				pickup = basePickup
			}
			got := computeNextAction(nextActionInput{
				session: tc.session, columnID: tc.column, columnCategory: tc.category, pickup: pickup,
				workspacePaused: tc.wsPaused, held: tc.held, flagged: tc.flagged, available: tc.available,
				maxReviewRounds: pickup.MaxReviewRounds,
			})
			if tc.wantNil {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("got nil action")
			}
			if got.Kind != tc.wantKind || got.Label != tc.wantLabel {
				t.Fatalf("got (%s, %q), want (%s, %q)", got.Kind, got.Label, tc.wantKind, tc.wantLabel)
			}
			if tc.wantAgent != nil {
				if got.AgentId == nil || *got.AgentId != *tc.wantAgent {
					t.Fatalf("agentId = %v, want %q", got.AgentId, *tc.wantAgent)
				}
			}
			if tc.wantDis != "" {
				if got.DisabledReason == nil || *got.DisabledReason != tc.wantDis {
					t.Fatalf("disabledReason = %v, want %q", got.DisabledReason, tc.wantDis)
				}
			} else if got.DisabledReason != nil {
				t.Fatalf("unexpected disabledReason %q", *got.DisabledReason)
			}
		})
	}
}
