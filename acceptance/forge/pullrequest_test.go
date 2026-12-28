//go:build acceptance

package forge_test

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
	"github.com/updatecli/updatecli/pkg/core/reports"
)

type update struct {
	version, title, body             string
	sourceBranch, targetBranch       string
	autoMerge, draft                 bool
	deleteBranch, existingLabelsOnly bool
	assignee, reviewer               string
	labels                           []string
}

func (p project) updateCLI(t *testing.T, change update) acceptance.CLI {
	t.Helper()
	cli := p.cli()
	cli.Env = append(cli.Env, "VERSION="+change.version, "TITLE="+change.title, "BODY="+change.body,
		"SOURCE_BRANCH="+change.sourceBranch, "TARGET_BRANCH="+change.targetBranch,
		"AUTO_MERGE="+strconv.FormatBool(change.autoMerge), "DRAFT="+strconv.FormatBool(change.draft),
		"DELETE_BRANCH="+strconv.FormatBool(change.deleteBranch), "EXISTING_LABELS_ONLY="+strconv.FormatBool(change.existingLabelsOnly),
		"ASSIGNEE="+change.assignee, "REVIEWER="+change.reviewer)
	if len(change.labels) > 0 {
		labels, err := json.Marshal(change.labels)
		require.NoError(t, err)
		cli.Env = append(cli.Env, "LABELS="+string(labels))
	}
	return cli
}

func (p project) run(t *testing.T, mode string, change update) reports.Report {
	t.Helper()
	return p.updateCLI(t, change).Pipeline(t, mode, "testdata/pullrequest.yaml")
}

func (p project) requireApplyError(t *testing.T, change update, message string) {
	t.Helper()
	run := p.updateCLI(t, change).RunPipeline(t, "apply", "testdata/pullrequest.yaml")
	require.NotZero(t, run.ExitCode)
	require.Contains(t, run.Stdout+run.Stderr, message)
}

type pullRequest struct {
	number          int64
	title, body     string
	base, head, sha string
	open, draft     bool
}

type repository interface {
	run(t *testing.T, mode string, change update) reports.Report
	requireApplyError(t *testing.T, change update, message string)
	baseBranch() string
	branches(t *testing.T) map[string]string
	file(t *testing.T, ref string) string
	requests(t *testing.T) []pullRequest
}

const initialTitle = "Bump app to v2"

func workingBranch(base string) string {
	return "updatecli_" + base + "_bump"
}

func openRequest(t *testing.T, repo repository, version string) pullRequest {
	t.Helper()
	requests := repo.requests(t)
	require.Len(t, requests, 1, "expected one pull request")
	pr := requests[0]
	require.True(t, pr.open, "PR #%d is closed", pr.number)
	require.Equal(t, repo.baseBranch(), pr.base)
	require.Equal(t, workingBranch(pr.base), pr.head)
	require.NotEmpty(t, pr.sha)
	require.Equal(t, repo.branches(t)[pr.head], pr.sha)
	require.Equal(t, versionFile(version), repo.file(t, pr.sha))
	return pr
}

var publication = acceptance.Define("publish", acceptance.Cases[repository]{
	"unchanged": checkUnchanged,
	"lifecycle": checkPublication,
})

func checkUnchanged(t *testing.T, repo repository) {
	before := repo.branches(t)
	report := repo.run(t, "apply", update{version: "v1"})
	require.NotNil(t, report.Targets["version"])
	require.False(t, report.Targets["version"].Changed)
	require.Equal(t, before, repo.branches(t))
	require.Empty(t, repo.requests(t))
}

type branchOverride struct {
	repository
	missingBranchError string // Some plugins skip the action instead.
}

var missingBranch = acceptance.Define("missing-request-branch", acceptance.Cases[branchOverride]{
	"source": func(t *testing.T, r branchOverride) {
		r.check(t, update{version: "v2", sourceBranch: "absent"})
	},
	"target": func(t *testing.T, r branchOverride) {
		r.check(t, update{version: "v2", targetBranch: "absent"})
	},
})

func (r branchOverride) check(t *testing.T, change update) {
	t.Helper()
	if r.missingBranchError != "" {
		r.requireApplyError(t, change, r.missingBranchError)
	} else {
		r.run(t, "apply", change)
	}
	require.Equal(t, versionFile(change.version), r.file(t, workingBranch(r.baseBranch())))
	require.Empty(t, r.requests(t))
}

func checkPublication(t *testing.T, repo repository) {
	before := repo.branches(t)
	change := update{version: "v2"}
	diff := repo.run(t, "diff", change)
	target := diff.Targets["version"]
	require.NotNil(t, target)
	require.True(t, target.Changed)
	require.Equal(t, "v1", target.Information)
	require.Equal(t, "v2", target.NewInformation)
	require.Len(t, target.Files, 1)
	require.Equal(t, "version.yaml", filepath.Base(target.Files[0]))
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
	require.NotEqual(t, pr.sha, next.sha)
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
	require.Equal(t, pr.sha, draft.sha)
	require.Contains(t, draft.title, initialTitle)
	return draft
}

func checkDraftUpdate(t *testing.T, repo repository, draft pullRequest, change update) pullRequest {
	t.Helper()
	report := repo.run(t, "apply", change)
	next := openRequest(t, repo, change.version)
	require.Equal(t, draft.number, next.number)
	require.NotEqual(t, draft.sha, next.sha)
	require.True(t, next.draft, "PR #%d lost its draft status: %q", next.number, next.title)
	title := cmp.Or(change.title, "Bump app to "+change.version)
	require.Equal(t, strings.Replace(draft.title, initialTitle, title, 1), next.title)
	require.NotNil(t, report.Actions["bump"])
	require.Equal(t, next.title, report.Actions["bump"].Title)
	require.Equal(t, versionFile("v1"), repo.file(t, repo.baseBranch()))
	return next
}

var draftTitle = acceptance.Define("draft-title", acceptance.Cases[draftRepository]{
	"generated": func(t *testing.T, repo draftRepository) {
		checkDraftUpdate(t, repo, createDraft(t, repo), update{version: "v3"})
	},
	"custom": func(t *testing.T, repo draftRepository) {
		checkDraftUpdate(t, repo, createDraft(t, repo), update{version: "v3", title: "Custom title"})
	},
})

var customDraftPrefix = acceptance.Define("custom-draft-prefix", acceptance.Cases[protectedRepository]{
	"unknown-marker": draftWithPrefix("HOLD:", "[WIP] custom title", "HOLD: "+initialTitle, true),
	"active-marker":  draftWithPrefix("WIP:", "[WIP] custom title", "WIP: custom title", true),
	"same-marker":    draftWithPrefix("WIP:", "WIP: custom title", "WIP: custom title", true),
	"lowercase":      draftWithPrefix("wip:", "", "wip: Bump app to v3", true),
	// [WIP] is known to Updatecli but isn't a draft marker on this server.
	"client-marker": draftWithPrefix("[WIP]", "", "[WIP] Bump app to v3", false),
})

func draftWithPrefix(prefix, requested, want string, serverDraft bool) func(*testing.T, protectedRepository) {
	return func(t *testing.T, repo protectedRepository) {
		repo.run(t, "apply", update{version: "v2", title: prefix + " " + initialTitle})
		draft := openRequest(t, repo, "v2")
		require.Equal(t, serverDraft, draft.draft)

		report := repo.run(t, "apply", update{version: "v3", title: requested, autoMerge: true})
		next := openRequest(t, repo, "v3")
		require.Equal(t, draft.number, next.number)
		require.Equal(t, serverDraft, next.draft)
		require.False(t, repo.mergeScheduled(t, next.number))
		require.Equal(t, want, next.title)
		require.NotNil(t, report.Actions["bump"])
		require.Equal(t, next.title, report.Actions["bump"].Title)
	}
}
