//go:build acceptance

package forge_test

import (
	"cmp"
	"encoding/base64"
	"flag"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
)

var sandboxTarget = flag.String("sandbox", "", "run against a dedicated forge sandbox")

func TestPullRequests(t *testing.T) {
	switch *sandboxTarget {
	case "":
		testContainers(t)
	case "github":
		t.Run("github", testGitHub)
	default:
		t.Fatalf("unknown forge sandbox %q", *sandboxTarget)
	}
}

type pullRequestRepository interface {
	draftRepository
	protectedRepository
}

func testPullRequests[R pullRequestRepository](t *testing.T, newRepo, protectedRepo func(*testing.T) R) {
	t.Run("publish", func(t *testing.T) { checkPublication(t, newRepo(t)) })
	t.Run("draft", func(t *testing.T) { checkDraftPreservation(t, newRepo(t)) })
	t.Run("auto-merge", func(t *testing.T) { checkAutoMerge(t, protectedRepo(t)) })
	t.Run("draft-prevents-auto-merge", func(t *testing.T) { checkDraftPreventsAutoMerge(t, newRepo(t)) })
}

type update struct {
	version, title string
	autoMerge      bool
}

func (change update) run(t *testing.T, mode, user, token string, env ...string) string {
	t.Helper()
	merge := "manual"
	if change.autoMerge {
		merge = "auto"
	}
	cli := acceptance.CLI{
		Env:     append(env, "VERSION="+change.version, "TITLE="+change.title, "MERGE="+merge),
		Secrets: []string{token, base64.StdEncoding.EncodeToString([]byte(user + ":" + token))},
	}
	result := cli.Pipeline(t, mode, "testdata/pullrequest.yaml")
	require.Zero(t, result.ExitCode, "updatecli pipeline %s:\n%s\n%s", mode, result.Stdout, result.Stderr)
	return result.Stdout
}

type pullRequest struct {
	number            int64
	title, base, head string
	sha               string
	open, draft       bool
}

type repository interface {
	run(t *testing.T, mode string, change update) string
	baseBranch() string
	branches(t *testing.T) map[string]string
	file(t *testing.T, ref string) string
	requests(t *testing.T) []pullRequest
}

const initialTitle = "Bump app to v2"

func versionFile(version string) string {
	return "version: " + version + "\nkeep: untouched\n"
}

func workingBranch(base string) string {
	return "updatecli_" + base + "_bump"
}

func openRequest(t *testing.T, repo repository, version string) pullRequest {
	t.Helper()
	requests := repo.requests(t)
	require.Len(t, requests, 1)
	pr := requests[0]
	require.True(t, pr.open)
	require.Equal(t, repo.baseBranch(), pr.base)
	require.Equal(t, workingBranch(pr.base), pr.head)
	require.NotEmpty(t, pr.sha)
	require.Equal(t, repo.branches(t)[pr.head], pr.sha)
	require.Equal(t, versionFile(version), repo.file(t, pr.sha))
	return pr
}

func checkPublication(t *testing.T, repo repository) {
	before := repo.branches(t)
	repo.run(t, "apply", update{version: "v1"})
	require.Equal(t, before, repo.branches(t))
	require.Empty(t, repo.requests(t))

	change := update{version: "v2"}
	diff := repo.run(t, "diff", change)
	require.Contains(t, diff, "version.yaml")
	require.Contains(t, diff, `updated from "v1" to "v2"`)
	require.Equal(t, before, repo.branches(t))
	require.Empty(t, repo.requests(t))

	repo.run(t, "apply", change)
	pr := openRequest(t, repo, "v2")
	require.Equal(t, initialTitle, pr.title)
	require.False(t, pr.draft)
	before[pr.head] = pr.sha
	require.Equal(t, before, repo.branches(t))

	repo.run(t, "apply", change)
	require.Equal(t, pr, openRequest(t, repo, "v2"))
	require.Equal(t, before, repo.branches(t))

	repo.run(t, "apply", update{version: "v3"})
	next := openRequest(t, repo, "v3")
	require.Equal(t, pr.number, next.number)
	require.Equal(t, "Bump app to v3", next.title)
	require.Equal(t, versionFile("v1"), repo.file(t, repo.baseBranch()))
}

type draftRepository interface {
	repository
	markDraft(t *testing.T, pr pullRequest)
}

func createDraft(t *testing.T, repo draftRepository) pullRequest {
	t.Helper()
	repo.run(t, "apply", update{version: "v2"})
	pr := openRequest(t, repo, "v2")
	repo.markDraft(t, pr)
	draft := openRequest(t, repo, "v2")
	require.Equal(t, pr.number, draft.number)
	require.True(t, draft.draft)
	require.Contains(t, draft.title, initialTitle)
	return draft
}

func checkDraftUpdate(t *testing.T, repo repository, draft pullRequest, change update) {
	t.Helper()
	report := repo.run(t, "apply", change)
	next := openRequest(t, repo, change.version)
	require.Equal(t, draft.number, next.number)
	require.True(t, next.draft)
	title := cmp.Or(change.title, "Bump app to "+change.version)
	require.Equal(t, strings.Replace(draft.title, initialTitle, title, 1), next.title)
	require.Contains(t, report, "[bump] "+next.title+"\n")
	require.Equal(t, versionFile("v1"), repo.file(t, repo.baseBranch()))
}

func checkDraftPreservation(t *testing.T, repo draftRepository) {
	draft := createDraft(t, repo)
	checkDraftUpdate(t, repo, draft, update{version: "v3"})
	checkDraftUpdate(t, repo, draft, update{version: "v4", title: "Custom title"})
}

type mergeObserver interface {
	mergeScheduled(t *testing.T, number int64) bool
}

type protectedRepository interface {
	repository
	mergeObserver
	passCheck(t *testing.T, sha string)
	waitMerged(t *testing.T, number int64)
}

func checkAutoMerge(t *testing.T, repo protectedRepository) {
	repo.run(t, "apply", update{version: "v2"})
	pr := openRequest(t, repo, "v2")
	require.False(t, repo.mergeScheduled(t, pr.number))

	repo.run(t, "apply", update{version: "v3", autoMerge: true})
	next := openRequest(t, repo, "v3")
	require.Equal(t, pr.number, next.number)
	require.True(t, repo.mergeScheduled(t, next.number))
	require.Equal(t, versionFile("v1"), repo.file(t, repo.baseBranch()))
	repo.passCheck(t, next.sha)
	repo.waitMerged(t, next.number)
	require.Equal(t, versionFile("v3"), repo.file(t, repo.baseBranch()))
}

type draftMergeRepository interface {
	draftRepository
	mergeObserver
}

func checkDraftPreventsAutoMerge(t *testing.T, repo draftMergeRepository) {
	draft := createDraft(t, repo)
	for _, change := range []update{
		{version: "v3", autoMerge: true},
		{version: "v4", title: "Custom title", autoMerge: true},
	} {
		checkDraftUpdate(t, repo, draft, change)
		require.False(t, repo.mergeScheduled(t, draft.number))
	}
}
