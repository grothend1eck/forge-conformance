package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStandalone(t *testing.T) {
	list := `{"Action":"output","Package":"cli","Output":"TestVersion\n"}
{"Action":"output","Package":"cli","Output":"TestSuiteFlags\n"}
{"Action":"output","Package":"github.com/updatecli/updatecli/acceptance/internal/report","Output":"TestReport\n"}`
	expected := make(plan)
	require.NoError(t, expected.addTests(strings.NewReader(list)))
	require.Equal(t, plan{"cli/TestVersion": {State: expectedCase}}, expected)

	r, err := read(strings.NewReader(`{"Action":"run","Package":"cli","Test":"TestVersion"}
{"Action":"pass","Package":"cli","Test":"TestVersion"}`), false)
	require.NoError(t, err)
	var out strings.Builder
	require.NoError(t, r.check(expected).print(&out))
	require.Equal(t, "**1/1 passed**\n", out.String())
	delete(r.results, "cli/TestVersion")
	require.Error(t, r.check(expected).print(io.Discard))
}

func TestReport(t *testing.T) {
	const events = `{"Action":"start","Package":"files","Time":"2026-01-01T10:00:00Z"}
{"Action":"attr","Package":"files","Test":"TestSuiteWrite","Key":"acceptance.expect","Value":"yaml/write/source"}
{"Action":"attr","Package":"files","Test":"TestSuiteWrite","Key":"acceptance.gap","Value":"yaml/append"}
{"Action":"attr","Package":"files","Test":"TestSuiteWrite","Key":"acceptance.na","Value":"yaml/format"}
{"Action":"attr","Package":"files","Test":"TestSuiteWrite","Key":"acceptance.untested","Value":"yaml/delete"}
{"Action":"run","Package":"files","Test":"TestSuiteWrite/yaml/write/source"}
{"Action":"pass","Package":"files","Test":"TestSuiteWrite/yaml/write/source"}
{"Action":"pass","Package":"files","Time":"2026-01-01T10:01:02.173Z"}`
	r, err := read(strings.NewReader(events), false)
	require.NoError(t, err)
	var out strings.Builder
	require.NoError(t, r.check(r.plan).print(&out))
	require.Equal(t, `**1/1 passed** · 1m2s

<details>
<summary>Write · yaml 1</summary>

| Capability | yaml |
|---|:---:|
| append | gap |
| delete | untested |
| format | N/A |
| write | 1/1 |

</details>
`, out.String())

	const id = "files/TestSuiteWrite/yaml/write/source"
	for _, status := range []string{"fail", "skip", "incomplete", ""} {
		r.results[id] = status
		out.Reset()
		require.Error(t, r.check(r.plan).print(&out))
		require.Contains(t, out.String(), "yaml/write/source")
	}
	r.results[id] = "pass"
	r.results["files/TestSuiteWrite/yaml"] = "fail"
	r.results["files/TestSuiteWrite"] = "fail"
	r.results["files"] = "fail"
	out.Reset()
	require.Error(t, r.check(r.plan).print(&out))
	require.Contains(t, out.String(), "**Failed** · 1m2s\n- `files/TestSuiteWrite/yaml`")
	require.Equal(t, 1, strings.Count(out.String(), "- `"))
}

func TestMatrix(t *testing.T) {
	m := matrix{"write": {
		"client@local": {passed: 1, total: 1},
		"local":        {state: "gap"},
		"remote":       {state: deferred},
	}}
	var out strings.Builder
	m.print(&out, "files/TestSuiteWrite")
	require.Contains(t, out.String(), "| Capability | client@local | local | remote |")
	require.Contains(t, out.String(), "| write | 1/1 | gap | deferred |")

	delete(m["write"], "local")
	m["write"]["other@local"] = cell{state: "gap"}
	out.Reset()
	m.print(&out, "files/TestSuiteWrite")
	require.Contains(t, out.String(), "| Capability | client@local | other@local | remote |")
}

func TestCombine(t *testing.T) {
	const suite = "images/TestSuiteImages"
	local := suite + "/local/digest/tag"
	hosted := suite + "/hosted/digest/tag"
	p := plan{
		local:  {suite, "local", "digest", expectedCase},
		hosted: {suite, "hosted", "digest", deferred},
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	r := run{plan: p, results: map[string]string{local: testPassed}}
	require.NoError(t, r.check(p).save(a))
	delete(p, local)
	p[hosted] = declaration{suite, "hosted", "digest", expectedCase}
	require.Equal(t, map[string]bool{"images": true}, p.packages())
	r.results = map[string]string{hosted: testPassed}
	require.NoError(t, r.check(p).save(b))

	for _, files := range [][]string{{a, b}, {b, a}} {
		var out strings.Builder
		require.NoError(t, combine(&out, files, false))
		require.Contains(t, out.String(), "**2/2 passed**")
		require.Contains(t, out.String(), "| digest | 1/1 | 1/1 |")
	}
	require.Error(t, combine(io.Discard, []string{a, a}, false))
	require.Error(t, combine(io.Discard, []string{a}, true))
}
