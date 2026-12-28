package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"still/internal/agents"
	"still/internal/api"
	"still/internal/github"
)

const (
	// Base64 of this fits in the 1 MiB that a sandbox service returns from a command.
	logChunk = 512 << 10
	// An entry at most every half minute, and about 100 for the longest run.
	minQuiet    = 30 * time.Second
	maxEntries  = 100
	setupGrace  = 10 * time.Minute
	summaryText = 3000

	// More would fill the machine and the agent's context.
	maxRepositories = 8
	// All archives of a session together. GitHub's own limit is for each one.
	maxArchiveBytes = 2 * github.MaxTarballBytes
)

// work moves a session as far as it can. Every step looks at what is already
// done, so it can start again anywhere.
func (w *Worker) work(ctx context.Context, j *agents.Job) error {
	box, connection, err := w.connect(ctx, j.SessionID)
	if err != nil {
		return err
	}
	j.Sandbox = connection.Provider
	sandbox, _ := agents.SandboxFor(j.Sandbox)
	if problem := j.Settings.Problem(sandbox); problem != "" {
		return failure(problem)
	}
	hub, err := w.github.Client(ctx, w.github.Pool, j.WorkspaceID)
	if errors.Is(err, github.ErrNotConnected) {
		return failure("GitHub is not connected. The agent needs it to read the code and open a pull request.")
	}
	if err != nil {
		return err
	}
	if j.MachineID == "" {
		if err := w.start(ctx, j, box, hub); err != nil {
			return err
		}
	}
	m := machine{box: box, id: j.MachineID, dir: box.WorkDir() + "/" + j.SessionID}
	if err := awake(ctx, box, m.id); err != nil {
		if errors.As(err, new(fullError)) && timeLeft(j) <= 0 {
			return failure(sandbox.Label + " paused the machine and could not wake it before the agent's time limit. Check the machines and limits in " + sandbox.Label + ", then delegate the issue again.")
		}
		return err
	}
	done, err := w.follow(ctx, j, m, hub)
	if err != nil {
		return err
	}
	return w.finish(ctx, j, m, hub, done)
}

// start finds the code first: a machine costs money, a missing repository or
// permission does not. An attempt that already chose its code keeps it, however
// often it has to ask for a machine.
func (w *Worker) start(ctx context.Context, j *agents.Job, box Backend, hub *github.Client) error {
	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	sources := j.Sources
	if len(sources) == 0 {
		if sources, err = choose(linked); err != nil {
			return err
		}
	}
	for i := range sources {
		source := &sources[i]
		repo, err := find(linked, *source)
		if err != nil {
			return err
		}
		commit, err := hub.PublishBase(ctx, repo, source.Base)
		if err != nil {
			return hubError("Still could not read "+repo.FullName+" at "+source.Base+".", err)
		}
		if source.Commit == "" {
			source.Commit = commit
		}
	}
	if len(j.Sources) == 0 {
		if err := w.agents.SetSources(ctx, j, sources); err != nil {
			return err
		}
	}
	id, open, err := w.machineFor(ctx, box, j)
	if err != nil {
		return err
	}
	err = w.report(ctx, j, agents.Report{Step: agents.StepStart, MachineID: id, StillOpen: open, Text: started(j.Sources)})
	if err != nil {
		return err
	}
	j.MachineID, j.Started, j.Failures = id, time.Now(), 0
	w.log(j, "started")
	return nil
}

// choose takes every repository of the project, each with its folder.
func choose(linked []github.LinkedRepo) ([]agents.Source, error) {
	switch {
	case len(linked) == 0:
		return nil, failure("This project has no linked GitHub repository. Link one in the project settings.")
	case len(linked) > maxRepositories:
		return nil, failure(fmt.Sprintf("This project has %d linked GitHub repositories, more than the limit of %d for an agent. An administrator can unlink some of them.", len(linked), maxRepositories))
	}
	names, out := make([]string, len(linked)), make([]agents.Source, len(linked))
	for i, r := range linked {
		names[i] = r.FullName
	}
	for i, dir := range agents.DirNames(names) {
		out[i] = agents.Source{Repository: linked[i].ExternalID, FullName: linked[i].FullName, Dir: dir, Base: linked[i].BaseBranch, Notes: linked[i].Notes}
	}
	return out, nil
}

// find returns the repository of a source, if the project still uses it.
func find(linked []github.LinkedRepo, source agents.Source) (github.Repo, error) {
	for _, r := range linked {
		if r.ExternalID == source.Repository {
			return r.Repo, nil
		}
	}
	return github.Repo{}, failure("The GitHub repository " + source.FullName + " is no longer linked to this project.")
}

func started(sources []agents.Source) string {
	list := make([]string, len(sources))
	for i, s := range sources {
		list[i] = fmt.Sprintf("%s at %s (%.7s)", s.FullName, s.Base, s.Commit)
	}
	if len(list) == 1 {
		return "Started a clean machine for " + list[0] + "."
	}
	return fmt.Sprintf("Started a clean machine with %d repositories: %s.", len(list), strings.Join(list, ", "))
}

// folders names the repositories' folders for setup.sh and collect.sh, in order.
// DirNames leaves no spaces in them. It is empty for a repository that has the
// workspace to itself.
func folders(sources []agents.Source) string {
	if len(sources) == 1 {
		return ""
	}
	dirs := make([]string, len(sources))
	for i, s := range sources {
		dirs[i] = s.Dir
	}
	return strings.Join(dirs, " ")
}

func hubError(what string, err error) error {
	var e *github.Error
	if errors.As(err, &e) && (e.Code == "auth" || e.Code == "not_found") {
		return failure(what + " " + github.Message(e.Code))
	}
	if errors.As(err, &e) && e.Code == "rejected" {
		return failure(what + " " + github.Message(e.Code) + " The repository may not allow draft pull requests, or a rule may block the branch.")
	}
	if errors.As(err, &e) && e.Code == "too_large" {
		return failure("The repository is too large for an agent.")
	}
	return err
}

// prepare copies the code and the ticket in. The tool has not started yet.
func (w *Worker) prepare(ctx context.Context, j *agents.Job, m machine, hub *github.Client) error {
	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	several, total := len(j.Sources) > 1, 0
	for i, source := range j.Sources {
		repo, err := find(linked, source)
		if err != nil {
			return err
		}
		archive, err := hub.DownloadTarball(ctx, repo, source.Commit)
		var e *github.Error
		if total += len(archive); several && (total > w.o.archives || errors.As(err, &e) && e.Code == "too_large") {
			return failure("The linked repositories are too large for an agent.")
		}
		if err != nil {
			return hubError("Still could not download "+repo.FullName+".", err)
		}
		// One at a time, so that Still never holds all of them.
		name := "repo.tar.gz"
		if several {
			name = fmt.Sprintf("repo-%d.tar.gz", i)
		}
		if err := m.upload(ctx, name, archive); err != nil {
			return err
		}
	}
	if err := m.upload(ctx, "prompt.md", prompt(j)); err != nil {
		return err
	}
	if err := m.upload(ctx, "run.sh", runScript); err != nil {
		return err
	}
	_, err = m.run(ctx, "setup", setupScript, 9*time.Minute, map[string]string{"REPOS": folders(j.Sources)})
	if errors.Is(err, errCommand) {
		w.log(j, "%s", describe(err))
		if several {
			return failure("The machine could not unpack the repositories.")
		}
		return failure("The machine could not unpack the repository.")
	}
	return err
}

func (w *Worker) launch(ctx context.Context, j *agents.Job, m machine) error {
	env := map[string]string{
		"TOOL":     string(j.Settings.Tool),
		"KEY_NAME": keyName(j), "MODEL": j.Settings.Model,
		"MAX_SECONDS": strconv.Itoa(int(runLimit(j).Seconds())),
		"KEY_WAIT":    strconv.Itoa(int(w.o.keyWait.Seconds())),
		"MAX_USD":     fmt.Sprintf("%.2f", float64(j.Settings.MaxCostCents)/100),
	}
	if j.Settings.Tool == api.AgentToolPi {
		settings := j.Settings
		settings.KeyName = keyName(j)
		models, err := piModels(settings)
		if err != nil {
			return err
		}
		env["PI_PACKAGE"], env["PROVIDER"], env["PI_MODELS"] = piPackage, piProvider, models
	}
	_, err := m.run(ctx, "launch", launchScript, time.Minute, env)
	return err
}

// exit is how the tool ended: its exit code, or a word from run.sh.
type exit struct {
	status string
	progress
}

// follow brings the tool to its end and shows its progress on the way.
func (w *Worker) follow(ctx context.Context, j *agents.Job, m machine, hub *github.Client) (exit, error) {
	var out exit
	out.pi = j.Settings.Tool == api.AgentToolPi
	offset := j.LogOffset
	var gone, shown time.Time
	// Once the agent has started, its folder cannot be absent or ready again. If
	// it is, the machine lost its disk and with it the work.
	prepared, started := false, offset > 0
	// Claude Code ends with its totals. Pi only says what each answer cost, so its
	// log is read from the start again, without showing the first part twice.
	var seen int64
	if out.pi {
		seen, offset = offset, 0
	}
	quiet := max(minQuiet, runLimit(j)/maxEntries)
	for {
		state, log, err := peek(ctx, m, offset)
		if err != nil {
			return out, err
		}
		status, exited := strings.CutPrefix(state, "exited ")
		if timeLeft(j) < 0 && !exited {
			out.status = "124"
			return out, nil
		}
		switch {
		case exited, state == "running":
			gone, started = time.Time{}, true
		case started && (state == "absent" || state == "ready"), prepared && state == "absent":
			w.log(j, "the session's files are gone")
			return out, ErrLost
		case state == "absent":
			if err := w.prepare(ctx, j, m, hub); err != nil {
				return out, err
			}
			prepared = true
			continue
		case state == "ready":
			if err := w.launch(ctx, j, m); err != nil {
				return out, err
			}
			started = true
		default:
			// The process ended without a word, or has not written its ID yet.
			if gone.IsZero() {
				gone = time.Now()
			} else if time.Since(gone) > w.o.silence {
				w.log(j, "the agent's process ended without an exit code")
				w.logStderr(ctx, j, m)
				return out, ErrLost
			}
		}
		if state == "running" && j.Failures > 0 {
			if err := w.agents.Healthy(ctx, j); err != nil {
				return out, err
			}
			j.Failures = 0
		}

		// Stop at the last whole line, except where no more will come and where
		// one line is larger than a part: the rest of it is skipped as noise.
		whole := bytes.LastIndexByte(log, '\n') + 1
		if len(log) == logChunk && whole == 0 || len(log) < logChunk && exited {
			whole = len(log)
		}
		if old := int(min(max(seen-offset, 0), int64(whole))); old > 0 {
			out.feed(log[:old])
			out.take()
			out.feed(log[old:whole])
		} else {
			out.feed(log[:whole])
		}
		offset += int64(whole)
		// Pi has no cost limit, and without the cost Still cannot tell when it is
		// reached. The machine is deleted once the session has failed,
		// but that may take a while, so the spending ends here.
		if over := out.overspent(j); out.pi && !exited && (over || out.outcome.CostUnknown) {
			if _, err := m.run(ctx, "kill", killScript, 20*time.Second, nil); err != nil {
				w.log(j, "Pi could not be stopped to keep its cost limit: %s", describe(err))
			}
			out.status, out.outcome.Budget = "cost-limit", over
			return out, nil
		}
		if len(log) == logChunk {
			continue
		}
		if exited {
			out.status = status
			return out, nil
		}
		// Once the result is in, keep the saved offset before it. Otherwise a
		// restart now would never see it.
		if !out.outcome.reported && !out.empty() && time.Since(shown) >= quiet {
			r := out.take()
			r.Usage, r.LogOffset = out.usage(j.Started), offset
			if err := w.report(ctx, j, r); err != nil {
				return out, err
			}
			shown = time.Now()
		}
		if err := sleep(ctx, w.o.poll); err != nil {
			return out, err
		}
	}
}

func peek(ctx context.Context, m machine, offset int64) (string, []byte, error) {
	text, err := m.run(ctx, "peek", peekScript, time.Minute, map[string]string{
		"LOG_OFFSET": strconv.FormatInt(offset, 10), "LOG_LIMIT": strconv.Itoa(logChunk)})
	if err != nil {
		return "", nil, err
	}
	state, encoded, _ := strings.Cut(text, "\n")
	log, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", nil, errCommand
	}
	return strings.TrimSpace(state), log, nil
}

// timeLeft is how long a session with a machine may still take.
func timeLeft(j *agents.Job) time.Duration {
	return runLimit(j) + setupGrace - time.Since(j.Started)
}

func timeLimit(j *agents.Job) error {
	return failure(fmt.Sprintf("Stopped at the time limit of %s.", plural(int(runLimit(j).Minutes()), "minute", "minutes")))
}

func toolName(j *agents.Job) string {
	if j.Settings.Tool == api.AgentToolPi {
		return "Pi"
	}
	return "Claude Code"
}

func (e exit) overspent(j *agents.Job) bool {
	return e.outcome.CostUSD*100 > float64(j.Settings.MaxCostCents)
}

// problem explains a run that did not succeed.
func (e exit) problem(j *agents.Job) error {
	// First, because a tool that was stopped for this also has a bad exit code.
	if e.outcome.Budget || e.overspent(j) {
		return failure(fmt.Sprintf("Stopped at the cost limit of $%.2f.", float64(j.Settings.MaxCostCents)/100))
	}
	if e.outcome.CostUnknown {
		return failure("Pi did not report token usage, so Still could not enforce the cost limit.")
	}
	switch e.status {
	case "no-key":
		return failure(label(j.Sandbox) + " did not give the machine a key named " + keyName(j) + ".")
	case "no-tool", "127":
		if e.pi {
			return failure("Pi could not be installed on the machine.")
		}
		if j.Sandbox != api.SandboxInstaBox {
			return failure("Claude Code is not installed on the machine. An administrator can choose a container image that has it.")
		}
		return failure("Claude Code is not installed on the machine.")
	case "124":
		return timeLimit(j)
	case "137":
		return failure(toolName(j) + " was killed before it finished. The machine may have run out of memory.")
	}
	if e.status != "0" || !e.outcome.reported || e.outcome.Err {
		return failure(toolName(j) + " ended with an error. Check the agent's model and " + keyPlace(j) + ".")
	}
	return nil
}

// keyPlace is where a person looks for the AI key.
func keyPlace(j *agents.Job) string {
	if sandbox, ok := agents.SandboxFor(j.Sandbox); ok && !sandbox.OrgSecrets {
		return "the API key saved for " + j.Settings.Endpoint.Name
	}
	return "its key in InstaBox"
}

// finish publishes the changes. The machine is deleted once the session ends.
func (w *Worker) finish(ctx context.Context, j *agents.Job, m machine, hub *github.Client, e exit) error {
	usage := e.usage(j.Started)
	fail := func(err error) error {
		var known failure
		if !errors.As(err, &known) {
			return err
		}
		w.log(j, "failed: %s", describe(known))
		return w.report(ctx, j, agents.Report{Step: agents.StepError, Text: string(known), Usage: usage})
	}
	// The machine wrote the status, so it is quoted like everything from there.
	w.log(j, "%s ended: status=%q result=%t error=%t budget=%t", toolName(j), e.status, e.outcome.reported, e.outcome.Err, e.outcome.Budget)
	if err := e.problem(j); err != nil {
		if e.outcome.detail != "" {
			w.log(j, "the last error was %q", safeTail(e.outcome.detail, false, privateText(j)...))
		}
		w.logStderr(ctx, j, m)
		return fail(err)
	}
	changes, err := collect(ctx, m, j.Sources)
	if err != nil {
		w.log(j, "no changes: %s", describe(err))
		return fail(err)
	}
	summary := clip(e.outcome.Text, summaryText)
	if len(changes) == 0 {
		return fail(failure(strings.TrimSpace("The agent finished without changing any files.\n\n" + summary)))
	}
	if err := w.publish(ctx, j, hub, changes); err != nil {
		return fail(err)
	}
	if summary == "" {
		summary = "Finished."
	}
	return w.report(ctx, j, agents.Report{Step: agents.StepResult, Text: summary, Usage: usage})
}

// publishError may pass. Should it not, note says which of several repositories
// has no pull request and which ones have.
type publishError struct {
	err  error
	note string
}

func (e publishError) Error() string { return e.err.Error() }
func (e publishError) Unwrap() error { return e.err }

// publish opens a draft pull request in every repository that has changes. Each
// one is recorded before the next begins, so none is lost or opened twice.
func (w *Worker) publish(ctx context.Context, j *agents.Job, hub *github.Client, changes map[string][]github.Change) error {
	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	for i := range j.Sources {
		source := &j.Sources[i]
		if len(changes[source.Dir]) == 0 || source.PullURL != "" {
			continue
		}
		// A person may have stopped the session in the meantime.
		if err := w.agents.Renew(ctx, j); err != nil {
			return err
		}
		var pull github.DraftPull
		repo, err := find(linked, *source)
		if err == nil {
			pull, err = hub.PublishDraftPullFrom(ctx, repo, source.Base, source.Commit, branch(j),
				clip(j.IssueKey+" "+j.Title, 250), pullBody(j), changes[source.Dir])
		}
		if err != nil {
			w.log(j, "no pull request: %s", describe(err))
			return notPublished(j, *source, err)
		}
		// It is there now, so its link is saved even if the session just ended.
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		err = w.agents.PullOpened(record, j, source, pull.URL)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func notPublished(j *agents.Job, source agents.Source, err error) error {
	if len(j.Sources) == 1 {
		return hubError("Still could not open the pull request.", err)
	}
	what, open := "Still could not open the pull request for "+source.FullName+".", ""
	for _, s := range j.Sources {
		if s.PullURL != "" {
			open += "\n" + s.FullName + ": " + s.PullURL
		}
	}
	if open != "" {
		open = "\n\nThese draft pull requests are already open:" + open
	}
	err = hubError(what, err)
	var known failure
	if errors.As(err, &known) {
		return known + failure(open)
	}
	return publishError{err, what + open}
}

// branch contains the issue key, which links the branch and its pull request
// to the issue. A second attempt must not build on the first one's branch.
func branch(j *agents.Job) string {
	name := j.IssueKey + "-agent-" + j.SessionID[:8]
	if j.Attempt > 1 {
		name += "-" + strconv.Itoa(j.Attempt)
	}
	return name
}

// The agent's own words stay in Still: on GitHub they could mention people or
// close issues.
func pullBody(j *agents.Job) string {
	return "Made by an AI agent for " + j.IssueKey + ", delegated in Still.\n\nReview every change before you merge it. Nobody has checked this code yet."
}

// collect returns the changes by the folder of their repository.
func collect(ctx context.Context, m machine, sources []agents.Source) (map[string][]github.Change, error) {
	out, err := m.run(ctx, "collect", collectScript, 5*time.Minute, map[string]string{
		"MAX_FILES": strconv.Itoa(maxFiles), "REPOS": folders(sources)})
	if errors.Is(err, errCommand) {
		return nil, errChanges
	}
	if err != nil {
		return nil, err
	}
	kind, count, _ := strings.Cut(strings.TrimSpace(out), " ")
	n, err := strconv.ParseInt(count, 10, 64)
	switch {
	case err != nil:
		return nil, errChanges
	case kind == "count":
		return nil, failure(fmt.Sprintf("The agent changed %d files, more than the limit of %d. Still did not open a pull request.", n, maxFiles))
	case n > maxChangeBytes:
		return nil, errTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	archive, err := m.box.DownloadFile(ctx, m.id, m.dir+"/out.tar")
	if err != nil {
		return nil, machineError(ctx, m.box, m.id, err)
	}
	dirs := make([]string, len(sources))
	for i, s := range sources {
		dirs[i] = s.Dir
	}
	return readChanges(archive, dirs...)
}
