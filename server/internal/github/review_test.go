package github

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"still/internal/github/githubtest"
)

func reviewFixture(t *testing.T) (*githubtest.Fake, *Client, Repo) {
	t.Helper()
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(77, false)
	repoData := fake.AddRepository(77, 9001, "acme/widget", "main")
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	return fake, client, Repo{ExternalID: repoData.ID, InstallationID: repoData.InstallationID, FullName: repoData.FullName, URL: repoData.URL, DefaultBranch: repoData.DefaultBranch}
}

func TestHasPullCommentContaining(t *testing.T) {
	fake, client, repo := reviewFixture(t)
	fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 7, State: "open", HeadBranch: "feature", BaseBranch: "main"})

	found, err := client.HasPullCommentContaining(t.Context(), repo, 7, "<!-- marker -->")
	if err != nil || found {
		t.Fatalf("empty comments: found=%v err=%v", found, err)
	}
	if err := client.CommentOnPull(t.Context(), repo, 7, "ordinary note"); err != nil {
		t.Fatal(err)
	}
	found, err = client.HasPullCommentContaining(t.Context(), repo, 7, "<!-- marker -->")
	if err != nil || found {
		t.Fatalf("marker absent: found=%v err=%v", found, err)
	}
	// The marker is found on the second page of comments.
	for i := 0; i < 100; i++ {
		if err := client.CommentOnPull(t.Context(), repo, 7, "bulk "+string(rune('a'+i%26))); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.CommentOnPull(t.Context(), repo, 7, "last\n\n<!-- marker -->"); err != nil {
		t.Fatal(err)
	}
	found, err = client.HasPullCommentContaining(t.Context(), repo, 7, "<!-- marker -->")
	if err != nil || !found {
		t.Fatalf("marker on second page: found=%v err=%v", found, err)
	}
	found, err = client.HasPullCommentContaining(t.Context(), repo, 7, "<!-- absent -->")
	if err != nil || found {
		t.Fatalf("absent marker: found=%v err=%v", found, err)
	}
	fake.SetRouteStatus(githubtest.RoutePullComments, http.StatusBadGateway, "")
	if _, err := client.HasPullCommentContaining(t.Context(), repo, 7, "ordinary"); err == nil {
		t.Fatal("expected error from failed comments request")
	}
}

func TestMergePullTreatsAlreadyMergedRaceAsSuccess(t *testing.T) {
	t.Run("direct merge fails after another merge", func(t *testing.T) {
		fake, client, repo := reviewFixture(t)
		fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 3, State: "open", HeadBranch: "feature", BaseBranch: "main"})
		fake.SetMergeStatus(repo.FullName, 3, http.StatusMethodNotAllowed)
		fake.SetHook(githubtest.RouteMergePull, func() {
			list := fake.PullsFor(repo.FullName)
			for i := range list {
				if list[i].Number == 3 {
					list[i].State = "merged"
				}
			}
			fake.SetPulls(repo.FullName, list...)
		})
		if err := client.MergePull(t.Context(), repo, 3, "Merge title", ""); err != nil {
			t.Fatalf("MergePull = %v, want nil for already merged", err)
		}
		if got := fake.Calls(githubtest.RouteMergePull); got != 2 {
			t.Fatalf("merge attempts = %d, want 2 (405 triggers squash fallback)", got)
		}
	})

	t.Run("method not allowed falls back to squash", func(t *testing.T) {
		fake, client, repo := reviewFixture(t)
		fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 7, State: "open", HeadBranch: "feature", BaseBranch: "main"})
		fake.FailNext(githubtest.RouteMergePull, http.StatusMethodNotAllowed, "")
		if err := client.MergePull(t.Context(), repo, 7, "Merge title", ""); err != nil {
			t.Fatalf("MergePull = %v, want squash success", err)
		}
		if got := fake.Calls(githubtest.RouteMergePull); got != 2 {
			t.Fatalf("merge attempts = %d, want 2", got)
		}
		if got := fake.LastMergeMethod(repo.FullName, 7); got != "squash" {
			t.Fatalf("last merge method = %q, want squash", got)
		}
		if got := fake.PullsFor(repo.FullName)[0].State; got != "merged" {
			t.Fatalf("pull state = %q, want merged", got)
		}
	})

	t.Run("squash fallback fails after another merge", func(t *testing.T) {
		fake, client, repo := reviewFixture(t)
		fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 4, State: "open", HeadBranch: "feature", BaseBranch: "main"})
		fake.FailNext(githubtest.RouteMergePull, http.StatusUnprocessableEntity, "")
		fake.SetMergeStatus(repo.FullName, 4, http.StatusConflict)
		fake.SetHook(githubtest.RouteMergePull, func() {
			list := fake.PullsFor(repo.FullName)
			for i := range list {
				if list[i].Number == 4 {
					list[i].State = "merged"
				}
			}
			fake.SetPulls(repo.FullName, list...)
		})
		if err := client.MergePull(t.Context(), repo, 4, "Merge title", ""); err != nil {
			t.Fatalf("MergePull = %v, want nil for already merged", err)
		}
		if got := fake.Calls(githubtest.RouteMergePull); got != 2 {
			t.Fatalf("merge attempts = %d, want 2", got)
		}
	})

	t.Run("already merged before request", func(t *testing.T) {
		fake, client, repo := reviewFixture(t)
		fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 5, State: "merged", HeadBranch: "feature", BaseBranch: "main"})
		if err := client.MergePull(t.Context(), repo, 5, "Merge title", ""); err != nil {
			t.Fatalf("MergePull = %v, want nil", err)
		}
		if got := fake.Calls(githubtest.RouteMergePull); got != 0 {
			t.Fatalf("merge attempts = %d, want 0", got)
		}
	})

	t.Run("unmerged failure still returns error", func(t *testing.T) {
		fake, client, repo := reviewFixture(t)
		fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 6, State: "open", HeadBranch: "feature", BaseBranch: "main"})
		fake.SetMergeStatus(repo.FullName, 6, http.StatusMethodNotAllowed)
		err := client.MergePull(t.Context(), repo, 6, "Merge title", "")
		var ge *Error
		if !errors.As(err, &ge) {
			t.Fatalf("MergePull error = %v, want *Error", err)
		}
		if strings.Contains(err.Error(), "merged") {
			t.Fatalf("unexpected merged wording: %v", err)
		}
	})
}

func TestMergePullDistinguishesConflictAndPendingChecks(t *testing.T) {
	falseVal := false
	for name, tc := range map[string]struct {
		state     string
		mergeable *bool
		wantCode  string
	}{
		"dirty is conflict":         {state: "dirty", mergeable: &falseVal, wantCode: "conflict"},
		"blocked is checks":         {state: "blocked", wantCode: "checks_pending"},
		"unstable is checks":        {state: "unstable", wantCode: "checks_pending"},
		"behind is checks":          {state: "behind", wantCode: "checks_pending"},
		"clean refusal is rejected": {state: "clean", wantCode: "rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, client, repo := reviewFixture(t)
			fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 8, State: "open", HeadBranch: "feature", BaseBranch: "main", Mergeable: tc.mergeable, MergeableState: tc.state})
			fake.SetMergeStatus(repo.FullName, 8, http.StatusConflict)
			err := client.MergePull(t.Context(), repo, 8, "Merge title", "")
			var ge *Error
			if !errors.As(err, &ge) || ge.Code != tc.wantCode {
				t.Fatalf("MergePull error = %v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestPullMergedReportsState(t *testing.T) {
	fake, client, repo := reviewFixture(t)
	fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 9, State: "merged", HeadBranch: "feature", BaseBranch: "main"})
	merged, err := client.PullMerged(t.Context(), repo, 9)
	if err != nil || !merged {
		t.Fatalf("PullMerged merged = %v, %v", merged, err)
	}
	fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 10, State: "open", HeadBranch: "other", BaseBranch: "main"})
	merged, err = client.PullMerged(t.Context(), repo, 10)
	if err != nil || merged {
		t.Fatalf("PullMerged open = %v, %v", merged, err)
	}
}

func TestMergePullRejectsChangedHeadSHA(t *testing.T) {
	fake, client, repo := reviewFixture(t)
	fake.UpsertPull(repo.FullName, githubtest.Pull{Number: 11, State: "open", HeadBranch: "feature", HeadSHA: "aaa", BaseBranch: "main"})
	err := client.MergePull(t.Context(), repo, 11, "Merge title", "bbb")
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != "head_changed" {
		t.Fatalf("MergePull error = %v, want head_changed", err)
	}
	if got := fake.PullsFor(repo.FullName)[0].State; got != "open" {
		t.Fatalf("pull state = %q, want open", got)
	}
	if err := client.MergePull(t.Context(), repo, 11, "Merge title", "aaa"); err != nil {
		t.Fatalf("MergePull with matching sha = %v, want nil", err)
	}
	if got := fake.PullsFor(repo.FullName)[0].State; got != "merged" {
		t.Fatalf("pull state = %q, want merged", got)
	}
}

func TestMergePullURLsRejectsEmptyList(t *testing.T) {
	svc := NewService(nil, Options{})
	err := svc.MergePullURLs(t.Context(), "ws", "project", "AP-1", "Merge title", nil, nil, nil)
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != "no_pull_request" {
		t.Fatalf("MergePullURLs error = %v, want no_pull_request", err)
	}
}

func TestMergePullPreservesNonMergeErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		wantCode string
	}{
		"auth":         {status: http.StatusForbidden, wantCode: "auth"},
		"rate_limited": {status: http.StatusTooManyRequests, wantCode: "rate_limited"},
		"unavailable":  {status: http.StatusBadGateway, wantCode: "unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, client, repo := reviewFixture(t)
			fake.UpsertPull(repo.FullName, githubtest.Pull{
				Number: 12, State: "open", HeadBranch: "feature", HeadSHA: "aaa", BaseBranch: "main", MergeableState: "blocked",
			})
			fake.SetMergeStatus(repo.FullName, 12, tc.status)
			err := client.MergePull(t.Context(), repo, 12, "Merge title", "aaa")
			var ge *Error
			if !errors.As(err, &ge) || ge.Code != tc.wantCode {
				t.Fatalf("MergePull error = %v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestMergePullDetectsHeadChangedOn405(t *testing.T) {
	fake, client, repo := reviewFixture(t)
	fake.UpsertPull(repo.FullName, githubtest.Pull{
		Number: 13, State: "open", HeadBranch: "feature", HeadSHA: "aaa", BaseBranch: "main", MergeableState: "blocked",
	})
	fake.SetMergeStatus(repo.FullName, 13, http.StatusMethodNotAllowed)
	fake.SetHook(githubtest.RouteMergePull, func() {
		list := fake.PullsFor(repo.FullName)
		for i := range list {
			if list[i].Number == 13 {
				list[i].HeadSHA = "ccc"
			}
		}
		fake.SetPulls(repo.FullName, list...)
	})
	err := client.MergePull(t.Context(), repo, 13, "Merge title", "aaa")
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != "head_changed" {
		t.Fatalf("MergePull error = %v, want head_changed", err)
	}
}
