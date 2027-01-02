package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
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

	maxRepositories = agents.MaxRepositories
	// All archives of a session together. GitHub's own limit is for each one.
	maxArchiveBytes = 2 * github.MaxTarballBytes
)

type limitKind string

const (
	limitNone        limitKind = ""
	limitTime        limitKind = "time"
	limitCost        limitKind = "cost"
	limitCostUnknown limitKind = "cost_unknown"
)

func (w *Worker) sessionTokenTTL(j *agents.Job) time.Duration {
	return min(max(2*runLimit(j)+w.o.WrapUpTimeout+30*time.Minute, 2*time.Hour), 25*time.Hour)
}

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
			var merged reviewAlreadyMerged
			if errors.As(err, &merged) {
				if err := w.report(ctx, j, agents.Report{Step: agents.StepStart, Text: merged.summary}); err != nil {
					return err
				}
				return w.agents.CompleteReview(ctx, j.SessionID, j.Attempt, agents.Report{
					Step: agents.StepResult, Lease: j.Lease, Text: merged.summary,
				}, api.AgentReviewApproved, merged.summary)
			}
			return err
		}
	} else {
		markContinued(j)
	}
	m := machine{box: box, id: j.MachineID, dir: box.WorkDir() + "/" + j.SessionID}
	if err := awake(ctx, box, m.id); err != nil {
		if errors.As(err, new(fullError)) && timeLeft(j) <= 0 {
			return failure(sandbox.Label + " paused the machine and could not wake it before the agent's time limit. Check the machines and limits in " + sandbox.Label + ", then delegate the issue again.")
		}
		return err
	}
	var done exit
	var priorIn, priorOut int64
	var priorCostUSD float64
	notifiedRateLimit := false
	for retry := 0; ; retry++ {
		var err error
		done, err = w.follow(ctx, j, m, hub)
		if err != nil {
			return err
		}
		if !done.pi {
			done.in = bounded(done.in + priorIn)
			done.out = bounded(done.out + priorOut)
			done.outcome.in = bounded(done.outcome.in + priorIn)
			done.outcome.out = bounded(done.outcome.out + priorOut)
			done.outcome.CostUSD = min(done.outcome.CostUSD+priorCostUSD, maxCostUSD)
		}
		msg, limited := done.rateLimited(j)
		if !limited {
			break
		}
		if retry >= w.o.maxRateLimitRetries {
			w.log(j, "provider rate limit persisted after %d retries", retry)
			done.rateLimitExhausted = true
			break
		}
		wait := w.rateLimitWait(retry, msg)
		if left := timeLeft(j); left <= wait {
			done.status = "124"
			break
		}
		w.log(j, "provider rate-limited (retry %d/%d), waiting %s", retry+1, w.o.maxRateLimitRetries, wait)
		if !notifiedRateLimit {
			_ = w.report(ctx, j, agents.Report{
				Step:  agents.StepNote,
				Text:  "The model provider is temporarily rate-limiting requests (HTTP 429). Waiting to retry automatically.",
				Usage: done.usage(j.Started),
			})
			notifiedRateLimit = true
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
		if !done.pi {
			priorIn, priorOut = max(done.in, done.outcome.in), max(done.out, done.outcome.out)
			priorCostUSD = done.outcome.CostUSD
		}
		j.LogOffset = done.offset
		if err := w.relaunch(ctx, j, m, done); err != nil {
			return err
		}
	}
	return w.finish(ctx, j, m, hub, done)
}

func markContinued(j *agents.Job) {
	fresh := branch(j)
	for i := range j.Sources {
		if j.Sources[i].Branch == "" {
			j.Sources[i].Branch = fresh
		}
		j.Sources[i].Continued = j.Sources[i].Branch != fresh
		describeBase(j, &j.Sources[i])
	}
}

// unmergedBranches are the branches in this repository on which the blockers'
// work is, unless the project says that the blockers are done. The keys of the
// issues have the same order.
func unmergedBranches(j *agents.Job, repository int64) (branches []agents.BlockerBranch, keys []string) {
	for _, blocker := range j.Blockers {
		eligible := (j.BlockerMode == api.AutoPickupBlockerSessionDone && !blocker.Done) ||
			(blocker.Done && blocker.ReviewApprovedUnmerged)
		if !eligible {
			continue
		}
		for _, b := range blocker.Branches {
			if b.Repository == repository {
				branches, keys = append(branches, b), append(keys, blocker.Key)
			}
		}
	}
	return branches, keys
}

// describeBase fills in what is not stored about the code that was chosen: whose
// branch it starts from, or which ones it lacks.
func describeBase(j *agents.Job, source *agents.Source) {
	source.StackedOnKey, source.MultipleUnmergedBlockers = "", nil
	// The blocker may be done by now. The code still started from its branch.
	for _, blocker := range j.Blockers {
		for _, b := range blocker.Branches {
			if b.Repository == source.Repository && b.Branch == source.Base {
				source.StackedOnKey = blocker.Key
				return
			}
		}
	}
	branches, keys := unmergedBranches(j, source.Repository)
	if source.Continued || len(branches) < 2 {
		return
	}
	for i, b := range branches {
		source.MultipleUnmergedBlockers = append(source.MultipleUnmergedBlockers, fmt.Sprintf("%s on %s (%s)", keys[i], b.Branch, b.PullURL))
	}
}

// chooseBase decides which code a new session starts from in one repository. An
// earlier session's open branch on the same issue comes first. After that comes
// the open branch of the only unmerged blocker, if the project lets agents build
// on those. Otherwise source keeps the project's base branch and its commit.
// Still never merges branches, so it does not choose between several blockers.
func chooseBase(ctx context.Context, j *agents.Job, hub *github.Client, repo github.Repo, source *agents.Source, prior agents.PriorBranch) error {
	open := func(branch string) (string, error) {
		commit, ok, err := hub.ContinuationBranch(ctx, repo, branch)
		if err != nil {
			return "", hubError("Still could not check "+repo.FullName+" at "+branch+".", err)
		}
		if !ok {
			return "", nil
		}
		return commit, nil
	}
	if prior.Branch != "" && prior.Branch != source.Base {
		commit, err := open(prior.Branch)
		if err != nil {
			return err
		}
		if commit != "" {
			source.Commit, source.Branch, source.Continued = commit, prior.Branch, true
			if prior.PullURL != "" {
				source.PullURL = prior.PullURL
			}
			if prior.StackedBase != "" && prior.StackedBase != prior.Branch {
				if commit, err = open(prior.StackedBase); err != nil {
					return err
				}
				if commit != "" {
					source.Base = prior.StackedBase
				}
			}
			return nil
		}
	}
	if branches, _ := unmergedBranches(j, source.Repository); len(branches) == 1 && branches[0].Branch != source.Base {
		commit, err := open(branches[0].Branch)
		if err != nil {
			return err
		}
		if commit != "" {
			source.Base, source.Commit = branches[0].Branch, commit
		}
	}
	return nil
}

type reviewAlreadyMerged struct{ summary string }

func (e reviewAlreadyMerged) Error() string { return e.summary }

func (w *Worker) startReview(ctx context.Context, j *agents.Job, linked []github.LinkedRepo, hub *github.Client) ([]agents.Source, error) {
	sources, err := choose(linked)
	if err != nil {
		return nil, err
	}
	byRepo := make(map[int64]agents.ReviewRepo, len(j.ReviewRepos))
	for _, r := range j.ReviewRepos {
		byRepo[r.Repository] = r
	}
	type reviewTarget struct {
		rr     agents.ReviewRepo
		has    bool
		num    int64
		merged bool
	}
	targets := make([]reviewTarget, len(sources))
	totalPRs, mergedPRs := 0, 0
	for i := range sources {
		source := &sources[i]
		repo, err := find(linked, *source)
		if err != nil {
			return nil, err
		}
		rr, ok := byRepo[source.Repository]
		if !ok || rr.Branch == "" || rr.PullURL == "" {
			continue
		}
		totalPRs++
		target := reviewTarget{rr: rr, has: true}
		if num, ok := github.PullNumberFromURL(rr.PullURL); ok {
			target.num = num
			merged, err := hub.PullMerged(ctx, repo.Repo, num)
			if err == nil && merged {
				target.merged = true
				mergedPRs++
			}
		}
		targets[i] = target
	}
	if totalPRs > 0 && mergedPRs == totalPRs {
		return nil, reviewAlreadyMerged{summary: "The pull request was already merged."}
	}
	foundPR := false
	for i := range sources {
		source := &sources[i]
		repo, err := find(linked, *source)
		if err != nil {
			return nil, err
		}
		target := targets[i]
		if target.has {
			if target.merged {
				base := target.rr.Base
				if base == "" {
					base = repo.BaseBranch
				}
				commit, err := hub.PublishBase(ctx, repo.Repo, base)
				if err != nil {
					return nil, hubError("Still could not read "+repo.FullName+" at "+base+".", err)
				}
				source.Base, source.Branch, source.Commit = base, base, commit
				continue
			}
			commit, err := hub.PublishBase(ctx, repo.Repo, target.rr.Branch)
			if err != nil {
				var ge *github.Error
				if errors.As(err, &ge) && ge.Code == "not_found" && target.num > 0 {
					merged, mergeErr := hub.PullMerged(ctx, repo.Repo, target.num)
					if mergeErr == nil && merged {
						mergedPRs++
						base := target.rr.Base
						if base == "" {
							base = repo.BaseBranch
						}
						commit, err = hub.PublishBase(ctx, repo.Repo, base)
						if err != nil {
							return nil, hubError("Still could not read "+repo.FullName+" at "+base+".", err)
						}
						source.Base, source.Branch, source.Commit = base, base, commit
						continue
					}
				}
				return nil, hubError("Still could not read "+repo.FullName+" at "+target.rr.Branch+".", err)
			}
			source.Base = target.rr.Base
			if source.Base == "" {
				source.Base = repo.BaseBranch
			}
			source.Branch = target.rr.Branch
			source.Commit = commit
			source.PullURL = target.rr.PullURL
			foundPR = true
			continue
		}
		commit, err := hub.PublishBase(ctx, repo.Repo, source.Base)
		if err != nil {
			return nil, hubError("Still could not read "+repo.FullName+" at "+source.Base+".", err)
		}
		source.Commit = commit
		source.Branch = source.Base
	}
	if !foundPR {
		if mergedPRs > 0 {
			return nil, reviewAlreadyMerged{summary: "The pull request was already merged."}
		}
		return nil, failure("No open pull request from a worker session was found to review.")
	}
	return sources, nil
}

// start finds the code first: a machine costs money, a missing repository or
// permission does not. An attempt that already chose its code keeps it, however
// often it has to ask for a machine.
func (w *Worker) start(ctx context.Context, j *agents.Job, box Backend, hub *github.Client) error {
	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	freshSources := len(j.Sources) == 0
	if !freshSources {
		markContinued(j)
	}
	sources := j.Sources
	if j.Role == api.AgentSessionRoleReview {
		if freshSources {
			sources, err = w.startReview(ctx, j, linked, hub)
			if err != nil {
				return err
			}
		}
	} else {
		var priorBranches map[int64]agents.PriorBranch
		var descBranches map[string]string
		if freshSources {
			if sources, err = choose(linked); err != nil {
				return err
			}
			if j.IssueID != "" {
				if priorBranches, err = w.agents.PriorBranches(ctx, j.ProjectID, j.IssueID, j.SessionID); err != nil {
					return err
				}
			}
			descBranches = agents.ParseHandoffBranches(j.Description)
		}
		for i := range sources {
			source := &sources[i]
			repo, err := find(linked, *source)
			if err != nil {
				return err
			}
			base := source.Base
			if source.StackedOnKey != "" {
				base = repo.BaseBranch // The blocker's branch may be merged and gone by now.
			}
			commit, err := hub.PublishBase(ctx, repo.Repo, base)
			if err != nil {
				return hubError("Still could not read "+repo.FullName+" at "+base+".", err)
			}
			if source.Commit == "" {
				source.Commit = commit
			}
			if freshSources {
				prior := priorBranches[source.Repository]
				if prior.Branch == "" {
					prior.Branch = descBranches[strings.ToLower(source.FullName)]
				}
				if prior.Branch == "" && len(sources) == 1 {
					prior.Branch = descBranches[""]
				}
				if err := chooseBase(ctx, j, hub, repo.Repo, source, prior); err != nil {
					return err
				}
			}
			if source.Branch == "" {
				source.Branch = branch(j)
			}
			describeBase(j, source)
		}
	}
	if freshSources {
		if err := w.agents.SetSources(ctx, j, sources); err != nil {
			return err
		}
	}
	id, open, err := w.machineFor(ctx, box, j)
	if err != nil {
		return err
	}
	startNote := started(j.Sources)
	if j.Role == api.AgentSessionRoleReview {
		startNote = startedReview(j.Sources)
	}
	err = w.report(ctx, j, agents.Report{Step: agents.StepStart, MachineID: id, StillOpen: open, Text: startNote})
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
func find(linked []github.LinkedRepo, source agents.Source) (github.LinkedRepo, error) {
	for _, r := range linked {
		if r.ExternalID == source.Repository {
			return r, nil
		}
	}
	return github.LinkedRepo{}, failure("The GitHub repository " + source.FullName + " is no longer linked to this project.")
}

func started(sources []agents.Source) string {
	list, lacks := make([]string, len(sources)), ""
	for i, s := range sources {
		switch {
		case s.Continued && s.Branch != "":
			list[i] = fmt.Sprintf("%s continuing %s (%.7s)", s.FullName, s.Branch, s.Commit)
		case s.StackedOnKey != "":
			list[i] = fmt.Sprintf("%s stacked on %s (%s, %.7s)", s.FullName, s.StackedOnKey, s.Base, s.Commit)
		default:
			list[i] = fmt.Sprintf("%s at %s (%.7s)", s.FullName, s.Base, s.Commit)
		}
		if len(s.MultipleUnmergedBlockers) > 0 {
			lacks += fmt.Sprintf("\n\nSeveral blockers of this issue have unmerged work in %s, which this copy does not contain: %s. Merge them, or expect to adapt the result.",
				s.FullName, strings.Join(s.MultipleUnmergedBlockers, ", "))
		}
	}
	if len(list) == 1 {
		return "Started a clean machine for " + list[0] + "." + lacks
	}
	return fmt.Sprintf("Started a clean machine with %d repositories: %s.", len(list), strings.Join(list, ", ")) + lacks
}

func startedReview(sources []agents.Source) string {
	var parts []string
	for _, s := range sources {
		if s.PullURL != "" {
			parts = append(parts, fmt.Sprintf("%s branch %s (%.7s)", s.FullName, s.Branch, s.Commit))
		}
	}
	if len(parts) == 0 {
		return started(sources)
	}
	return "Started a clean machine to review " + strings.Join(parts, ", ") + "."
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

func sourceBranch(j *agents.Job, source agents.Source) string {
	if source.Branch != "" {
		return source.Branch
	}
	return branch(j)
}

func setupBranchesEnv(j *agents.Job) map[string]string {
	env := map[string]string{"REPOS": folders(j.Sources)}
	if len(j.Sources) == 1 {
		env["BRANCH"] = sourceBranch(j, j.Sources[0])
		return env
	}
	branches := make([]string, len(j.Sources))
	for i, s := range j.Sources {
		branches[i] = sourceBranch(j, s)
	}
	env["BRANCHES"] = strings.Join(branches, " ")
	return env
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
		archive, err := hub.DownloadTarball(ctx, repo.Repo, source.Commit)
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
	var promptBytes []byte
	if j.Role == api.AgentSessionRoleReview {
		diffPaths := map[string]string{}
		for _, source := range j.Sources {
			if source.PullURL == "" {
				continue
			}
			num, ok := github.PullNumberFromURL(source.PullURL)
			if !ok {
				continue
			}
			repo, err := find(linked, source)
			if err != nil {
				return err
			}
			diff, err := hub.PullDiff(ctx, repo.Repo, num)
			if err != nil {
				w.log(j, "could not fetch PR diff for %s#%d: %s", repo.FullName, num, describe(err))
				continue
			}
			name := "pr-diff.patch"
			if several {
				name = "pr-diff-" + source.Dir + ".patch"
			}
			if err := m.upload(ctx, name, []byte(diff)); err != nil {
				return err
			}
			diffPaths[source.FullName] = m.dir + "/" + name
		}
		promptBytes = reviewPrompt(j, w.o.MCPOrigin != "", diffPaths)
	} else {
		promptBytes = promptWithOptions(j, w.o.MCPOrigin != "")
	}
	if err := m.upload(ctx, "prompt.md", promptBytes); err != nil {
		return err
	}
	if err := m.upload(ctx, "run.sh", runScript); err != nil {
		return err
	}
	_, err = m.run(ctx, "setup", setupScript, 9*time.Minute, setupBranchesEnv(j))
	if errors.Is(err, errCommand) {
		w.log(j, "%s", describe(err))
		if several {
			return failure("The machine could not unpack the repositories.")
		}
		return failure("The machine could not unpack the repository.")
	}
	return err
}

func (w *Worker) mcpEnv(ctx context.Context, j *agents.Job, ttl time.Duration) (map[string]string, error) {
	if w.o.MCPOrigin == "" {
		return nil, nil
	}
	url := mcpURL(w.o.MCPOrigin)
	if url == "" {
		return nil, nil
	}
	token := mcpPlaceholder
	if !mcpUsesVault(j.Sandbox, w.o.MCPOrigin, j.Settings.Endpoint.Host()) {
		var err error
		token, err = w.agents.MintSessionToken(ctx, j.SessionID, ttl)
		if err != nil {
			return nil, err
		}
	}
	return map[string]string{"STILL_MCP_URL": url, "STILL_MCP_TOKEN": token}, nil
}

func (w *Worker) launchEnv(ctx context.Context, j *agents.Job, maxSeconds int, maxUSD float64) (map[string]string, error) {
	env := map[string]string{
		"TOOL":        string(j.Settings.Tool),
		"KEY_NAME":    keyName(j),
		"MODEL":       j.Settings.Model,
		"MAX_SECONDS": strconv.Itoa(max(maxSeconds, 1)),
		"KEY_WAIT":    strconv.Itoa(int(w.o.keyWait.Seconds())),
		"MAX_USD":     fmt.Sprintf("%.2f", max(maxUSD, 0.01)),
	}
	if mcpVars, err := w.mcpEnv(ctx, j, w.sessionTokenTTL(j)); err != nil {
		return nil, err
	} else {
		for k, v := range mcpVars {
			env[k] = v
		}
	}
	if j.Settings.Tool == api.AgentToolPi {
		settings := j.Settings
		settings.KeyName = keyName(j)
		models, err := piModels(settings)
		if err != nil {
			return nil, err
		}
		env["PI_PACKAGE"], env["PROVIDER"], env["PI_MODELS"] = piPackage, piProvider, models
	}
	return env, nil
}

func (w *Worker) launch(ctx context.Context, j *agents.Job, m machine) error {
	env, err := w.launchEnv(ctx, j, int(runLimit(j).Seconds()), float64(j.Settings.MaxCostCents)/100)
	if err != nil {
		return err
	}
	_, err = m.run(ctx, "launch", launchScript, time.Minute, env)
	return err
}

func (w *Worker) relaunch(ctx context.Context, j *agents.Job, m machine, prev exit) error {
	remainingSeconds := int(min(max(timeLeft(j), time.Second), runLimit(j)).Seconds())
	remainingUSD := float64(j.Settings.MaxCostCents)/100 - prev.outcome.CostUSD
	env, err := w.launchEnv(ctx, j, remainingSeconds, remainingUSD)
	if err != nil {
		return err
	}
	if prev.worked {
		if err := m.upload(ctx, "retry_prompt.md", []byte("The previous model request hit a temporary rate limit (HTTP 429). Continue your task from where you left off.\n")); err != nil {
			return err
		}
		env["RETRY_CONTINUE"] = "1"
		if prev.sessionID != "" {
			env["CLAUDE_RESUME_ID"] = prev.sessionID
		}
	} else {
		env["RETRY_FRESH"] = "1"
	}
	_, err = m.run(ctx, "relaunch", relaunchScript, time.Minute, env)
	return err
}

// exit is how the tool ended: its exit code, or a word from run.sh.
type exit struct {
	status             string
	offset             int64
	rateLimitExhausted bool
	progress
}

// stopTool sends SIGTERM to the running coding tool and waits briefly for it to
// write status so wrap-up or change collection never races with it.
func (w *Worker) stopTool(ctx context.Context, j *agents.Job, m machine, why string) {
	if _, err := m.run(ctx, "kill", killScript, 20*time.Second, nil); err != nil {
		w.log(j, "%s could not be stopped (%s): %s", toolName(j), why, describe(err))
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, _, err := peek(ctx, m, 0)
		if err != nil || strings.HasPrefix(state, "exited ") || state == "gone" {
			return
		}
		if sleep(ctx, min(w.o.poll, 200*time.Millisecond)) != nil {
			return
		}
	}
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
			w.stopTool(ctx, j, m, "time limit")
			out.status, out.offset = "124", offset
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
			if out.outcome.Err {
				out.outcome.Err = false
				out.outcome.reported = false
				out.outcome.detail = ""
				out.outcome.Text = ""
			}
			out.feed(log[old:whole])
		} else {
			out.feed(log[:whole])
		}
		offset += int64(whole)
		// Pi has no cost limit, and without the cost Still cannot tell when it is
		// reached. Stop the process before running wrap-up or collecting changes.
		if over := out.overspent(j); out.pi && !exited && (over || out.outcome.CostUnknown) {
			w.stopTool(ctx, j, m, "cost limit")
			out.status, out.offset, out.outcome.Budget = "cost-limit", offset, over
			return out, nil
		}
		if len(log) == logChunk {
			continue
		}
		if exited {
			out.status, out.offset = status, offset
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
	return peekWithScript(ctx, m, "peek", peekScript, offset)
}

func peekWithScript(ctx context.Context, m machine, name, script string, offset int64) (string, []byte, error) {
	text, err := m.run(ctx, name, script, time.Minute, map[string]string{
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

func (e exit) limit(j *agents.Job) limitKind {
	if e.outcome.Budget || e.overspent(j) {
		return limitCost
	}
	if e.outcome.CostUnknown {
		return limitCostUnknown
	}
	if e.status == "124" {
		return limitTime
	}
	return limitNone
}

func limitPhrase(j *agents.Job, kind limitKind) string {
	switch kind {
	case limitTime:
		return fmt.Sprintf("time limit of %s", plural(int(runLimit(j).Minutes()), "minute", "minutes"))
	case limitCost:
		return fmt.Sprintf("cost limit of $%.2f", float64(j.Settings.MaxCostCents)/100)
	case limitCostUnknown:
		return "cost limit check (Pi did not report token usage)"
	default:
		return "execution limit"
	}
}

var (
	rateLimitCodePattern  = regexp.MustCompile(`\b(?:429|529)\b`)
	retryAfterHintPattern = regexp.MustCompile(`(?i)(?:retry[-_ ]?after["']?\s*[:=]?\s*|try again in\s+)(\d+)\s*(ms|s|sec|secs|second|seconds|m|min|mins|minute|minutes)?`)
)

func isRateLimitMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	for _, nonTransient := range []string{
		"insufficient_quota",
		"billing",
		"credit balance",
		"out of credits",
		"payment_required",
		"invalid_api_key",
		"account_deactivated",
	} {
		if strings.Contains(lower, nonTransient) {
			return false
		}
	}
	if rateLimitCodePattern.MatchString(lower) {
		return true
	}
	for _, phrase := range []string{
		"rate_limit_error",
		"rate limit",
		"ratelimit",
		"concurrency_limit",
		"concurrent request",
		"1 request at a time",
		"too many requests",
		"overloaded_error",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func parseRetryAfterHint(msg string) time.Duration {
	m := retryAfterHintPattern.FindStringSubmatch(msg)
	if len(m) < 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0
	}
	var d time.Duration
	switch strings.ToLower(m[2]) {
	case "ms":
		d = time.Duration(n) * time.Millisecond
	case "m", "min", "mins", "minute", "minutes":
		d = time.Duration(n) * time.Minute
	default:
		d = time.Duration(n) * time.Second
	}
	return min(max(d, 5*time.Second), 5*time.Minute)
}

func (e exit) rateLimited(j *agents.Job) (string, bool) {
	if e.limit(j) != limitNone {
		return "", false
	}
	switch e.status {
	case "no-key", "no-tool", "127", "137", "124":
		return "", false
	}
	if e.status == "0" && e.outcome.reported && !e.outcome.Err {
		return "", false
	}
	for _, msg := range []string{e.outcome.detail, e.outcome.Text} {
		if isRateLimitMessage(msg) {
			return msg, true
		}
	}
	return "", false
}

func (w *Worker) rateLimitWait(attempt int, msg string) time.Duration {
	base := w.o.rateLimitBackoff
	capWait := 2 * time.Minute
	if base < time.Second {
		capWait = 8 * base
	}
	wait := min(base<<min(attempt, 3), capWait)
	if base >= time.Second {
		if hint := parseRetryAfterHint(msg); hint > wait {
			wait = hint
		}
	}
	return wait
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
	if e.rateLimitExhausted {
		return failure("The model provider kept rate-limiting requests (HTTP 429) after several retries. Try again once other requests on this key finish.")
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

func wrapUpCostCents(j *agents.Job) int {
	return min(max(15, j.Settings.MaxCostCents/10), 50)
}

func wrapUpPrompt(j *agents.Job, kind limitKind, hasMCP bool) []byte {
	var b strings.Builder
	reason := "time limit"
	if kind == limitCost {
		reason = "cost limit"
	}
	fmt.Fprintf(&b, "You have reached this session's %s (%s).\n\n", reason, limitPhrase(j, kind))
	b.WriteString("STOP editing code immediately. Do not modify any repository files.\n\n")
	if len(j.Sources) > 0 {
		b.WriteString("Git branch(es) for this session:\n")
		for _, s := range j.Sources {
			fmt.Fprintf(&b, "- %s -> `%s` (base `%s`)\n", s.FullName, sourceBranch(j, s), s.Base)
		}
		b.WriteByte('\n')
	}
	if hasMCP {
		fmt.Fprintf(&b, "Use the `still` MCP server right now:\n1. Call `get_issue` for `%s` to read the latest description and `bodyVersion`.\n2. Call `update_issue` for `%s` with `expectedBodyVersion` and the updated Markdown description, preserving all existing ticket description text, and adding or updating a `## Agent handoff` section with:\n", j.IssueKey, j.IssueKey)
		b.WriteString("   - **Branch(es)**: the exact `owner/repo` -> `branch-name` listed above\n")
		b.WriteString("   - **What's done**: concise bullets of completed work, files touched, and test results\n")
		b.WriteString("   - **What's left**: concise bullets of remaining tasks and exact next steps so the next loop can resume immediately\n\n")
	} else {
		b.WriteString("Still MCP is not available in this sandbox. Respond directly with a concise handoff containing:\n")
		b.WriteString("- **What's done**: completed work, files touched, and test results\n")
		b.WriteString("- **What's left**: remaining tasks and exact next steps so the next loop can resume immediately\n\n")
	}
	b.WriteString("Still will automatically push all local workspace changes to GitHub on the branch(es) above immediately after this wrap-up turn. End with a short summary of what's done and what's left.\n")
	return []byte(b.String())
}

func (w *Worker) runWrapUp(ctx context.Context, j *agents.Job, m machine, main exit, kind limitKind) progress {
	wp := progress{pi: main.pi}
	state, initialLog, err := peekWithScript(ctx, m, "wrapup-peek", wrapupPeekScript, 0)
	if err != nil {
		w.log(j, "wrap-up check failed: %s", describe(err))
		return wp
	}
	if state == "absent" {
		note := "Time limit reached. Asking agent to write handoff to the ticket description..."
		if kind == limitCost {
			note = "Cost limit reached. Asking agent to write handoff to the ticket description..."
		}
		_ = w.report(ctx, j, agents.Report{Step: agents.StepNote, Text: note, Usage: main.usage(j.Started)})
		if err := m.upload(ctx, "wrapup.md", wrapUpPrompt(j, kind, w.o.MCPOrigin != "")); err != nil {
			w.log(j, "wrap-up prompt upload failed: %s", describe(err))
			return wp
		}
		if err := m.upload(ctx, "wrapup.sh", wrapupScript); err != nil {
			w.log(j, "wrap-up script upload failed: %s", describe(err))
			return wp
		}
		wrapSeconds := max(int(w.o.WrapUpTimeout.Seconds()), 1)
		env := map[string]string{
			"TOOL":           string(j.Settings.Tool),
			"KEY_NAME":       keyName(j),
			"MODEL":          j.Settings.Model,
			"WRAPUP_SECONDS": strconv.Itoa(wrapSeconds),
			"WRAPUP_USD":     fmt.Sprintf("%.2f", float64(wrapUpCostCents(j))/100),
		}
		if main.sessionID != "" {
			env["CLAUDE_SESSION_ID"] = main.sessionID
		}
		if mcpVars, err := w.mcpEnv(ctx, j, max(w.o.WrapUpTimeout+15*time.Minute, 30*time.Minute)); err == nil {
			for k, v := range mcpVars {
				env[k] = v
			}
		} else {
			w.log(j, "wrap-up MCP token mint failed: %s", describe(err))
		}
		if j.Settings.Tool == api.AgentToolPi {
			settings := j.Settings
			settings.KeyName = keyName(j)
			if models, err := piModels(settings); err == nil {
				env["PROVIDER"], env["PI_MODELS"] = piProvider, models
			}
		}
		if _, err := m.run(ctx, "wrapup-launch", wrapupLaunchScript, 30*time.Second, env); err != nil {
			w.log(j, "wrap-up launch failed: %s", describe(err))
			return wp
		}
	}

	var offset int64
	if len(initialLog) > 0 && state != "absent" {
		whole := bytes.LastIndexByte(initialLog, '\n') + 1
		if strings.HasPrefix(state, "exited ") {
			whole = len(initialLog)
		}
		wp.feed(initialLog[:whole])
		offset = int64(whole)
		if strings.HasPrefix(state, "exited ") && len(initialLog) < logChunk {
			return wp
		}
	}

	deadline := time.Now().Add(w.o.WrapUpTimeout + 10*time.Second)
	budgetCents := float64(wrapUpCostCents(j))
	var gone time.Time
	for {
		state, log, err := peekWithScript(ctx, m, "wrapup-peek", wrapupPeekScript, offset)
		if err != nil {
			w.log(j, "wrap-up poll failed: %s", describe(err))
			return wp
		}
		_, exited := strings.CutPrefix(state, "exited ")
		whole := bytes.LastIndexByte(log, '\n') + 1
		if len(log) == logChunk && whole == 0 || len(log) < logChunk && exited {
			whole = len(log)
		}
		if whole > 0 {
			wp.feed(log[:whole])
			offset += int64(whole)
		}
		if len(log) == logChunk {
			continue
		}
		if exited {
			return wp
		}
		if wp.pi && wp.outcome.CostUSD*100 > budgetCents {
			_, _ = m.run(ctx, "wrapup-kill", wrapupKillScript, 15*time.Second, nil)
			return wp
		}
		if time.Now().After(deadline) {
			_, _ = m.run(ctx, "wrapup-kill", wrapupKillScript, 15*time.Second, nil)
			return wp
		}
		if state == "running" {
			gone = time.Time{}
		} else {
			if gone.IsZero() {
				gone = time.Now()
			} else if time.Since(gone) > min(w.o.silence, 5*time.Second) {
				return wp
			}
		}
		if sleep(ctx, min(w.o.poll, 500*time.Millisecond)) != nil {
			return wp
		}
	}
}

func combinedUsage(main, wrap progress, started time.Time) *agents.Usage {
	mainIn, mainOut := main.in, main.out
	if main.outcome.reported {
		mainIn, mainOut = max(mainIn, main.outcome.in), max(mainOut, main.outcome.out)
	}
	wrapIn, wrapOut := wrap.in, wrap.out
	if wrap.outcome.reported {
		wrapIn, wrapOut = max(wrapIn, wrap.outcome.in), max(wrapOut, wrap.outcome.out)
	}
	totalCost := main.outcome.CostUSD + wrap.outcome.CostUSD
	return &agents.Usage{
		InputTokens:   bounded(mainIn + wrapIn),
		OutputTokens:  bounded(mainOut + wrapOut),
		CostCents:     int(math.Ceil(totalCost*100 - 1e-6)),
		ActiveSeconds: int(min(max(time.Since(started), 0), 48*time.Hour).Seconds()),
	}
}

func (w *Worker) finishLimit(ctx context.Context, j *agents.Job, m machine, hub *github.Client, e exit, kind limitKind) error {
	beforeVersion, _ := w.agents.IssueBodyVersion(ctx, j.ProjectID, j.IssueID)

	var wp progress
	if kind == limitTime || kind == limitCost {
		wp = w.runWrapUp(ctx, j, m, e, kind)
	}
	usage := combinedUsage(e.progress, wp, j.Started)

	// Collect and push any workspace changes so work is never lost on a limit hit.
	changes, skippedWorkflows, collectErr := collect(ctx, m, j.Sources)
	changedFiles := map[string][]string{}
	var publishNote string
	if collectErr != nil {
		w.log(j, "no changes on limit hit: %s", describe(collectErr))
		var known failure
		if errors.As(collectErr, &known) {
			publishNote = string(known)
		}
	} else if len(changes) > 0 {
		for _, s := range j.Sources {
			for _, ch := range changes[s.Dir] {
				changedFiles[s.FullName] = append(changedFiles[s.FullName], ch.Path)
			}
		}
		if err := w.publish(ctx, j, hub, changes, skippedWorkflows); err != nil {
			var known failure
			if !errors.As(err, &known) {
				return err
			}
			publishNote = string(known)
		}
	}

	// Build runner-side handoff safety net input.
	branches := make([]agents.HandoffBranch, 0, len(j.Sources))
	var pushedParts []string
	for _, s := range j.Sources {
		br := sourceBranch(j, s)
		pushed := len(changes[s.Dir]) > 0 && s.PullURL != ""
		branches = append(branches, agents.HandoffBranch{
			Repository: s.FullName,
			Branch:     br,
			PullURL:    s.PullURL,
			Pushed:     pushed,
		})
		if pushed {
			if len(j.Sources) == 1 {
				pushedParts = append(pushedParts, fmt.Sprintf("branch %s (%s)", br, s.PullURL))
			} else {
				pushedParts = append(pushedParts, fmt.Sprintf("%s on branch %s (%s)", s.FullName, br, s.PullURL))
			}
		}
	}
	agentSummary := clip(wp.outcome.Text, summaryText)
	if agentSummary == "" {
		agentSummary = clip(wp.text, summaryText)
	}
	if agentSummary == "" {
		agentSummary = clip(e.text, summaryText)
	}
	handoffSaved, handoffErr := w.agents.EnsureHandoffDescription(ctx, j.SessionID, agents.HandoffInput{
		LimitReason:       string(kind),
		LimitMessage:      limitPhrase(j, kind),
		BeforeBodyVersion: beforeVersion,
		Branches:          branches,
		AgentSummary:      agentSummary,
		ChangedFiles:      changedFiles,
	})
	if handoffErr != nil {
		w.log(j, "ticket handoff update failed: %s", describe(handoffErr))
	}

	_ = w.agents.RevokeSessionTokens(ctx, j.SessionID)

	baseErr := e.problem(j)
	var parts []string
	if baseErr != nil {
		parts = append(parts, baseErr.Error())
	}
	if len(pushedParts) > 0 {
		parts = append(parts, "Pushed work to "+strings.Join(pushedParts, ", ")+".")
	} else if publishNote != "" {
		parts = append(parts, publishNote)
	}
	if note := skippedWorkflowNote(j.Sources, skippedWorkflows); note != "" {
		parts = append(parts, note)
	}
	if handoffSaved {
		parts = append(parts, "Updated the ticket description with a handoff for the next loop.")
	}
	msg := strings.Join(parts, " ")
	w.log(j, "limit reached: %s", describe(failure(msg)))
	return w.report(ctx, j, agents.Report{Step: agents.StepError, Text: msg, Usage: usage})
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
	if j.Role == api.AgentSessionRoleReview {
		if err := e.problem(j); err != nil {
			if e.outcome.detail != "" {
				w.log(j, "the last error was %q", safeTail(e.outcome.detail, false, privateText(j)...))
			}
			w.logStderr(ctx, j, m)
			return fail(err)
		}
		return w.finishReview(ctx, j, hub, e, usage)
	}
	if kind := e.limit(j); kind != limitNone {
		if e.outcome.detail != "" {
			w.log(j, "the last error was %q", safeTail(e.outcome.detail, false, privateText(j)...))
		}
		return w.finishLimit(ctx, j, m, hub, e, kind)
	}
	if err := e.problem(j); err != nil {
		if e.outcome.detail != "" {
			w.log(j, "the last error was %q", safeTail(e.outcome.detail, false, privateText(j)...))
		}
		w.logStderr(ctx, j, m)
		return fail(err)
	}
	raw := strings.TrimSpace(e.outcome.Text)
	if raw == "" {
		raw = strings.TrimSpace(e.text)
	}
	changes, skippedWorkflows, err := collect(ctx, m, j.Sources)
	if err != nil {
		w.log(j, "no changes: %s", describe(err))
		return fail(err)
	}
	summary := clip(e.outcome.Text, summaryText)
	if len(changes) == 0 {
		if len(skippedWorkflows) > 0 {
			return fail(failure("The agent only changed GitHub Actions files, which agents may not do. Still did not open a pull request."))
		}
		if reason, detail, blocked := parseBlockedOutcome(raw, true); blocked {
			return w.finishBlocked(ctx, j, reason, detail, usage)
		}
		if hasContinuedPull(j.Sources) {
			if summary == "" {
				summary = "Finished."
			}
			return w.report(ctx, j, agents.Report{Step: agents.StepResult, Text: summary, Usage: usage})
		}
		return fail(failure(strings.TrimSpace("The agent finished without changing any files.\n\n" + summary)))
	}
	if err := w.publish(ctx, j, hub, changes, skippedWorkflows); err != nil {
		return fail(err)
	}
	if summary == "" {
		summary = "Finished."
	}
	if note := skippedWorkflowNote(j.Sources, skippedWorkflows); note != "" {
		summary = summary + "\n\n" + note
	}
	return w.report(ctx, j, agents.Report{Step: agents.StepResult, Text: summary, Usage: usage})
}

func hasContinuedPull(sources []agents.Source) bool {
	for _, source := range sources {
		if source.Continued && source.PullURL != "" {
			return true
		}
	}
	return false
}

var (
	blockedOutcomePattern       = regexp.MustCompile(`^\s*(?:[#>~]+\s*)*(?:\*{1,2}|_{1,2}|\x60)?BLOCKED(?:\*{1,2}|_{1,2})?\s*:\s*(?:\*{1,2}|_{1,2})?\s*(.+?)\s*$`)
	blockedOutcomeBulletPattern = regexp.MustCompile(`^\s*(?:[#>~-]+\s*|\*\s+)*(?:\*{1,2}|_{1,2}|\x60)?BLOCKED(?:\*{1,2}|_{1,2})?\s*:\s*(?:\*{1,2}|_{1,2})?\s*(.+?)\s*$`)
)

func trimUnmatchedSuffix(s, tok string) string {
	for strings.HasSuffix(s, tok) && strings.Count(s, tok)%2 == 1 {
		s = strings.TrimSpace(strings.TrimSuffix(s, tok))
	}
	return s
}

func parseBlockedOutcome(text string, allowBullet bool) (reason, detail string, ok bool) {
	pattern := blockedOutcomePattern
	if allowBullet {
		pattern = blockedOutcomeBulletPattern
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// Track fenced code blocks so example snippets never trigger a blocked exit.
	inFence := make([]bool, len(lines))
	fenced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence[i] = true
			fenced = !fenced
			continue
		}
		inFence[i] = fenced
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if inFence[i] {
			continue
		}
		match := pattern.FindStringSubmatch(lines[i])
		if len(match) != 2 {
			continue
		}
		r := strings.TrimSpace(match[1])
		for _, tok := range []string{"**", "__", "`", "*", "_"} {
			r = trimUnmatchedSuffix(r, tok)
		}
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		normalized := strings.ToLower(strings.Trim(r, " .!?:;`*_\"'"))
		switch normalized {
		case "none", "n/a", "na", "no", "false", "null", "0", "-", "nil", "nothing":
			continue
		}
		kept := append([]string(nil), lines[:i]...)
		kept = append(kept, lines[i+1:]...)
		return r, strings.TrimSpace(strings.Join(kept, "\n")), true
	}
	return "", "", false
}

func (w *Worker) finishBlocked(ctx context.Context, j *agents.Job, reason, detail string, usage *agents.Usage) error {
	w.log(j, "blocked on prerequisite")
	summary := "Blocked: " + reason
	if detail != "" {
		summary += "\n\n" + detail
	}
	summary = clip(summary, summaryText)
	commentMD := fmt.Sprintf("**Blocked on prerequisite**\n\n%s", clip(reason, 500))
	if detail != "" {
		commentMD += "\n\n" + clip(detail, 8000)
	}
	return w.agents.ReportBlocked(ctx, j.SessionID, j.Attempt, agents.Report{
		Step:  agents.StepError,
		Lease: j.Lease,
		Text:  summary,
		Usage: usage,
	}, commentMD)
}

var reviewVerdictPattern = regexp.MustCompile(`(?i)^\s*(?:[#>*_\x60~-]+\s*)*(?:\*\*)?VERDICT\s*:\s*(APPROVE|APPROVED|PASS|LGTM|REQUEST_CHANGES|REQUEST CHANGES|CHANGES_REQUESTED|CHANGES REQUESTED|REJECT|FAIL)(?:\*\*)?\s*$`)

func parseReviewVerdict(text string) (api.AgentReviewVerdict, string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		match := reviewVerdictPattern.FindStringSubmatch(lines[i])
		if len(match) != 2 {
			continue
		}
		var verdict api.AgentReviewVerdict
		switch strings.ToUpper(strings.ReplaceAll(match[1], " ", "_")) {
		case "APPROVE", "APPROVED", "PASS", "LGTM":
			verdict = api.AgentReviewApproved
		default:
			verdict = api.AgentReviewChangesRequested
		}
		kept := append([]string(nil), lines[:i]...)
		kept = append(kept, lines[i+1:]...)
		body := strings.TrimSpace(strings.Join(kept, "\n"))
		return verdict, body, true
	}
	return "", "", false
}

func (w *Worker) finishReview(ctx context.Context, j *agents.Job, hub *github.Client, e exit, usage *agents.Usage) error {
	raw := strings.TrimSpace(e.outcome.Text)
	if raw == "" {
		raw = strings.TrimSpace(e.text)
	}
	verdict, feedback, ok := parseReviewVerdict(raw)
	if !ok {
		msg := "The reviewer finished without a clear VERDICT: APPROVE or VERDICT: REQUEST_CHANGES."
		if clipped := clip(raw, summaryText); clipped != "" {
			msg += "\n\n" + clipped
		}
		w.log(j, "review verdict missing")
		return w.report(ctx, j, agents.Report{Step: agents.StepError, Text: msg, Usage: usage})
	}
	if feedback == "" {
		if verdict == api.AgentReviewApproved {
			feedback = "Approved."
		} else {
			feedback = "Changes requested."
		}
	}

	heading := fmt.Sprintf("Review approved (round %d)", max(j.ReviewRound, 1))
	if verdict == api.AgentReviewChangesRequested {
		heading = fmt.Sprintf("Changes requested (round %d)", max(j.ReviewRound, 1))
	}
	commentMD := fmt.Sprintf("**%s**\n\n%s", heading, clip(feedback, 8000))

	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	marker := fmt.Sprintf("<!-- still-review-session:%s -->", j.SessionID)
	mergedAny := false
	mergeSkipped := false
	deferredReason := ""
	for _, source := range j.Sources {
		if source.PullURL == "" {
			continue
		}
		num, hasNum := github.PullNumberFromURL(source.PullURL)
		if !hasNum {
			continue
		}
		repo, err := find(linked, source)
		if err != nil {
			continue
		}
		ghComment := fmt.Sprintf("## %s by %s\n\n%s\n\n%s", heading, j.Settings.Name, clip(feedback, 8000), marker)
		hasComment, checkErr := hub.HasPullCommentContaining(ctx, repo.Repo, num, marker)
		if checkErr != nil {
			w.log(j, "could not check comments on PR %s#%d: %s", repo.FullName, num, describe(checkErr))
		}
		if checkErr != nil || !hasComment {
			if err := hub.CommentOnPull(ctx, repo.Repo, num, ghComment); err != nil {
				w.log(j, "could not comment on PR %s#%d: %s", repo.FullName, num, describe(err))
			}
		}
		if verdict == api.AgentReviewApproved && j.MergeOnApprove {
			if err := w.agents.Renew(ctx, j); err != nil {
				return err
			}
			ok, reason, err := w.agents.MayMerge(ctx, j)
			if err != nil {
				return err
			}
			if !ok {
				if temporaryMergeDefer(reason) {
					deferredReason = reason
					continue
				}
				if !mergeSkipped {
					commentMD += fmt.Sprintf("\n\nAuto-merge was skipped: %s.", reason)
					mergeSkipped = true
				}
				continue
			}
			err = w.mergePull(ctx, j, hub, repo.Repo, num, source)
			if err != nil {
				var deferred *mergeDeferredError
				if errors.As(err, &deferred) {
					if temporaryMergeDefer(deferred.reason) {
						deferredReason = deferred.reason
					} else if !mergeSkipped {
						commentMD += fmt.Sprintf("\n\nAuto-merge was skipped: %s.", deferred.reason)
						mergeSkipped = true
					}
					continue
				}
				w.log(j, "could not merge PR %s#%d: %s", repo.FullName, num, describe(err))
				var ge *github.Error
				msg := fmt.Sprintf("Review approved, but Still could not merge %s. Resolve conflicts or required checks and merge it manually.\n\n%s",
					source.PullURL, clip(feedback, summaryText))
				mergeNote := describe(err)
				if errors.As(err, &ge) {
					switch ge.Code {
					case "checks_pending":
						msg = fmt.Sprintf("Review approved, but required checks are still pending on %s; click Retry merge once checks pass.\n\n%s",
							source.PullURL, clip(feedback, summaryText))
						mergeNote = "Required checks are still pending; click Retry merge once checks pass."
					case "conflict":
						msg = fmt.Sprintf("Review approved, but the pull request has merge conflicts with the base branch. Resolve the conflicts on GitHub, then run a new review.\n\n%s",
							clip(feedback, summaryText))
						mergeNote = "The pull request has merge conflicts with the base branch. Resolve the conflicts on GitHub, then run a new review."
					case "head_changed":
						msg = fmt.Sprintf("New commits were pushed after the review. Run a new review before merging.\n\n%s",
							clip(feedback, summaryText))
						commentMD += "\n\nAuto-merge stopped: " + github.Message("head_changed")
						return w.agents.CompleteReviewHeadChanged(ctx, j.SessionID, j.Attempt, agents.Report{
							Step:  agents.StepResult,
							Lease: j.Lease,
							Text:  msg,
							Usage: usage,
						}, commentMD)
					}
				}
				return w.agents.CompleteReviewMergeFailed(ctx, j.SessionID, j.Attempt, agents.Report{
					Step:  agents.StepResult,
					Lease: j.Lease,
					Text:  msg,
					Usage: usage,
				}, verdict, commentMD, mergeNote)
			}
			mergedAny = true
		}
	}
	if deferredReason != "" {
		msg := fmt.Sprintf("Review approved, but auto-merge was deferred (%s). Review the pull request and click Retry merge when ready.\n\n%s",
			deferredReason, clip(feedback, summaryText))
		mergeNote := "Auto-merge was deferred (" + deferredReason + "). Review the pull request and click Retry merge when ready."
		return w.agents.CompleteReviewMergeFailed(ctx, j.SessionID, j.Attempt, agents.Report{
			Step:  agents.StepResult,
			Lease: j.Lease,
			Text:  msg,
			Usage: usage,
		}, verdict, commentMD, mergeNote)
	}
	if mergedAny {
		commentMD += "\n\nPull request merged automatically on GitHub."
	}
	summary := clip(fmt.Sprintf("%s\n\n%s", heading, feedback), summaryText)
	return w.agents.CompleteReview(ctx, j.SessionID, j.Attempt, agents.Report{
		Step:  agents.StepResult,
		Lease: j.Lease,
		Text:  summary,
		Usage: usage,
	}, verdict, commentMD)
}

type mergeDeferredError struct{ reason string }

func (e *mergeDeferredError) Error() string { return "auto-merge deferred: " + e.reason }

func temporaryMergeDefer(reason string) bool {
	switch reason {
	case "auto-pickup is paused", "agents are paused for the workspace",
		"the issue is on hold", "the issue was deleted or flagged":
		return true
	}
	return false
}

func (w *Worker) mergePull(ctx context.Context, j *agents.Job, hub *github.Client, repo github.Repo, num int64, source agents.Source) error {
	title := clip(j.IssueKey+" "+j.Title, 250)
	err := hub.MergePull(ctx, repo, num, title, source.Commit)
	var ge *github.Error
	if !errors.As(err, &ge) || ge.Code != "checks_pending" {
		return err
	}
	for attempt := 1; attempt <= w.o.mergeRetryCount; attempt++ {
		if err := w.agents.Renew(ctx, j); err != nil {
			return err
		}
		if err := sleep(ctx, w.o.mergeRetryWait); err != nil {
			return err
		}
		if err := w.agents.Renew(ctx, j); err != nil {
			return err
		}
		ok, reason, err := w.agents.MayMerge(ctx, j)
		if err != nil {
			return err
		}
		if !ok {
			return &mergeDeferredError{reason: reason}
		}
		err = hub.MergePull(ctx, repo, num, title, source.Commit)
		if err == nil {
			return nil
		}
		if !errors.As(err, &ge) || ge.Code != "checks_pending" {
			return err
		}
	}
	return err
}

// publishError may pass. Should it not, note says which of several repositories
// has no pull request and which ones have.
type publishError struct {
	err  error
	note string
}

func (e publishError) Error() string { return e.err.Error() }
func (e publishError) Unwrap() error { return e.err }

// publish opens or updates a draft pull request in every repository that has
// changes. Each one is recorded before the next begins, so none is lost or
// opened twice.
func (w *Worker) publish(ctx context.Context, j *agents.Job, hub *github.Client, changes map[string][]github.Change, skipped map[string][]string) error {
	linked, err := w.github.LinkedRepositories(ctx, j.WorkspaceID, j.ProjectID)
	if err != nil {
		return err
	}
	for i := range j.Sources {
		source := &j.Sources[i]
		if len(changes[source.Dir]) == 0 {
			continue
		}
		// A person may have stopped the session in the meantime.
		if err := w.agents.Renew(ctx, j); err != nil {
			return err
		}
		var pull github.DraftPull
		repo, err := find(linked, *source)
		if err == nil {
			var base string
			if base, err = pullBase(ctx, hub, repo, *source); err == nil {
				pull, err = hub.PublishDraftPullFrom(ctx, repo.Repo, base, source.Commit, sourceBranch(j, *source),
					clip(j.IssueKey+" "+j.Title, 250), pullBody(j, skipped[source.Dir]), changes[source.Dir])
			}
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

// pullBase is the branch that the pull request goes to. People may merge or close
// the blocker's pull request while the agent works. Then nobody would see one
// that goes to its branch, and GitHub refuses it once that branch is deleted.
func pullBase(ctx context.Context, hub *github.Client, repo github.LinkedRepo, source agents.Source) (string, error) {
	if source.StackedOnKey == "" {
		return source.Base, nil
	}
	_, ok, err := hub.ContinuationBranch(ctx, repo.Repo, source.Base)
	if err != nil || ok {
		return source.Base, err
	}
	return repo.BaseBranch, nil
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
func pullBody(j *agents.Job, skippedWorkflows []string) string {
	body := "Made by an AI agent for " + j.IssueKey + ", delegated in Still.\n\nReview every change before you merge it. Nobody has checked this code yet."
	if len(skippedWorkflows) > 0 {
		body += "\n\n" + formatSkippedWorkflows(skippedWorkflows)
	}
	return body
}

func formatSkippedWorkflows(paths []string) string {
	const limit = 10
	shown := paths
	extra := 0
	if len(shown) > limit {
		extra = len(shown) - limit
		shown = shown[:limit]
	}
	cleaned := make([]string, len(shown))
	for i, p := range shown {
		cleaned[i] = strings.ReplaceAll(p, "`", "'")
	}
	list := strings.Join(cleaned, ", ")
	if extra > 0 {
		list += fmt.Sprintf(" (+%d more)", extra)
	}
	return "Skipped GitHub Actions files (agents may not modify .github/workflows or .github/actions; add them manually if needed): " + list + "."
}

func skippedWorkflowNote(sources []agents.Source, skipped map[string][]string) string {
	if len(skipped) == 0 {
		return ""
	}
	several := len(sources) > 1
	var paths []string
	for _, s := range sources {
		for _, p := range skipped[s.Dir] {
			if several {
				paths = append(paths, s.FullName+":"+p)
			} else {
				paths = append(paths, p)
			}
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return formatSkippedWorkflows(paths)
}

// collect returns the changes by the folder of their repository, plus any
// skipped GitHub Actions file paths.
func collect(ctx context.Context, m machine, sources []agents.Source) (map[string][]github.Change, map[string][]string, error) {
	out, err := m.run(ctx, "collect", collectScript, 5*time.Minute, map[string]string{
		"MAX_FILES": strconv.Itoa(maxFiles), "REPOS": folders(sources)})
	if errors.Is(err, errCommand) {
		return nil, nil, errChanges
	}
	if err != nil {
		return nil, nil, err
	}
	kind, count, _ := strings.Cut(strings.TrimSpace(out), " ")
	n, err := strconv.ParseInt(count, 10, 64)
	switch {
	case err != nil:
		return nil, nil, errChanges
	case kind == "count":
		return nil, nil, failure(fmt.Sprintf("The agent changed %d files, more than the limit of %d. Still did not open a pull request.", n, maxFiles))
	case n > maxChangeBytes:
		return nil, nil, errTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	archive, err := m.box.DownloadFile(ctx, m.id, m.dir+"/out.tar")
	if err != nil {
		return nil, nil, machineError(ctx, m.box, m.id, err)
	}
	dirs := make([]string, len(sources))
	for i, s := range sources {
		dirs[i] = s.Dir
	}
	return readChanges(archive, dirs...)
}
