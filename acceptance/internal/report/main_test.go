package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReport(t *testing.T) {
	const events = `{"Action":"start","Package":"files","Time":"2026-01-01T10:00:00Z"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.expect","Value":"yaml/write/source"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.gap","Value":"yaml/append"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.na","Value":"yaml/format"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.untested","Value":"yaml/delete"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.deferred","Value":"remote/write/source"}
{"Action":"run","Package":"files","Test":"TestWrite/yaml/write/source"}
{"Action":"pass","Package":"files","Test":"TestWrite/yaml/write/source"}
{"Action":"pass","Package":"files","Time":"2026-01-01T10:01:02.173Z"}`
	r, err := read(strings.NewReader(events), false)
	require.NoError(t, err)
	var out strings.Builder
	require.NoError(t, r.report(&out, r.plan))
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

	const id = "files/TestWrite/yaml/write/source"
	for _, status := range []string{"fail", "skip", "incomplete", ""} {
		r.results[id] = status
		out.Reset()
		require.Error(t, r.report(&out, r.plan))
		require.Contains(t, out.String(), "yaml/write/source")
	}
	r.results[id] = "pass"
	r.results["files/TestWrite/yaml"] = "fail"
	r.results["files/TestWrite"] = "fail"
	r.results["files"] = "fail"
	out.Reset()
	require.Error(t, r.report(&out, r.plan))
	require.Contains(t, out.String(), "**Failed** · 1m2s\n- `files/TestWrite/yaml`")
	require.Equal(t, 1, strings.Count(out.String(), "- `"))
}

func TestMatrix(t *testing.T) {
	m := matrix{"write": {
		"client@local": {passed: 1, total: 1},
		"local":        {state: "gap"},
		"remote":       {state: deferred},
	}}
	var out strings.Builder
	m.print(&out, "files/TestWrite")
	require.Contains(t, out.String(), "| Capability | client@local | local |")
	require.Contains(t, out.String(), "| write | 1/1 | gap |")

	delete(m["write"], "local")
	m["write"]["other@local"] = cell{state: "gap"}
	out.Reset()
	m.print(&out, "files/TestWrite")
	require.Contains(t, out.String(), "| Capability | client@local | other@local |")
}
