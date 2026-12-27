//go:build acceptance

package forge_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
	"github.com/updatecli/updatecli/pkg/core/result"
)

type releaseRepository interface {
	createRelease(t *testing.T, tag string)
}

func (p project) releaseKind() string {
	if p.kind == "github" {
		return "githubrelease"
	}
	return p.kind + "/release"
}

func (p project) releaseLookup(t *testing.T, repo releaseRepository) lookup {
	t.Helper()
	// A backport published last must not win a semantic version comparison.
	for _, tag := range []string{"v1.8.0", "v1.10.0", "v2.0.0", "v1.9.0"} {
		repo.createRelease(t, tag)
	}
	return lookup{project: p, kind: p.releaseKind(), filter: "semver", pattern: "~1", want: "v1.10.0", other: "v1.9.0"}
}

var releases = acceptance.Define("releases", releaseCases())

func releaseCases() acceptance.Cases[lookup] {
	cases := lookupCases()
	cases["minor-range"] = func(t *testing.T, l lookup) {
		l.pattern = "~1.9.0"
		l.want, l.other = l.other, l.want
		checkLookup(t, l)
	}
	return cases
}

var emptyReleases = acceptance.Define("empty-releases", acceptance.Cases[project]{
	"no-published-release": func(t *testing.T, p project) {
		published := func(tag string) acceptance.CLI {
			l := lookup{project: p, kind: p.releaseKind(), filter: "semver", pattern: "~1", other: tag}
			cli := l.cli()
			cli.Env = append(cli.Env, "PUBLISHED_ONLY=true")
			return cli
		}
		run := published("").Pipeline(t, "diff", "testdata/source.yaml")
		require.NotZero(t, run.ExitCode)
		source := run.Report(t).Sources["selected"]
		require.NotNil(t, source)
		require.Equal(t, result.FAILURE, source.Result)
		require.Empty(t, source.Information)
		for _, tag := range []string{"v1.10.0", ""} {
			run = published(tag).Pipeline(t, "diff", "testdata/condition.yaml")
			require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
			check := run.Report(t).Conditions["exists"]
			require.NotNil(t, check)
			require.False(t, check.Pass)
		}
	},
})

var releaseAge = acceptance.Define("release-age", acceptance.Cases[lookup]{
	"all-too-recent": checkCooldown,
})

func changelog(t *testing.T, l lookup) []result.Changelog {
	t.Helper()
	cli := l.cli()
	cli.Dir = t.TempDir()
	file := filepath.Join(cli.Dir, "app.yaml")
	require.NoError(t, os.WriteFile(file, []byte(versionFile("v1.8.0")), 0o600))
	run := cli.Pipeline(t, "apply", "testdata/notes.yaml")
	require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, versionFile(l.want), string(got))
	target := run.Report(t).Targets["version"]
	require.NotNil(t, target)
	return target.Changelogs
}

func checkReleaseNotes(t *testing.T, l lookup) {
	t.Helper()
	notes := changelog(t, l)
	require.Len(t, notes, 2)
	for i, tag := range []string{l.want, l.other} {
		require.Equal(t, tag, notes[i].Title)
		require.Equal(t, "Changes in "+tag, notes[i].Body)
		require.NotEmpty(t, notes[i].URL)
	}
}

var releaseNotes = acceptance.Define("release-notes", acceptance.Cases[lookup]{
	"backport": checkReleaseNotes,
})

var tagNotes = acceptance.Define("tag-notes", acceptance.Cases[lookup]{
	"with-release": func(t *testing.T, l lookup) {
		l.pattern = ">=1.8.0, <1.11.0"
		checkReleaseNotes(t, l)
	},
	"without-release": func(t *testing.T, l lookup) {
		l.want = "v1.11.0"
		notes := changelog(t, l)
		require.Len(t, notes, 1)
		require.Equal(t, l.want, notes[0].Title)
		require.Contains(t, notes[0].URL, l.owner+"/"+l.name+"/src/tag/"+l.want)
		require.Contains(t, notes[0].Body, notes[0].URL)
	},
})

type publishedRelease struct {
	tag, title string
}

type releaseTarget struct {
	project
	releaseStore
}

type releaseStore interface {
	tagRepository
	releaseRepository
	listReleases(t *testing.T) []publishedRelease
	file(t *testing.T, ref string) string
}

var publishRelease = acceptance.Define("publish-release", acceptance.Cases[releaseTarget]{
	"existing-tag": func(t *testing.T, repo releaseTarget) {
		repo.createTag(t, "v1.2.3")
		repo.branch = "main" // A different commitish must not move the tag.
		checkPublishRelease(t, repo)
	},
	"new-tag": checkPublishRelease,
	"past-first-page": func(t *testing.T, repo releaseTarget) {
		repo.createRelease(t, "v1.2.3")
		for i := range 32 {
			repo.createRelease(t, fmt.Sprintf("v2.0.%d", i))
		}
		before := repo.listReleases(t)
		require.Len(t, before, 33)
		require.Contains(t, before[30:], publishedRelease{"v1.2.3", "v1.2.3"})
		for _, mode := range []string{"diff", "apply"} {
			run := repo.cli().Pipeline(t, mode, "testdata/publish-release.yaml")
			require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
			target := run.Report(t).Targets["release"]
			require.NotNil(t, target)
			require.Equal(t, result.SUCCESS, target.Result)
			require.Equal(t, "v1.2.3", target.Information)
			require.False(t, target.Changed)
		}
		require.Equal(t, before, repo.listReleases(t))
	},
	"missing-repository": func(t *testing.T, repo releaseTarget) {
		repo.name += "-missing"
		run := repo.cli().Pipeline(t, "diff", "testdata/publish-release.yaml")
		require.NotZero(t, run.ExitCode)
		target := run.Report(t).Targets["release"]
		require.NotNil(t, target)
		require.Equal(t, result.FAILURE, target.Result)
	},
})

func checkPublishRelease(t *testing.T, repo releaseTarget) {
	t.Helper()
	cli := repo.cli()
	for _, test := range []struct {
		mode               string
		changed, published bool
	}{
		{"diff", true, false},
		{"apply", true, true},
		{"apply", false, true},
	} {
		run := cli.Pipeline(t, test.mode, "testdata/publish-release.yaml")
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		target := run.Report(t).Targets["release"]
		require.NotNil(t, target)
		require.Equal(t, test.changed, target.Changed)
		if test.published {
			require.Equal(t, []publishedRelease{{"v1.2.3", "Release 1.2.3"}}, repo.listReleases(t))
			require.Equal(t, versionFile("v1"), repo.file(t, "v1.2.3"))
		} else {
			require.Empty(t, repo.listReleases(t))
		}
	}
}
