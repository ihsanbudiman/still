package github

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/change"
)

type repoLease struct {
	id             string
	workspaceID    string
	externalID     int64
	installationID int64
	fullName       string
	url            string
	defaultBranch  string
	syncedAt       *time.Time
	requestedAt    *time.Time
	attempts       int64
	branchesETag   string
	pullsETag      string
	connectedBy    string
	hasWebhook     bool
	lastDeliveryAt *time.Time
}

// linkedRepo is a condition on r: some project uses this repository.
const linkedRepo = `EXISTS (SELECT FROM github_project_repositories l WHERE l.repository_id=r.id)`

// projectLink is one project that uses the repository, as it was when the sync
// read GitHub. issues counts all issues of the project at that time.
type projectLink struct {
	projectID, projectKey string
	baselined             bool
	knownIssues, issues   int64
}

// checkKey is one commit of a pull request. Projects that share the repository
// also share its checks.
type checkKey struct {
	number int64
	sha    string
}

type checkResult struct {
	state     string
	checkedAt time.Time
}

type repoFetch struct {
	links            []projectLink
	branches         []Branch
	branchesRead     bool
	branchesComplete bool
	branchesETag     string
	pulls            []pull
	pullsFetched     bool
	pullsETag        string
	checks           map[checkKey]checkResult
	// checksErr is reported after the rest of the data is saved.
	checksErr error
	// branchesOld means every branch was already there at the last sync.
	branchesOld bool
}

type pullEvent struct {
	kind string
}

type issueEvents struct {
	branch      bool
	opened      int
	transitions []pullEvent
}

// StoreCreatedBranch stores a branch and links it to an issue inside the
// caller's create-branch transaction. The first link runs branch_created once.
func StoreCreatedBranch(ctx context.Context, tx *change.Tx, repositoryID string, b Branch, issueID string) error {
	// A sync that read GitHub before this branch existed must not remove it.
	// The project may also have lost its link meanwhile.
	fence, err := tx.DB().Exec(ctx, `UPDATE github_repositories r
		SET attempts=attempts+1, leased_until=NULL, requested_at=statement_timestamp()
		WHERE r.id=$2 AND EXISTS (SELECT FROM github_project_repositories l
			WHERE l.project_id=$1 AND l.repository_id=r.id)`, tx.ProjectID, repositoryID)
	if err != nil {
		return err
	}
	if fence.RowsAffected() == 0 {
		return change.Conflict("repository_unavailable", "This repository is no longer linked to the project. The branch was created on GitHub.")
	}
	_, err = tx.DB().Exec(ctx, `INSERT INTO github_branches(project_id,repository_id,name,url)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id,repository_id,name) DO UPDATE SET url=EXCLUDED.url`,
		tx.ProjectID, repositoryID, b.Name, b.URL)
	if err != nil {
		return err
	}
	tag, err := tx.DB().Exec(ctx, `INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id)
		VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
		tx.ProjectID, repositoryID, b.Name, issueID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	rs, err := loadRuleSet(ctx, tx)
	if err != nil {
		return err
	}
	_, err = rs.apply(ctx, tx, issueID, "branch_created")
	return err
}

var (
	errLeaseLost = errors.New("github sync lost its lease")
	// errSuperseded means a newer sync, or a change that needs one, took over.
	errSuperseded = errors.New("github sync was superseded")
)

// issueIDs finds the issues among the numbers mentioned on GitHub. Deleted
// issues keep their links, so restoring one never replays old events.
func issueIDs(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, projectID string, numbers []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(numbers) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT number, id::text FROM issues
		WHERE project_id=$1 AND number=ANY($2::bigint[])`, projectID, numbers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var number int64
		var id string
		if err := rows.Scan(&number, &id); err != nil {
			return nil, err
		}
		out[number] = id
	}
	return out, rows.Err()
}

func claimRepo(ctx context.Context, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (repoLease, bool, error) {
	var l repoLease
	err := pool.QueryRow(ctx, `WITH candidate AS (
		SELECT r.id FROM github_repositories r
		WHERE `+linkedRepo+` AND r.available
		AND (r.leased_until IS NULL OR r.leased_until <= statement_timestamp())
		AND (r.sync_due_at <= statement_timestamp()
			OR (r.requested_at IS NOT NULL AND r.error_code = '' AND (r.synced_at IS NULL OR r.synced_at < statement_timestamp() - interval '10 seconds')))
		ORDER BY COALESCE(r.requested_at, r.sync_due_at), r.id
		LIMIT 1 FOR UPDATE SKIP LOCKED
	)
	UPDATE github_repositories r
	SET leased_until = statement_timestamp() + interval '5 minutes', attempts = r.attempts + 1
	FROM candidate c, github_connections conn
	WHERE r.id = c.id AND conn.workspace_id = r.workspace_id
	RETURNING r.id, r.workspace_id, r.external_id, r.installation_id, r.full_name, r.url,
		r.default_branch, r.synced_at, r.requested_at,
		r.attempts, r.branches_etag, r.pulls_etag, coalesce(conn.connected_by::text, ''),
		(conn.webhook_secret_ciphertext IS NOT NULL), conn.last_delivery_at`).
		Scan(&l.id, &l.workspaceID, &l.externalID, &l.installationID, &l.fullName, &l.url,
			&l.defaultBranch, &l.syncedAt, &l.requestedAt,
			&l.attempts, &l.branchesETag, &l.pullsETag, &l.connectedBy,
			&l.hasWebhook, &l.lastDeliveryAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return repoLease{}, false, nil
	}
	if err != nil {
		return repoLease{}, false, err
	}
	return l, true, nil
}

type existingPull struct {
	title      string
	headBranch string
	headSHA    string
	state      string
	checks     string
	checkedSHA string
	checkedAt  *time.Time
}

func (s *Service) loadLinks(ctx context.Context, repositoryID string) ([]projectLink, error) {
	rows, err := s.Pool.Query(ctx, `SELECT l.project_id::text, p.key, l.baselined_at IS NOT NULL, l.known_issues,
		(SELECT count(*) FROM issues i WHERE i.project_id=l.project_id)
		FROM github_project_repositories l JOIN projects p ON p.id=l.project_id
		WHERE l.repository_id=$1 ORDER BY l.project_id`, repositoryID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (projectLink, error) {
		var l projectLink
		err := row.Scan(&l.projectID, &l.projectKey, &l.baselined, &l.knownIssues, &l.issues)
		return l, err
	})
}

// fetchRepo reads GitHub once for all projects that use the repository.
func (s *Service) fetchRepo(ctx context.Context, lease repoLease, now time.Time) (repoFetch, error) {
	var f repoFetch
	client, err := s.Client(ctx, s.Pool, lease.workspaceID)
	if err != nil {
		return f, err
	}
	repo := Repo{
		ExternalID: lease.externalID, InstallationID: lease.installationID,
		FullName: lease.fullName, URL: lease.url, DefaultBranch: lease.defaultBranch,
	}
	if f.links, err = s.loadLinks(ctx, lease.id); err != nil || len(f.links) == 0 {
		return f, err
	}
	// Unmatched code is not stored, so read the full lists again when a project
	// is new here, or has issues that the last sync could not match.
	allNew, full := true, false
	for _, l := range f.links {
		allNew = allNew && !l.baselined
		full = full || !l.baselined || l.issues != l.knownIssues
	}
	branches, branchETag, complete, branchNotModified, err := client.Branches(ctx, repo, lease.branchesETag)
	if err != nil {
		return f, err
	}
	if branchNotModified && full {
		f.branchesOld = true
		branches, branchETag, complete, branchNotModified, err = client.Branches(ctx, repo, "")
		if err != nil {
			return f, err
		}
	}
	if !branchNotModified {
		f.branches = branches
		f.branchesRead = true
		f.branchesComplete = complete
		f.branchesETag = branchETag
	}
	pullsSince, pullsAfter := lease.pullsETag, lease.syncedAt
	if full {
		pullsSince, pullsAfter = "", nil
	}
	pulls, pullETag, pullsNotModified, err := client.Pulls(ctx, repo, pullsSince, pullsAfter, allNew)
	if err != nil {
		return f, err
	}
	if !pullsNotModified {
		f.pulls = pulls
		f.pullsFetched = true
		f.pullsETag = pullETag
	}
	candidates := map[checkKey]*time.Time{}
	for _, l := range f.links {
		if err := s.checkCandidates(ctx, lease, l, f.pulls, now, candidates); err != nil {
			return f, err
		}
	}
	f.checks = map[checkKey]checkResult{}
	for _, c := range oldestChecks(candidates, 20) {
		state, err := client.Checks(ctx, repo, c.sha)
		var refused *Error
		if errors.As(err, &refused) && (refused.Code == "not_found" || refused.Code == "rejected" || refused.Code == "bad_response") {
			// One missing commit must not stop the whole repository.
			state, err = "none", nil
		}
		if err != nil {
			// Keep the branches, pull requests and checks already read.
			f.checksErr = err
			break
		}
		f.checks[c] = checkResult{state: state, checkedAt: time.Now().UTC()}
	}
	return f, nil
}

// checkCandidates adds the open pull requests of one project whose checks are
// due, with the time of the last check. Fetched ones replace stored ones.
func (s *Service) checkCandidates(ctx context.Context, lease repoLease, link projectLink, fetched []pull, now time.Time, due map[checkKey]*time.Time) error {
	rows, err := s.Pool.Query(ctx, `SELECT number,title,head_branch,head_sha,state,checks,checked_sha,checked_at
		FROM github_pulls WHERE project_id=$1 AND repository_id=$2`, link.projectID, lease.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	merged := map[int64]existingPull{}
	for rows.Next() {
		var number int64
		var p existingPull
		if err := rows.Scan(&number, &p.title, &p.headBranch, &p.headSHA, &p.state, &p.checks,
			&p.checkedSHA, &p.checkedAt); err != nil {
			return err
		}
		merged[number] = p
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range fetched {
		known := merged[p.Number]
		known.title, known.headBranch, known.headSHA = p.Title, p.HeadBranch, p.HeadSHA
		known.state = p.State
		merged[p.Number] = known
	}
	keys := keyMatcher(link.projectKey)
	mentioned := []int64{}
	for _, p := range merged {
		if p.state == "open" {
			mentioned = append(mentioned, keys(p.title+"\n"+p.headBranch)...)
		}
	}
	liveIssues, err := issueIDs(ctx, s.Pool, link.projectID, mentioned)
	if err != nil {
		return err
	}
	for number, p := range merged {
		if p.state != "open" || p.headSHA == "" {
			continue
		}
		matched := slices.ContainsFunc(keys(p.title+"\n"+p.headBranch), func(key int64) bool { return liveIssues[key] != "" })
		stale := p.checkedAt == nil || now.Sub(*p.checkedAt) > 10*time.Minute
		if !matched || p.checkedSHA == p.headSHA && p.checks != "running" && lease.requestedAt == nil && !stale {
			continue
		}
		key := checkKey{number, p.headSHA}
		if at, known := due[key]; !known || at != nil && (p.checkedAt == nil || p.checkedAt.Before(*at)) {
			due[key] = p.checkedAt
		}
	}
	return nil
}

// oldestChecks picks the commits that waited longest: never checked ones first.
func oldestChecks(due map[checkKey]*time.Time, limit int) []checkKey {
	keys := slices.SortedFunc(maps.Keys(due), func(a, b checkKey) int {
		x, y := due[a], due[b]
		order := 0
		switch {
		case x == nil && y != nil:
			order = -1
		case x != nil && y == nil:
			order = 1
		case x != nil && y != nil:
			order = x.Compare(*y)
		}
		return cmp.Or(order, cmp.Compare(a.number, b.number), cmp.Compare(a.sha, b.sha))
	})
	return keys[:min(limit, len(keys))]
}

// applyRepo gives each project its share, one project lock at a time. All of it
// can run again: a sync that stops halfway leaves the ETags of the last full one.
func (s *Service) applyRepo(ctx context.Context, lease repoLease, f repoFetch) error {
	var problem error
	for _, link := range f.links {
		err := s.applyProject(ctx, lease, f, link)
		if errors.Is(err, errSuperseded) {
			return nil
		}
		if errors.Is(err, errLeaseLost) || ctx.Err() != nil {
			return err
		}
		if err != nil && problem == nil {
			// One project must not hold back the others.
			problem = err
		}
	}
	if problem != nil {
		return problem
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE github_repositories SET
		synced_at = statement_timestamp(),
		requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $2::timestamptz THEN NULL ELSE requested_at END,
		leased_until = NULL,
		error_code = '', failures = 0,
		branches_etag = CASE WHEN $3::boolean THEN $4 ELSE branches_etag END,
		pulls_etag = CASE WHEN $5::boolean THEN $6 ELSE pulls_etag END,
		sync_due_at = statement_timestamp() + CASE WHEN EXISTS (
			SELECT 1 FROM github_connections c WHERE c.workspace_id=$7
				AND c.webhook_secret_ciphertext IS NOT NULL
				AND c.last_delivery_at IS NOT NULL
				AND c.last_delivery_at > statement_timestamp() - interval '24 hours'
		) THEN interval '10 minutes' ELSE interval '60 seconds' END
		WHERE id=$1 AND attempts=$8 AND leased_until > statement_timestamp()`,
		lease.id, lease.requestedAt, f.branchesRead, f.branchesETag,
		f.pullsFetched, f.pullsETag, lease.workspaceID, lease.attempts)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var current bool
	err = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_repositories WHERE id=$1 AND attempts=$2)`,
		lease.id, lease.attempts).Scan(&current)
	if err == nil && current {
		err = errLeaseLost
	}
	return err
}

func (s *Service) applyProject(ctx context.Context, lease repoLease, f repoFetch, link projectLink) error {
	return change.RunSystem(ctx, s.Pool, lease.workspaceID, lease.connectedBy, link.projectID,
		func(ctx context.Context, tx *change.Tx) (bool, error) {
			var attempts int64
			var leasedOK bool
			err := tx.DB().QueryRow(ctx, `SELECT attempts, (leased_until IS NOT NULL AND leased_until > statement_timestamp())
				FROM github_repositories WHERE id=$1 FOR UPDATE`, lease.id).Scan(&attempts, &leasedOK)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && attempts != lease.attempts {
				return false, errSuperseded
			}
			if err != nil {
				return false, err
			}
			if !leasedOK {
				return false, errLeaseLost
			}
			var baseBranch string
			var baselined bool
			err = tx.DB().QueryRow(ctx, `SELECT base_branch, baselined_at IS NOT NULL FROM github_project_repositories
				WHERE project_id=$1 AND repository_id=$2 FOR UPDATE`, tx.ProjectID, lease.id).Scan(&baseBranch, &baselined)
			// Unlinked meanwhile, or unlinked and linked again. What was read may be
			// too little for a first sync, and the new link has asked for its own.
			if errors.Is(err, pgx.ErrNoRows) || err == nil && baselined != link.baselined {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			baseline := !baselined
			rs, err := loadRuleSet(ctx, tx)
			if err != nil {
				return false, err
			}
			var projectKey string
			if err := tx.DB().QueryRow(ctx, `SELECT key FROM projects WHERE id=$1`, tx.ProjectID).Scan(&projectKey); err != nil {
				return false, err
			}
			keys := keyMatcher(projectKey)
			mentioned := []int64{}
			for _, b := range f.branches {
				mentioned = append(mentioned, keys(b.Name)...)
			}
			for _, p := range f.pulls {
				mentioned = append(mentioned, keys(p.Title+"\n"+p.HeadBranch)...)
			}
			liveIssues, err := issueIDs(ctx, tx.DB(), tx.ProjectID, mentioned)
			if err != nil {
				return false, err
			}

			events := map[string]*issueEvents{}
			eventFor := func(issueID string) *issueEvents {
				ev := events[issueID]
				if ev == nil {
					ev = &issueEvents{}
					events[issueID] = ev
				}
				return ev
			}

			if f.branchesRead {
				stored := map[[2]string]string{}
				rows, err := tx.DB().Query(ctx, `SELECT b.name, bi.issue_id::text, b.url
					FROM github_branches b JOIN github_branch_issues bi ON bi.project_id=b.project_id AND bi.repository_id=b.repository_id AND bi.name=b.name
					WHERE b.project_id=$1 AND b.repository_id=$2`, tx.ProjectID, lease.id)
				if err != nil {
					return false, err
				}
				var name, issueID, link string
				if _, err := pgx.ForEachRow(rows, []any{&name, &issueID, &link}, func() error {
					stored[[2]string{name, issueID}] = link
					return nil
				}); err != nil {
					return false, err
				}
				names := make([]string, 0, len(f.branches))
				for _, b := range f.branches {
					names = append(names, b.Name)
					// Most branches belong to no issue. Store only those that do.
					linked := []string{}
					for _, number := range keys(b.Name) {
						if issueID, ok := liveIssues[number]; ok && stored[[2]string{b.Name, issueID}] != b.URL {
							linked = append(linked, issueID)
						}
					}
					// One name that cannot be stored must not stop the whole repository.
					if len(linked) == 0 || utf8.RuneCountInString(b.Name) > 255 {
						continue
					}
					_, err := tx.DB().Exec(ctx, `INSERT INTO github_branches(project_id,repository_id,name,url)
						VALUES ($1,$2,$3,$4)
						ON CONFLICT (project_id,repository_id,name) DO UPDATE SET url=EXCLUDED.url`,
						tx.ProjectID, lease.id, b.Name, b.URL)
					if err != nil {
						return false, err
					}
					for _, issueID := range linked {
						tag, err := tx.DB().Exec(ctx, `INSERT INTO github_branch_issues(project_id,repository_id,name,issue_id)
							VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
							tx.ProjectID, lease.id, b.Name, issueID)
						if err != nil {
							return false, err
						}
						if tag.RowsAffected() > 0 && !baseline && !f.branchesOld {
							eventFor(issueID).branch = true
						}
					}
				}
				if f.branchesComplete {
					if _, err := tx.DB().Exec(ctx, `DELETE FROM github_branches
						WHERE project_id=$1 AND repository_id=$2 AND NOT (name = ANY($3::text[]))`,
						tx.ProjectID, lease.id, names); err != nil {
						return false, err
					}
				}
			}

			if f.pullsFetched {
				existingLinks := map[int64]map[string]string{}
				rows, err := tx.DB().Query(ctx, `SELECT number, issue_id::text, state
					FROM github_pull_issues WHERE project_id=$1 AND repository_id=$2`, tx.ProjectID, lease.id)
				if err != nil {
					return false, err
				}
				for rows.Next() {
					var number int64
					var issueID, state string
					if err := rows.Scan(&number, &issueID, &state); err != nil {
						rows.Close()
						return false, err
					}
					if existingLinks[number] == nil {
						existingLinks[number] = map[string]string{}
					}
					existingLinks[number][issueID] = state
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return false, err
				}
				rows.Close()

				for _, p := range f.pulls {
					// A new link to code that has not changed since the last sync is not
					// news: the issue is newer than the event. Allow for clock differences.
					old := lease.syncedAt != nil && p.UpdatedAt.Before(lease.syncedAt.Add(-5*time.Minute))
					matched := map[string]bool{}
					for _, number := range keys(p.Title + "\n" + p.HeadBranch) {
						if issueID, ok := liveIssues[number]; ok {
							matched[issueID] = true
						}
					}
					if len(matched) == 0 && len(existingLinks[p.Number]) == 0 {
						continue
					}
					_, err := tx.DB().Exec(ctx, `INSERT INTO github_pulls
						(project_id,repository_id,number,title,url,head_branch,base_branch,head_sha,state,draft,fork,updated_at)
						VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
						ON CONFLICT (project_id,repository_id,number) DO UPDATE SET
							title=EXCLUDED.title, url=EXCLUDED.url,
							head_branch=EXCLUDED.head_branch, base_branch=EXCLUDED.base_branch,
							head_sha=EXCLUDED.head_sha, state=EXCLUDED.state, draft=EXCLUDED.draft,
							fork=EXCLUDED.fork, updated_at=EXCLUDED.updated_at`,
						tx.ProjectID, lease.id, p.Number, routeClip(p.Title, 1000), routeClip(p.URL, 500),
						routeClip(p.HeadBranch, 255), routeClip(p.BaseBranch, 255),
						p.HeadSHA, p.State, p.Draft, p.Fork, p.UpdatedAt)
					if err != nil {
						return false, err
					}
					links := existingLinks[p.Number]
					if links == nil {
						links = map[string]string{}
						existingLinks[p.Number] = links
					}
					for issueID := range links {
						if !matched[issueID] {
							if _, err := tx.DB().Exec(ctx, `DELETE FROM github_pull_issues
								WHERE project_id=$1 AND repository_id=$2 AND number=$3 AND issue_id=$4`,
								tx.ProjectID, lease.id, p.Number, issueID); err != nil {
								return false, err
							}
							delete(links, issueID)
						}
					}
					for issueID := range matched {
						prev, existed := links[issueID]
						if !existed {
							if _, err := tx.DB().Exec(ctx, `INSERT INTO github_pull_issues
								(project_id,repository_id,number,issue_id,state) VALUES ($1,$2,$3,$4,$5)`,
								tx.ProjectID, lease.id, p.Number, issueID, p.State); err != nil {
								return false, err
							}
							links[issueID] = p.State
							if !baseline && !old {
								addPullEvents(eventFor(issueID), "", p, baseBranch)
							}
						} else if prev != p.State {
							if _, err := tx.DB().Exec(ctx, `UPDATE github_pull_issues SET state=$5
								WHERE project_id=$1 AND repository_id=$2 AND number=$3 AND issue_id=$4`,
								tx.ProjectID, lease.id, p.Number, issueID, p.State); err != nil {
								return false, err
							}
							links[issueID] = p.State
							if !baseline {
								addPullEvents(eventFor(issueID), prev, p, baseBranch)
							}
						}
					}
				}
			}

			for key, result := range f.checks {
				if _, err := tx.DB().Exec(ctx, `UPDATE github_pulls
					SET checks=$4, checked_sha=$5, checked_at=$6
					WHERE project_id=$1 AND repository_id=$2 AND number=$3 AND head_sha=$5`,
					tx.ProjectID, lease.id, key.number, result.state, key.sha, result.checkedAt); err != nil {
					return false, err
				}
			}

			touched := make([]string, 0, len(events))
			for issueID := range events {
				touched = append(touched, issueID)
			}
			sort.Strings(touched)
			moved := false
			for _, issueID := range touched {
				ev := events[issueID]
				if ev.branch {
					did, err := rs.apply(ctx, tx, issueID, "branch_created")
					if err != nil {
						return false, err
					}
					moved = moved || did
				}
				for range ev.opened {
					did, err := rs.apply(ctx, tx, issueID, "pull_opened")
					if err != nil {
						return false, err
					}
					moved = moved || did
				}
				for _, transition := range ev.transitions {
					did, err := rs.apply(ctx, tx, issueID, transition.kind)
					if err != nil {
						return false, err
					}
					moved = moved || did
				}
			}

			if _, err := tx.DB().Exec(ctx, `UPDATE github_project_repositories
				SET baselined_at=COALESCE(baselined_at, statement_timestamp()), known_issues=$3
				WHERE project_id=$1 AND repository_id=$2`, tx.ProjectID, lease.id, link.issues); err != nil {
				return false, err
			}
			return moved, nil
		})
}

func addPullEvents(ev *issueEvents, previous string, p pull, baseBranch string) {
	if p.Fork {
		return
	}
	switch p.State {
	case "open":
		if previous != "open" && previous != "merged" {
			ev.opened++
		}
	case "merged":
		if previous != "merged" && p.BaseBranch == baseBranch {
			ev.transitions = append(ev.transitions, pullEvent{kind: "pull_merged"})
		}
	case "closed":
		if previous != "closed" && previous != "merged" {
			ev.transitions = append(ev.transitions, pullEvent{kind: "pull_closed"})
		}
	}
}

func errorInfo(err error) (string, time.Time) {
	var ge *Error
	if errors.As(err, &ge) {
		code := ge.Code
		if code == "" {
			code = "unavailable"
		}
		if len(code) > 40 {
			code = code[:40]
		}
		return code, ge.RetryAt
	}
	if errors.Is(err, ErrNotConnected) {
		return "auth", time.Time{}
	}
	return "unavailable", time.Time{}
}

// failRepo is fenced by attempts, so it also works after the lease
// ended, as long as nobody else took over.
func (s *Service) failRepo(ctx context.Context, lease repoLease, err error) {
	if ctx.Err() != nil {
		return
	}
	code, retryAt := errorInfo(err)
	if code == "rate_limited" {
		if retryAt.IsZero() {
			retryAt = time.Now().Add(time.Minute)
		}
		_, _ = s.Pool.Exec(ctx, `UPDATE github_repositories SET
			leased_until=NULL, error_code=$2, sync_due_at=$3,
			requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $4::timestamptz THEN NULL ELSE requested_at END
			WHERE id=$1 AND attempts=$5`,
			lease.id, code, retryAt, lease.requestedAt, lease.attempts)
		return
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE github_repositories SET
		leased_until=NULL, error_code=$2, failures=failures+1,
		sync_due_at=statement_timestamp()+least(60, 1 << least(failures, 6)) * interval '1 minute',
		requested_at = CASE WHEN requested_at IS NOT DISTINCT FROM $4::timestamptz THEN NULL ELSE requested_at END
		WHERE id=$1 AND attempts=$3`,
		lease.id, code, lease.attempts, lease.requestedAt)
}

func (s *Service) syncOne(ctx context.Context) (bool, error) {
	lease, ok, err := claimRepo(ctx, s.Pool)
	if err != nil || !ok {
		return false, err
	}
	// Stop well before the lease ends, so a slow repository reports an error
	// instead of losing its lease without a trace.
	fetchCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	f, err := s.fetchRepo(fetchCtx, lease, time.Now())
	cancel()
	if err != nil {
		s.failRepo(ctx, lease, err)
		return true, err
	}
	if err := s.applyRepo(ctx, lease, f); err != nil {
		s.failRepo(ctx, lease, err)
		return true, err
	}
	if f.checksErr != nil {
		s.failRepo(ctx, lease, f.checksErr)
		return true, f.checksErr
	}
	return true, nil
}
