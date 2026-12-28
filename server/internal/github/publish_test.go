package github

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"still/internal/github/githubtest"
)

func TestPublishDraftPullAndTarball(t *testing.T) {
	fake := githubtest.New()
	defer fake.Close()
	fake.AddInstallation(77, false)
	repo := fake.AddRepository(77, 9001, "acme/widget", "main")
	fake.SetTarball([]byte("fake-tar-gz"))
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{ExternalID: repo.ID, InstallationID: repo.InstallationID, FullName: repo.FullName, URL: repo.URL, DefaultBranch: repo.DefaultBranch}

	archive, err := client.DownloadTarball(t.Context(), r, "main")
	if err != nil || string(archive) != "fake-tar-gz" {
		t.Fatalf("tarball=%q err=%v", archive, err)
	}
	if fake.Calls(githubtest.RouteTarball) != 1 {
		t.Fatalf("tarball calls = %d", fake.Calls(githubtest.RouteTarball))
	}

	changes := []Change{
		{Path: "src/calc.mjs", Content: []byte("export const add = (a, b) => a + b\n")},
		{Path: "old.txt", Delete: true},
	}
	pull, err := client.PublishDraftPull(t.Context(), r, "main", "STILL-12-fix", "STILL-12 Fix add", "Fixes STILL-12", changes)
	if err != nil {
		t.Fatalf("publish: %v (calls ref=%d commit=%d blob=%d tree=%d create-ref=%d pulls=%d create-pull=%d update-ref=%d)", err,
			fake.Calls(githubtest.RouteRef), fake.Calls(githubtest.RouteCommit), fake.Calls(githubtest.RouteBlob),
			fake.Calls(githubtest.RouteTree), fake.Calls(githubtest.RouteCreateRef), fake.Calls(githubtest.RoutePulls),
			fake.Calls(githubtest.RouteCreatePull), fake.Calls(githubtest.RouteUpdateRef))
	}
	if pull.Number != 1 || pull.URL == "" || pull.Branch != "STILL-12-fix" || pull.Base != "main" {
		t.Fatalf("pull=%+v", pull)
	}
	if got := fake.BranchNames(repo.FullName); len(got) != 2 {
		t.Fatalf("branches=%v", got)
	}
	pulls := fake.PullsFor(repo.FullName)
	if len(pulls) != 1 || !pulls[0].Draft || pulls[0].HeadBranch != "STILL-12-fix" || pulls[0].BaseBranch != "main" {
		t.Fatalf("pulls=%+v", pulls)
	}
	if fake.Calls(githubtest.RouteBlob) != 0 || fake.Calls(githubtest.RouteTree) != 1 || fake.Calls(githubtest.RouteCommit) != 2 {
		t.Fatalf("write calls blob=%d tree=%d commit=%d", fake.Calls(githubtest.RouteBlob), fake.Calls(githubtest.RouteTree), fake.Calls(githubtest.RouteCommit))
	}

	// A retry returns the same pull instead of opening another.
	again, err := client.PublishDraftPull(t.Context(), r, "main", "STILL-12-fix", "STILL-12 Fix add", "Fixes STILL-12", changes)
	if err != nil || again.Number != pull.Number || again.URL != pull.URL {
		t.Fatalf("again=%+v err=%v", again, err)
	}
	if len(fake.PullsFor(repo.FullName)) != 1 {
		t.Fatalf("retry opened a second pull: %+v", fake.PullsFor(repo.FullName))
	}
}

func TestPublishDraftPullRejectsBadInput(t *testing.T) {
	// Input validation happens before any network call.
	c := &Client{baseURL: "http://127.0.0.1:1"}
	r := Repo{FullName: "acme/widget"}
	if _, err := c.PublishDraftPull(t.Context(), r, "main", "main", "title", "body", []Change{{Path: "a", Content: []byte("x")}}); err == nil {
		t.Fatal("accepted branch equal to base")
	}
	if _, err := c.PublishDraftPull(t.Context(), r, "main", "x", "title", "body", nil); err == nil {
		t.Fatal("accepted empty changes")
	}
	if _, err := c.PublishDraftPull(t.Context(), r, "main", "x", "title", "body", []Change{{Path: "../a", Content: []byte("x")}}); err == nil {
		t.Fatal("accepted path traversal")
	}
}

func publisher(t *testing.T) (*githubtest.Fake, *Client, Repo) {
	t.Helper()
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.AddInstallation(77, false)
	repo := fake.AddRepository(77, 9001, "acme/widget", "main")
	client, err := NewClient(fake.AppID, fake.PrivateKeyPEM, Options{BaseURL: fake.URL()})
	if err != nil {
		t.Fatal(err)
	}
	return fake, client, Repo{ExternalID: repo.ID, InstallationID: repo.InstallationID, FullName: repo.FullName, DefaultBranch: "main"}
}

func TestRefusedPullIsFinalAndRetriesDoNotStackCommits(t *testing.T) {
	fake, client, r := publisher(t)
	publish := func(content string) (DraftPull, error) {
		return client.PublishDraftPull(t.Context(), r, "main", "WR-1-agent", "t", "b",
			[]Change{{Path: "a", Content: []byte(content)}, {Path: "old", Delete: true}})
	}
	base, _, err := client.branchRef(t.Context(), r, "main")
	if err != nil {
		t.Fatal(err)
	}
	var known *Error
	for range 3 {
		fake.FailNext(githubtest.RouteCreatePull, http.StatusUnprocessableEntity, "")
		if _, err := publish("one"); !errors.As(err, &known) || known.Code != "rejected" || known.Error() != Message("rejected") {
			t.Fatal(err)
		}
	}
	head, exists, err := client.branchRef(t.Context(), r, "WR-1-agent")
	if err != nil || !exists {
		t.Fatal(exists, err)
	}
	if _, parents := fake.Commit(r.FullName, "WR-1-agent"); !slices.Equal(parents, []string{base}) || fake.Calls(githubtest.RouteUpdateRef) != 0 {
		t.Fatal("a retry added a commit", parents)
	}
	if pull, err := publish("one"); err != nil || pull.Number != 1 {
		t.Fatal(pull, err)
	}
	if now, _, _ := client.branchRef(t.Context(), r, "WR-1-agent"); now != head {
		t.Fatal("the branch moved although nothing changed")
	}
}

func TestDifferentChangesGoOnTopOfAnExistingBranch(t *testing.T) {
	fake, client, r := publisher(t)
	publish := func(content string) error {
		_, err := client.PublishDraftPull(t.Context(), r, "main", "WR-1-agent", "t", "b", []Change{{Path: "a", Content: []byte(content)}})
		return err
	}
	fake.FailNext(githubtest.RouteCreatePull, http.StatusBadGateway, "")
	var known *Error
	if err := publish("one"); !errors.As(err, &known) || known.Code != "unavailable" {
		t.Fatal(err)
	}
	head, _, _ := client.branchRef(t.Context(), r, "WR-1-agent")
	if err := publish("two"); err != nil {
		t.Fatal(err)
	}
	if files, parents := fake.Commit(r.FullName, "WR-1-agent"); !slices.Equal(parents, []string{head}) || string(files["a"].Content) != "two" {
		t.Fatal(files, parents)
	}
}

func TestSmallTextNeedsNoBlobRequests(t *testing.T) {
	fake, client, r := publisher(t)
	want := map[string][]byte{
		"text": []byte("caf\u00e9 <b>\u2028\n"), "empty": {}, "binary": {0xff, 0xfe}, "nul": []byte("a\x00b"), "large": bytes.Repeat([]byte("x"), maxInlineFile+1),
	}
	var changes []Change
	for name, content := range want {
		changes = append(changes, Change{Path: name, Content: content})
	}
	if _, err := client.PublishDraftPull(t.Context(), r, "main", "WR-1-agent", "t", "b", changes); err != nil {
		t.Fatal(err)
	}
	files, _ := fake.Commit(r.FullName, "WR-1-agent")
	for name, content := range want {
		if !bytes.Equal(files[name].Content, content) || files[name].SHA == nil {
			t.Errorf("%s arrived as %.20q", name, files[name].Content)
		}
	}
	if n := fake.Calls(githubtest.RouteBlob); n != 4 {
		t.Fatalf("%d blob requests", n)
	}
	// Everything beyond the total goes the long way.
	changes = nil
	for i := range 30 {
		changes = append(changes, Change{Path: strings.Repeat("f", i+1), Content: bytes.Repeat([]byte("x"), maxInlineFile)})
	}
	if _, err := client.PublishDraftPull(t.Context(), r, "main", "WR-2-agent", "t", "b", changes); err != nil {
		t.Fatal(err)
	}
	if n := fake.Calls(githubtest.RouteBlob) - 4; n != 30-maxInlineAll/maxInlineFile {
		t.Fatalf("%d blob requests", n)
	}
}

// A large repository takes longer than one API request may.
func TestTarballOutlivesTheRequestTimeout(t *testing.T) {
	fake, client, r := publisher(t)
	fake.SetTarball([]byte("unused"))
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(req.URL.Path, "/tarball/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"synthetic","expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`))
			return
		}
		for range 6 {
			_, _ = w.Write([]byte("part"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer slow.Close()
	client.baseURL = slow.URL
	if _, _, err := client.installationToken(t.Context(), r.InstallationID, r.ExternalID, map[string]string{"contents": "read", "metadata": "read"}); err != nil {
		t.Fatal(err)
	}
	client.http.Timeout = 200 * time.Millisecond
	data, err := client.DownloadTarball(t.Context(), r, "main")
	if err != nil || string(data) != strings.Repeat("part", 6) {
		t.Fatalf("%q %v", data, err)
	}
	// Everything else still has the short limit.
	if _, err := client.send(t.Context(), http.MethodGet, "/tarball/", "", nil, nil); err == nil {
		t.Fatal("a normal request waited for a slow body")
	}
}

func TestTarballWithRevokedAccessEnds(t *testing.T) {
	fake, client, r := publisher(t)
	fake.SetRouteStatus(githubtest.RouteTarball, http.StatusUnauthorized, "")
	var known *Error
	if _, err := client.DownloadTarball(t.Context(), r, "main"); !errors.As(err, &known) || known.Code != "auth" {
		t.Fatal(err)
	}
	if n := fake.Calls(githubtest.RouteTarball); n != 2 {
		t.Fatalf("%d requests", n)
	}
}

func TestPublishDraftPullStacksCommitOnExistingOpenPull(t *testing.T) {
	fake, client, r := publisher(t)
	first, err := client.PublishDraftPull(t.Context(), r, "main", "WR-1-agent-11111111", "WR-1 Fix add", "body",
		[]Change{{Path: "src/calc.mjs", Content: []byte("step 1\n")}})
	if err != nil {
		t.Fatal(err)
	}
	head1, exists, err := client.branchRef(t.Context(), r, "WR-1-agent-11111111")
	if err != nil || !exists {
		t.Fatal(exists, err)
	}

	// Next loop starts from head1 and pushes a new commit onto the SAME branch & PR.
	second, err := client.PublishDraftPullFrom(t.Context(), r, "main", head1, "WR-1-agent-11111111", "WR-1 Fix add", "body",
		[]Change{{Path: "src/calc.mjs", Content: []byte("step 2\n")}, {Path: "src/test.mjs", Content: []byte("test\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if second.Number != first.Number || second.URL != first.URL {
		t.Fatalf("expected same PR, got %+v vs %+v", second, first)
	}
	if len(fake.PullsFor(r.FullName)) != 1 {
		t.Fatalf("expected 1 PR, got %+v", fake.PullsFor(r.FullName))
	}
	head2, _, err := client.branchRef(t.Context(), r, "WR-1-agent-11111111")
	if err != nil || head2 == head1 {
		t.Fatalf("expected branch tip to advance from %s, got %s (%v)", head1, head2, err)
	}
	files, parents := fake.Commit(r.FullName, "WR-1-agent-11111111")
	if !slices.Equal(parents, []string{head1}) || string(files["src/calc.mjs"].Content) != "step 2\n" || string(files["src/test.mjs"].Content) != "test\n" {
		t.Fatalf("unexpected commit2: parents=%v files=%+v", parents, files)
	}

	// Retrying loop 2 with the same commit base and changes must not stack a duplicate commit.
	updatesBefore := fake.Calls(githubtest.RouteUpdateRef)
	retry, err := client.PublishDraftPullFrom(t.Context(), r, "main", head1, "WR-1-agent-11111111", "WR-1 Fix add", "body",
		[]Change{{Path: "src/calc.mjs", Content: []byte("step 2\n")}, {Path: "src/test.mjs", Content: []byte("test\n")}})
	if err != nil || retry.Number != first.Number {
		t.Fatalf("retry=%+v err=%v", retry, err)
	}
	if fake.Calls(githubtest.RouteUpdateRef) != updatesBefore {
		t.Fatalf("retry updated ref unnecessarily")
	}
}

func TestContinuationBranchEligibility(t *testing.T) {
	fake, client, r := publisher(t)

	// Missing branch -> not continuable.
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "missing-branch"); err != nil || ok || sha != "" {
		t.Fatalf("missing: sha=%q ok=%v err=%v", sha, ok, err)
	}

	// Existing branch with no PR -> continuable.
	fake.AddBranch(r.FullName, "WR-1-no-pr", strings.Repeat("a1", 20))
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "WR-1-no-pr"); err != nil || !ok || sha != strings.Repeat("a1", 20) {
		t.Fatalf("no-pr: sha=%q ok=%v err=%v", sha, ok, err)
	}

	// Existing branch with open draft PR -> continuable.
	fake.AddBranch(r.FullName, "WR-1-open", strings.Repeat("b2", 20))
	fake.UpsertPull(r.FullName, githubtest.Pull{Number: 1, State: "open", Draft: true, HeadBranch: "WR-1-open", BaseBranch: "main"})
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "WR-1-open"); err != nil || !ok || sha != strings.Repeat("b2", 20) {
		t.Fatalf("open: sha=%q ok=%v err=%v", sha, ok, err)
	}

	// Existing branch with merged PR -> NOT continuable.
	fake.AddBranch(r.FullName, "WR-1-merged", strings.Repeat("c3", 20))
	fake.UpsertPull(r.FullName, githubtest.Pull{Number: 2, State: "merged", HeadBranch: "WR-1-merged", BaseBranch: "main"})
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "WR-1-merged"); err != nil || ok || sha != "" {
		t.Fatalf("merged: sha=%q ok=%v err=%v", sha, ok, err)
	}

	// Existing branch with closed PR -> NOT continuable.
	fake.AddBranch(r.FullName, "WR-1-closed", strings.Repeat("d4", 20))
	fake.UpsertPull(r.FullName, githubtest.Pull{Number: 3, State: "closed", HeadBranch: "WR-1-closed", BaseBranch: "main"})
	if sha, ok, err := client.ContinuationBranch(t.Context(), r, "WR-1-closed"); err != nil || ok || sha != "" {
		t.Fatalf("closed: sha=%q ok=%v err=%v", sha, ok, err)
	}
}
