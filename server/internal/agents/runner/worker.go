// Package runner carries out agent sessions on machines of a sandbox service.
//
// A worker claims a session, prepares a machine with the project's code, runs
// the coding tool there and opens a draft pull request with the result. All
// state is in the database and on the machine, so any worker can carry on
// where another one stopped. Neither GitHub nor Still access ever reaches the
// machine, and Still never runs the code that comes back.
package runner

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"still/internal/agents"
	"still/internal/github"
)

const (
	labelSession   = "still-session"
	labelAttempt   = "still-attempt"
	labelWorkspace = "still-workspace"

	// Errors that may pass are retried with growing waits, about 20 minutes in all.
	maxFailures = 10
	cleanBatch  = 10
)

// Options configures the worker. Most fields have production defaults.
type Options struct {
	InstaBoxURL string
	// MCPOrigin is the Still origin (without /mcp) reachable from sandboxes.
	MCPOrigin string
	// WrapUpTimeout bounds the handoff turn after a time or cost limit.
	WrapUpTimeout time.Duration
	// home replaces the folder on an InstaBox machine.
	home string
	// tick looks for work, beat renews a claim, poll reads the tool's log and
	// sweep looks for forgotten machines. silence is how long the tool's process
	// may be missing before the machine counts as lost. full is the wait while
	// the service cannot start or wake a machine, and keyWait how long the machine waits for its key.
	tick, beat, poll, sweep, backoff, silence, full, keyWait time.Duration
	// ready is how long an OpenSandbox machine may take to answer.
	ready time.Duration
	// rateLimitBackoff is the initial wait after a provider HTTP 429 error.
	rateLimitBackoff time.Duration
	// maxRateLimitRetries bounds consecutive provider 429 retries per session.
	maxRateLimitRetries int
	// mergeRetryCount and mergeRetryWait bound waiting for pending checks before merge.
	mergeRetryCount int
	mergeRetryWait  time.Duration
	// archives limits the size of all repositories of a session together.
	archives int
}

type Worker struct {
	agents *agents.Service
	github *github.Service
	o      Options

	mu     sync.Mutex
	logged map[string]time.Time
}

func New(a *agents.Service, g *github.Service, o Options) *Worker {
	set := func(d *time.Duration, value time.Duration) {
		if *d == 0 {
			*d = value
		}
	}
	set(&o.tick, 3*time.Second)
	set(&o.beat, 5*time.Second)
	set(&o.poll, 5*time.Second)
	set(&o.sweep, 5*time.Minute)
	set(&o.backoff, 5*time.Second)
	set(&o.silence, 20*time.Second)
	set(&o.full, time.Minute)
	set(&o.keyWait, 30*time.Second)
	set(&o.WrapUpTimeout, 2*time.Minute)
	set(&o.rateLimitBackoff, 15*time.Second)
	if o.maxRateLimitRetries == 0 {
		o.maxRateLimitRetries = 12
	}
	if o.mergeRetryCount == 0 {
		o.mergeRetryCount = 4
	}
	if o.mergeRetryWait == 0 {
		o.mergeRetryWait = 15 * time.Second
	}
	if o.archives == 0 {
		o.archives = maxArchiveBytes
	}
	return &Worker{agents: a, github: g, o: o, logged: map[string]time.Time{}}
}

// Run works until ctx ends, then gives its sessions back so that the next
// start continues them at once. Several replicas can run together.
func (w *Worker) Run(ctx context.Context) {
	var group sync.WaitGroup
	defer group.Wait()
	// Deletions have their own loop: a slow one must not hold up new work.
	group.Go(func() { every(ctx, w.o.tick, func() { w.deleteLeftovers(ctx) }) })
	group.Go(func() { every(ctx, w.o.sweep, func() { w.sweep(ctx) }) })
	every(ctx, w.o.tick, func() {
		// First, so that what it starts is claimed in the same round.
		if _, err := w.agents.TickAutoPickup(ctx); err != nil && ctx.Err() == nil {
			w.logOnce("agents: auto-pickup could not start sessions: %s", describe(err))
		}
		for ctx.Err() == nil {
			job, err := w.agents.Claim(ctx)
			if err != nil && ctx.Err() == nil {
				w.logOnce("agents: sessions could not be claimed: %s", describe(err))
			}
			if err != nil || job == nil {
				return
			}
			group.Go(func() { w.handle(ctx, job) })
		}
	})
}

func every(ctx context.Context, d time.Duration, do func()) {
	ticker := time.NewTicker(d)
	defer ticker.Stop()
	for {
		do()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// failure ends the session. Its text is shown to people, so it never contains
// an upstream message.
type failure string

func (f failure) Error() string { return string(f) }

var (
	errClaim = errors.New("the claim could not be renewed")
)

// handle does the work of one claim and settles how it ended.
func (w *Worker) handle(parent context.Context, j *agents.Job) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var beat sync.WaitGroup
	beat.Go(func() { w.keep(ctx, cancel, j) })
	err := w.work(ctx, j)
	if cause := context.Cause(ctx); cause != nil && parent.Err() == nil {
		err = cause
	}
	cancel(nil)
	beat.Wait()

	// A shutdown must still be able to give the session back.
	end, stop := context.WithTimeout(context.WithoutCancel(parent), 20*time.Second)
	defer stop()
	var known failure
	var full fullError
	switch {
	case err == nil:
	case parent.Err() != nil:
		w.release(end, j, 0, false)
	case errors.Is(err, agents.ErrNotActive):
		// Stopped while the machine was being created, before its ID was saved.
		w.sweepSession(end, j)
	case errors.Is(err, ErrLost):
		w.log(j, "%s", describe(err))
		w.retry(end, j)
	case errors.As(err, &full):
		w.logOnce("agent session=%s: %s cannot start or wake its machine yet, code=%s", j.SessionID, label(full.box.Provider), why(full))
		wait := full.box.RetryAfter
		if !full.box.Rest {
			wait = min(wait, 30*time.Minute) // There may be room sooner.
		}
		wait = max(wait, w.o.full)
		if j.MachineID != "" {
			// Come back in time to end the session at its limit.
			wait = min(wait, max(timeLeft(j), 0))
		}
		if err := w.agents.Wait(end, j, wait); err != nil && !errors.Is(err, agents.ErrNotActive) {
			w.log(j, "could not wait: %s", describe(err))
			w.release(end, j, w.wait(j, err), true)
		}
	case errors.As(err, &known):
		w.log(j, "failed: %s", describe(known))
		w.fail(end, j, known)
	case j.Failures+1 >= maxFailures:
		w.log(j, "failed after %d tries: %s", maxFailures, describe(err))
		w.fail(end, j, failure(giveUp(err)))
	default:
		w.log(j, "try %d of %d ended: %s", j.Failures+1, maxFailures, describe(err))
		w.release(end, j, w.wait(j, err), true)
	}
}

// release gives the session back. If that fails, its claim runs out by itself.
func (w *Worker) release(ctx context.Context, j *agents.Job, wait time.Duration, failed bool) {
	if err := w.agents.Release(ctx, j, wait, failed); err != nil && !errors.Is(err, agents.ErrNotActive) {
		w.log(j, "could not be released: %s", describe(err))
	}
}

// keep renews the claim, and cancels the work when it is no longer ours.
func (w *Worker) keep(ctx context.Context, cancel context.CancelCauseFunc, j *agents.Job) {
	ticker := time.NewTicker(w.o.beat)
	defer ticker.Stop()
	renewed := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		started := time.Now()
		call, stop := context.WithTimeout(ctx, 15*time.Second)
		err := w.agents.Renew(call, j)
		stop()
		switch {
		case err == nil:
			renewed = started
		case errors.Is(err, agents.ErrNotActive):
			cancel(agents.ErrNotActive)
			return
		case ctx.Err() == nil && time.Since(renewed) > agents.LeaseTime-30*time.Second:
			// Another worker may take over soon. Stop before it does.
			cancel(errClaim)
			return
		}
	}
}

func (w *Worker) report(ctx context.Context, j *agents.Job, r agents.Report) error {
	r.Lease = j.Lease
	return w.agents.Report(ctx, j.SessionID, j.Attempt, r)
}

func (w *Worker) fail(ctx context.Context, j *agents.Job, f failure) {
	if err := w.report(ctx, j, agents.Report{Step: agents.StepError, Text: string(f)}); err != nil && !errors.Is(err, agents.ErrNotActive) {
		w.log(j, "the failure could not be saved: %s", describe(err))
		w.release(ctx, j, w.wait(j, err), true)
	}
}

func (w *Worker) retry(ctx context.Context, j *agents.Job) {
	// The old machine may still exist, for example after a crash inside it. If
	// this fails, the sweep finds it by its attempt and needs the key for that.
	left := true
	if box, _, err := w.connect(ctx, j.SessionID); err == nil {
		call, stop := context.WithTimeout(ctx, 10*time.Second)
		if err := box.Delete(call, j.MachineID); err != nil {
			w.log(j, "the lost machine could not be deleted: %s", describe(err))
		} else {
			left = false
		}
		stop()
	}
	if err := w.agents.Retry(ctx, j.SessionID, j.Attempt, left); err != nil && !errors.Is(err, agents.ErrNotActive) {
		w.log(j, "the next attempt could not be saved: %s", describe(err))
		w.release(ctx, j, w.wait(j, err), true)
	}
}

func (w *Worker) wait(j *agents.Job, err error) time.Duration {
	wait := min(w.o.backoff<<min(j.Failures, 6), 5*time.Minute)
	var box *Error
	var hub *github.Error
	if errors.As(err, &box) {
		wait = max(wait, min(box.RetryAfter, 30*time.Minute))
	}
	if errors.As(err, &hub) && !hub.RetryAt.IsZero() {
		wait = max(wait, min(time.Until(hub.RetryAt), time.Hour))
	}
	return wait
}

func giveUp(err error) string {
	var box *Error
	var hub *github.Error
	var unpublished publishError
	if errors.As(err, &unpublished) {
		return giveUp(unpublished.err) + " " + unpublished.note
	}
	switch {
	case errors.As(err, &hub):
		return "GitHub kept failing, so the agent stopped. " + github.Message(hub.Code)
	case errors.As(err, &box) && codePattern.MatchString(box.Code):
		return label(box.Provider) + " kept failing, so the agent stopped (" + box.Code + "). Delegate the issue again later."
	}
	return "The agent could not continue after several tries. Delegate the issue again later."
}

// connect opens the sandbox service that has, or gets, the session's machine.
func (w *Worker) connect(ctx context.Context, session string) (Backend, agents.Connection, error) {
	c, err := w.agents.Connection(ctx, session)
	switch {
	case errors.Is(err, agents.ErrNoConnection):
		return nil, c, failure("The sandbox for this session is not connected. An administrator can connect one in the agent settings.")
	case errors.Is(err, agents.ErrKeyUnavailable):
		return nil, c, failure("Still cannot read the saved " + label(c.Provider) + " key. An administrator can save it again in the agent settings.")
	case err != nil:
		return nil, c, err
	}
	box, err := open(c, w.o)
	return box, c, err
}

// deleteLeftovers deletes the machines of finished and stopped sessions.
func (w *Worker) deleteLeftovers(ctx context.Context) {
	machines, err := w.agents.Leftovers(ctx, cleanBatch)
	if err != nil {
		if ctx.Err() == nil {
			w.logOnce("agents: machines to delete could not be read: %s", describe(err))
		}
		return
	}
	var group sync.WaitGroup
	defer group.Wait()
	for _, l := range machines {
		group.Go(func() {
			box, _, err := w.connect(ctx, l.SessionID)
			if err == nil {
				err = w.deleteMachine(ctx, box, l.Machine, l.KeyChanged)
			}
			if err == nil || ctx.Err() != nil {
				return
			}
			// A machine that stays costs money, so people must hear about it.
			w.logOnce("agent session=%s: machine %s could not be deleted, try %d: %s", l.SessionID, name(l.MachineID), l.Tries, describe(err))
			if err := w.agents.MachineKept(ctx, l, why(err)); err != nil {
				w.logOnce("agent session=%s: the kept machine could not be recorded: %s", l.SessionID, describe(err))
			}
		})
	}
}

// deleteMachine deletes a machine and records that. A service answers "not
// found" for a machine that is already gone, but also when the key belongs to
// another account. unsure means that the second is possible.
func (w *Worker) deleteMachine(ctx context.Context, box Backend, m agents.Machine, unsure bool) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if unsure {
		if _, err := box.Get(ctx, m.MachineID); err != nil {
			return err
		}
	}
	if err := box.Delete(ctx, m.MachineID); err != nil {
		// A key without the delete scope is refused even if the machine is gone.
		if _, getErr := box.Get(ctx, m.MachineID); !errors.Is(getErr, ErrNotFound) {
			return err
		}
	}
	return w.agents.MachineDeleted(ctx, m)
}

// sweep looks for machines that no session needs, in every connected
// workspace. It finds what a crash between two steps left behind.
func (w *Worker) sweep(ctx context.Context) {
	if err := w.agents.SweepSessionTokens(ctx); err != nil && ctx.Err() == nil {
		w.logOnce("agents: expired session tokens could not be swept: %s", describe(err))
	}
	connections, err := w.agents.Connections(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.logOnce("agents: sandbox connections could not be read: %s", describe(err))
		}
		return
	}
	for _, c := range connections {
		if box, err := open(c, w.o); err == nil {
			w.deleteForgotten(ctx, box, c.WorkspaceID, "")
		}
	}
}

func (w *Worker) sweepSession(ctx context.Context, j *agents.Job) {
	if j.MachineID != "" {
		return // Saved, so deleteLeftovers has it.
	}
	box, _, err := w.connect(ctx, j.SessionID)
	if err != nil {
		w.log(j, "workspace=%s: a machine may be left in %s, but Still could not look: %s", j.WorkspaceID, label(j.Sandbox), describe(err))
		return
	}
	w.deleteForgotten(ctx, box, j.WorkspaceID, j.SessionID)
}

// deleteForgotten looks at the machines of one session, or of the whole workspace
// if session is empty. What it learns also settles open create requests.
func (w *Worker) deleteForgotten(ctx context.Context, box Backend, workspace, session string) {
	labels := map[string]string{labelWorkspace: workspace}
	if session != "" {
		labels = map[string]string{labelSession: session}
	}
	started := time.Now()
	list, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	machines, err := box.List(list, labels)
	if err != nil {
		if ctx.Err() == nil {
			w.logOnce("agents workspace=%s: machines could not be listed: %s", workspace, describe(err))
		}
		return
	}
	var found []agents.Found
	left := map[string]string{} // Machine ID to session.
	for _, m := range machines {
		left[m.ID] = m.Labels[labelSession]
		attempt, err := strconv.Atoi(m.Labels[labelAttempt])
		if err != nil || m.State == stateDeleting {
			continue
		}
		found = append(found, agents.Found{Machine: agents.Machine{SessionID: m.Labels[labelSession], MachineID: m.ID}, Attempt: attempt})
	}
	forgotten, err := w.agents.Forgotten(ctx, workspace, found)
	if err != nil {
		w.logOnce("agents workspace=%s: machines could not be compared: %s", workspace, describe(err))
		return
	}
	look := agents.Listing{Session: session}
	for _, m := range forgotten {
		if err := w.deleteMachine(ctx, box, m.Machine, false); err == nil {
			delete(left, m.MachineID)
			look.Deleted = append(look.Deleted, m)
		} else if ctx.Err() == nil {
			w.logOnce("agent session=%s: forgotten machine %s could not be deleted: %s", name(m.SessionID), name(m.MachineID), describe(err))
		}
	}
	look.Left, look.Age = slices.Collect(maps.Values(left)), time.Since(started)
	if err := w.agents.Listed(ctx, workspace, look); err != nil && ctx.Err() == nil {
		w.logOnce("agents workspace=%s: open create requests could not be settled: %s", workspace, describe(err))
	}
}
