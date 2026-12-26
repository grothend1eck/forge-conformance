//go:build acceptance

package forge_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
	"github.com/updatecli/updatecli/pkg/core/result"
)

var checkout = acceptance.Define("checkout", acceptance.Cases[project]{
	"source-condition-target": func(t *testing.T, p project) {
		cli := p.cli()
		run := cli.Pipeline(t, "diff", "testdata/checkout.yaml")
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		report := run.Report(t)
		require.NotNil(t, report.Sources["current"])
		require.Equal(t, p.branch, report.Sources["current"].Scm.Branch.Source)
		require.Equal(t, versionFile("v1"), report.Sources["current"].Information)
		require.NotNil(t, report.Conditions["matches"])
		require.Equal(t, p.branch, report.Conditions["matches"].Scm.Branch.Source)
		require.True(t, report.Conditions["matches"].Pass)
		require.NotNil(t, report.Targets["unchanged"])
		require.Equal(t, p.branch, report.Targets["unchanged"].Scm.Branch.Source)
		require.Equal(t, result.SUCCESS, report.Targets["unchanged"].Result)
		require.False(t, report.Targets["unchanged"].Changed)
	},
})

type lookup struct {
	project
	kind, filter, pattern string
	want, other           string
}

func (l lookup) cli() acceptance.CLI {
	cli := l.project.cli()
	cli.Env = append(cli.Env, "KIND="+l.kind, "FILTER="+l.filter, "PATTERN="+l.pattern, "OTHER="+l.other)
	return cli
}

func checkLookup(t *testing.T, l lookup) {
	t.Helper()
	cli := l.cli()
	cli.Dir = t.TempDir()
	run := cli.Pipeline(t, "apply", "testdata/lookup.yaml")
	require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
	data, err := os.ReadFile(filepath.Join(cli.Dir, "SELECTED"))
	require.NoError(t, err)
	require.Equal(t, l.want, string(data))
	report := run.Report(t)
	require.NotNil(t, report.Sources["selected"])
	require.Equal(t, l.want, report.Sources["selected"].Information)
	require.Len(t, report.Conditions, 3)
	for _, key := range []string{"from-source", "explicit", "absent"} {
		require.NotNil(t, report.Conditions[key])
		require.True(t, report.Conditions[key].Pass, "%s: %s", key, report.Conditions[key].Description)
	}
}

func checkSourceFailure(t *testing.T, l lookup) {
	t.Helper()
	run := l.cli().Pipeline(t, "diff", "testdata/source.yaml")
	require.NotZero(t, run.ExitCode)
	source := run.Report(t).Sources["selected"]
	require.NotNil(t, source)
	require.Equal(t, result.FAILURE, source.Result)
	require.Empty(t, source.Information)
}

func checkCooldown(t *testing.T, l lookup) {
	t.Helper()
	cli := l.cli()
	cli.Env = append(cli.Env, "MINIMUM_AGE=7d")
	run := cli.Pipeline(t, "diff", "testdata/source.yaml")
	require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
	source := run.Report(t).Sources["selected"]
	require.NotNil(t, source)
	require.Equal(t, result.SKIPPED, source.Result)
	require.Empty(t, source.Information)
}

func lookupCases() acceptance.Cases[lookup] {
	return acceptance.Cases[lookup]{
		"selection-and-conditions": checkLookup,
		"no-match": func(t *testing.T, l lookup) {
			l.filter, l.pattern = "regex", "^does-not-exist$"
			checkSourceFailure(t, l)
		},
		"missing-repository": func(t *testing.T, l lookup) {
			l.name += "-missing"
			checkSourceFailure(t, l)
			condition := l.cli().Pipeline(t, "diff", "testdata/condition.yaml")
			require.NotZero(t, condition.ExitCode)
			check := condition.Report(t).Conditions["exists"]
			require.NotNil(t, check)
			require.False(t, check.Pass)
			switch l.kind {
			case "gitea/tag":
				require.Contains(t, condition.Stdout+condition.Stderr, "looking for Gitea tag: Not Found")
			case "gitea/release":
				require.Contains(t, condition.Stdout+condition.Stderr, "looking for Gitea release: Not Found")
			}
		},
	}
}

var (
	branches  = acceptance.Define("branches", lookupCases())
	tags      = acceptance.Define("tags", tagCases())
	branchAge = acceptance.Define("branch-age", acceptance.Cases[lookup]{"all-too-recent": checkCooldown})
	tagAge    = acceptance.Define("tag-age", acceptance.Cases[lookup]{"all-too-recent": checkCooldown})
	latestTag = acceptance.Define("latest-tag", acceptance.Cases[lookup]{
		"over-100-tags": func(t *testing.T, l lookup) {
			checkLookup(t, l)
			l.filter, l.pattern = "latest", "latest"
			checkLookup(t, l)

			// Also select the tag at the far end of the list as a source.
			l.filter, l.pattern = "semver", l.other
			l.want, l.other = l.other, l.want
			checkLookup(t, l)
		},
	})
)

func tagCases() acceptance.Cases[lookup] {
	cases := lookupCases()
	cases["missing-range"] = func(t *testing.T, l lookup) {
		l.pattern = "~0"
		checkSourceFailure(t, l)
	}
	cases["missing-version"] = func(t *testing.T, l lookup) {
		l.pattern = "v0.3.11"
		checkSourceFailure(t, l)
	}
	cases["empty-tag"] = func(t *testing.T, l lookup) {
		l.other = ""
		run := l.cli().Pipeline(t, "diff", "testdata/condition.yaml")
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		condition := run.Report(t).Conditions["exists"]
		require.NotNil(t, condition)
		require.False(t, condition.Pass)
	}
	cases["exact-version"] = func(t *testing.T, l lookup) {
		l.pattern = "1.9.0"
		run := l.cli().Pipeline(t, "diff", "testdata/source.yaml")
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		source := run.Report(t).Sources["selected"]
		require.NotNil(t, source)
		require.Equal(t, "v1.9.0", source.Information)
	}
	return cases
}

func (p project) branchLookup() lookup {
	return lookup{project: p, kind: p.kind + "/branch", filter: "regex", pattern: "^stable$", want: "stable", other: "main"}
}

type tagRepository interface {
	createTag(t *testing.T, tag string)
}

func (p project) tagLookup(t *testing.T, repo tagRepository) lookup {
	t.Helper()
	for _, tag := range []string{"v1.10.0", "v1.9.0", "v2.0.0"} {
		repo.createTag(t, tag)
	}
	return lookup{project: p, kind: p.kind + "/tag", filter: "semver", pattern: "~1", want: "v1.10.0", other: "v1.9.0"}
}

// Push the whole history at once instead of issuing a request per tag.
func (p project) pushTags(t *testing.T) {
	t.Helper()
	auth := &githttp.BasicAuth{Username: p.user, Password: p.token}
	repo, err := git.CloneContext(t.Context(), memory.NewStorage(), nil, &git.CloneOptions{
		URL: p.url + "/" + p.owner + "/" + p.name + ".git", Auth: auth,
	})
	require.NoError(t, err)
	head, err := repo.Head()
	require.NoError(t, err)
	for i := range 101 {
		_, err := repo.CreateTag(fmt.Sprintf("v3.0.%d", i), head.Hash(), nil)
		require.NoError(t, err)
	}
	require.NoError(t, repo.PushContext(t.Context(), &git.PushOptions{
		Auth: auth, RefSpecs: []config.RefSpec{"refs/tags/*:refs/tags/*"},
	}))
}
