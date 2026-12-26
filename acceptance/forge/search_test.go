//go:build acceptance

package forge_test

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
)

type searchFixture struct {
	project
	query, other string
}

var search = acceptance.Define("repository-search", acceptance.Cases[searchFixture]{
	"matching-branch": func(t *testing.T, s searchFixture) {
		cli := s.cli()
		cli.Env = append(cli.Env, "SEARCH="+s.query, "MATCH=^"+regexp.QuoteMeta(s.branch)+"$", "LIMIT=0")
		run := cli.Pipeline(t, "diff", "testdata/search.yaml")
		require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
		source := run.Report(t).Sources["current"]
		require.NotNil(t, source)
		require.Equal(t, versionFile("v1"), source.Information)
		require.Equal(t, s.branch, source.Scm.Branch.Source)
		require.Contains(t, source.Scm.URL, s.owner+"/"+s.name)
	},
	"limit": func(t *testing.T, s searchFixture) {
		for _, limit := range []int{1, 0} {
			cli := s.cli()
			pattern := "^(" + regexp.QuoteMeta(s.other) + "|" + regexp.QuoteMeta(s.branch) + ")$"
			cli.Env = append(cli.Env, "SEARCH="+s.query, "MATCH="+pattern, "LIMIT="+strconv.Itoa(limit))
			run := cli.Pipeline(t, "diff", "testdata/search.yaml")
			require.Zero(t, run.ExitCode, "%s\n%s", run.Stdout, run.Stderr)
			var got []string
			for _, report := range run.Reports(t) {
				source := report.Sources["current"]
				require.NotNil(t, source)
				got = append(got, source.Scm.Branch.Source)
			}
			if limit == 0 {
				require.ElementsMatch(t, []string{s.other, s.branch}, got)
			} else {
				require.Len(t, got, limit)
				require.Contains(t, []string{s.other, s.branch}, got[0])
			}
		}
	},
})
