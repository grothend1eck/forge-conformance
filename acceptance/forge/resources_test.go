//go:build acceptance

package forge_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		report := p.cli().Pipeline(t, "diff", "testdata/checkout.yaml")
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

type publicProject struct {
	project
	latest     string
	makePublic func(*testing.T)
}

var anonymousRead = acceptance.Define("anonymous-read", acceptance.Cases[publicProject]{
	"public-repository": func(t *testing.T, p publicProject) {
		cli := p.cli()
		const manifest = "testdata/public.yaml"
		require.NotZero(t, cli.RunPipeline(t, "diff", manifest).ExitCode)
		p.makePublic(t)
		run := cli.RunPipeline(t, "diff", manifest)
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		const localURL = "WARNING: inferring the package url: repository url: a local or missing host has no package url\n"
		output := strings.ReplaceAll(run.Stdout+run.Stderr, localURL, "")
		require.NotContains(t, output, "WARNING:")
		require.NotContains(t, output, "ERROR:")
		report := run.Report(t)
		for key, want := range map[string]string{
			"tag": "v1.10.0", "latest": p.latest, "mirror": p.latest,
			"release": "v1.9.0", "version": versionFile("v1"),
		} {
			require.NotNil(t, report.Sources[key], key)
			require.Equal(t, want, report.Sources[key].Information, key)
		}
		require.NotNil(t, report.Sources["branch"])
		require.Contains(t, []string{"main", "stable"}, report.Sources["branch"].Information)
		require.NotNil(t, report.Sources["readme"])
		require.NotEmpty(t, report.Sources["readme"].Information)
		require.NotEqual(t, report.Sources["version"].Information, report.Sources["readme"].Information)
		for _, key := range []string{"branch", "main", "tag", "latest", "missing", "release", "explicit", "readme", "version"} {
			require.NotNil(t, report.Conditions[key], key)
			require.True(t, report.Conditions[key].Pass, key)
		}
		for _, key := range []string{"readme", "version"} {
			require.NotNil(t, report.Targets[key], key)
			require.Equal(t, result.SUCCESS, report.Targets[key].Result, key)
			require.False(t, report.Targets[key].Changed, key)
		}
	},
})

type lookup struct {
	project
	kind, filter, pattern string
	want, other           string
	missingRepoError      string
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
	report := cli.Pipeline(t, "apply", "testdata/lookup.yaml")
	require.NotNil(t, report.Sources["selected"])
	require.Equal(t, l.want, report.Sources["selected"].Information)
	require.Len(t, report.Conditions, 3)
	for _, key := range []string{"from-source", "explicit", "absent"} {
		require.NotNil(t, report.Conditions[key])
		require.True(t, report.Conditions[key].Pass, "%s: %s", key, report.Conditions[key].Description)
	}
	data, err := os.ReadFile(filepath.Join(cli.Dir, "SELECTED"))
	require.NoError(t, err)
	require.Equal(t, l.want, string(data))
}

func checkSourceFailure(t *testing.T, cli acceptance.CLI) {
	t.Helper()
	run := cli.RunPipeline(t, "diff", "testdata/source.yaml")
	require.NotZero(t, run.ExitCode)
	source := run.Report(t).Sources["selected"]
	require.NotNil(t, source)
	require.Equal(t, result.FAILURE, source.Result)
	require.Empty(t, source.Information)
}

func checkCooldown(t *testing.T, l lookup) {
	t.Helper()
	cli := l.cli()
	cli.Env = append(cli.Env, "MINIMUM_AGE=100y")
	source := cli.Pipeline(t, "diff", "testdata/source.yaml").Sources["selected"]
	require.NotNil(t, source)
	require.Equal(t, result.SKIPPED, source.Result)
	require.Empty(t, source.Information)
}

func lookupCases() acceptance.Cases[lookup] {
	return acceptance.Cases[lookup]{
		"selection-and-conditions": checkLookup,
		"no-match": func(t *testing.T, l lookup) {
			l.filter, l.pattern = "regex", "^does-not-exist$"
			checkSourceFailure(t, l.cli())
		},
		"missing-repository": func(t *testing.T, l lookup) {
			l.name += "-missing"
			checkSourceFailure(t, l.cli())
			l.filter, l.pattern = "", ""
			checkSourceFailure(t, l.cli())
			condition := l.cli().RunPipeline(t, "diff", "testdata/condition.yaml")
			require.NotZero(t, condition.ExitCode)
			check := condition.Report(t).Conditions["exists"]
			require.NotNil(t, check)
			require.Equal(t, result.FAILURE, check.Result)
			require.False(t, check.Pass)
			if l.missingRepoError != "" {
				require.Contains(t, condition.Stdout+condition.Stderr, "\t"+l.missingRepoError+"\n")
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
		checkSourceFailure(t, l.cli())
	}
	cases["missing-version"] = func(t *testing.T, l lookup) {
		l.pattern = "v0.3.11"
		checkSourceFailure(t, l.cli())
	}
	cases["empty-tag"] = func(t *testing.T, l lookup) {
		l.other = ""
		condition := l.cli().Pipeline(t, "diff", "testdata/condition.yaml").Conditions["exists"]
		require.NotNil(t, condition)
		require.False(t, condition.Pass)
	}
	cases["exact-version"] = func(t *testing.T, l lookup) {
		l.pattern = "1.9.0"
		source := l.cli().Pipeline(t, "diff", "testdata/source.yaml").Sources["selected"]
		require.NotNil(t, source)
		require.Equal(t, "v1.9.0", source.Information)
	}
	return cases
}

func (p project) branchLookup() lookup {
	return lookup{project: p, kind: p.kind + "/branch", filter: "regex", pattern: "^stable$", want: "stable", other: "main"}
}

func (p project) tagLookup(t *testing.T, createTag func(*testing.T, string)) lookup {
	t.Helper()
	for _, tag := range []string{"v1.10.0", "v1.9.0", "v2.0.0"} {
		createTag(t, tag)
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
