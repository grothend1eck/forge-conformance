//go:build acceptance

package forge_test

import (
	"cmp"
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
	"github.com/updatecli/updatecli/pkg/core/reports"
)

func TestForge(t *testing.T) {
	gitlab := gitLabInstance()
	github := githubInstance()
	suite := acceptance.Suite{
		"gitea@gitea":   giteaInstance("gitea", giteaImage),
		"gitea@forgejo": giteaInstance("forgejo", forgejoImage),
	}
	switch target := os.Getenv("UPDATECLI_ACCEPTANCE"); target {
	case "", "local":
		gitlab.Deferred = "containers"
	case "containers":
	case "gitlab":
		acceptance.Suite{"gitlab": gitlab}.Run(t)
		return
	case "github":
		acceptance.Suite{"github": github}.Run(t)
		return
	default:
		t.Fatalf("unknown acceptance environment %q", target)
	}
	github.Deferred = "optional sandbox"
	suite["gitlab"], suite["github"] = gitlab, github
	suite.Run(t)
}

type update struct {
	version, title, body             string
	autoMerge, draft                 bool
	deleteBranch, existingLabelsOnly bool
	label, assignee, reviewer        string
}

type project struct {
	kind, url, owner, name, branch string
	user, token                    string
}

func (p project) baseBranch() string { return p.branch }

func (p project) cli() acceptance.CLI {
	cli := acceptance.CLI{
		Env: []string{
			"FORGE=" + p.kind, "FORGE_URL=" + p.url, "OWNER=" + p.owner, "REPOSITORY=" + p.name,
			"BRANCH=" + p.branch, "FORGE_USER=" + p.user, "FORGE_TOKEN=" + p.token,
		},
		Secrets: []string{p.token, base64.StdEncoding.EncodeToString([]byte(p.user + ":" + p.token))},
	}
	if p.kind == "github" {
		cli.Env = append(cli.Env, "NO_PROXY=github.com,api.github.com")
	}
	return cli
}

func (p project) run(t *testing.T, mode string, change update) reports.Report {
	t.Helper()
	cli := p.cli()
	cli.Env = append(cli.Env, "VERSION="+change.version, "TITLE="+change.title, "BODY="+change.body,
		"AUTO_MERGE="+strconv.FormatBool(change.autoMerge), "DRAFT="+strconv.FormatBool(change.draft),
		"DELETE_BRANCH="+strconv.FormatBool(change.deleteBranch), "EXISTING_LABELS_ONLY="+strconv.FormatBool(change.existingLabelsOnly),
		"LABEL="+change.label, "ASSIGNEE="+change.assignee, "REVIEWER="+change.reviewer)
	result := cli.Pipeline(t, mode, "testdata/pullrequest.yaml")
	require.Zero(t, result.ExitCode, "updatecli pipeline %s:\n%s\n%s", mode, result.Stdout, result.Stderr)
	return result.Report(t)
}

type pullRequest struct {
	number          int64
	title, body     string
	base, head, sha string
	open, draft     bool
}

type repository interface {
	run(t *testing.T, mode string, change update) reports.Report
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
	repo.run(t, "apply", update{version: "v1"})
	require.Equal(t, before, repo.branches(t))
	require.Empty(t, repo.requests(t))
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

var customDraftPrefix = acceptance.Define("custom-draft-prefix", acceptance.Cases[repository]{
	"unknown-marker": draftWithPrefix("HOLD:", "HOLD: "+initialTitle),
	"active-marker":  draftWithPrefix("WIP:", "WIP: custom title"),
})

func draftWithPrefix(prefix, want string) func(*testing.T, repository) {
	return func(t *testing.T, repo repository) {
		repo.run(t, "apply", update{version: "v2", title: prefix + " " + initialTitle})
		draft := openRequest(t, repo, "v2")
		require.True(t, draft.draft)

		// [WIP] is known to Updatecli but isn't a draft marker on this server.
		report := repo.run(t, "apply", update{version: "v3", title: "[WIP] custom title"})
		next := openRequest(t, repo, "v3")
		require.Equal(t, draft.number, next.number)
		require.True(t, next.draft)
		require.Equal(t, want, next.title)
		require.NotNil(t, report.Actions["bump"])
		require.Equal(t, next.title, report.Actions["bump"].Title)
	}
}
