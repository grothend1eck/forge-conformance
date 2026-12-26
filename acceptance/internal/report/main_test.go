package main

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReport(t *testing.T) {
	const events = `{"Action":"start","Package":"files"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.expect","Value":"a/write/source"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.gap","Value":"b/write read only"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.na","Value":"c/write no files"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.untested","Value":"d/write no fixture"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.deferred","Value":"e/write/source optional"}
{"Action":"attr","Package":"files","Test":"TestWrite","Key":"acceptance.deferred","Value":"e/write/override optional"}
{"Action":"run","Package":"files","Test":"TestWrite/a/write/source"}
{"Action":"pass","Package":"files","Test":"TestWrite/a/write/source"}
{"Action":"pass","Package":"files"}`
	r, err := read(strings.NewReader(events), false)
	require.NoError(t, err)
	var out strings.Builder
	require.NoError(t, r.report(&out, r.plan))
	require.Contains(t, out.String(), "Selected pairs: 1 · Deferred: 1 · Untested: 1 · Gaps: 1 · N/A: 1")
	require.Contains(t, out.String(), "| write | 1/1 | gap: read only | N/A: no files | untested: no fixture |")

	for _, status := range []string{"fail", "skip", "incomplete", ""} {
		r.results["files/TestWrite/a/write/source"] = status
		require.Error(t, r.report(io.Discard, r.plan))
	}
	r.results["files/TestWrite/a/write/source"] = "pass"
	r.results["files/TestWrite/a"] = "fail"
	out.Reset()
	require.Error(t, r.report(&out, r.plan))
	require.Contains(t, out.String(), "Acceptance failed: 1/1 cases passed")
	require.Contains(t, out.String(), "fail: files/TestWrite/a")
}

func TestFuzzSummary(t *testing.T) {
	const summary = "PASS ./a FuzzTitle 1s\n== summary ==\nPASS ./a FuzzTitle 1s\nPASS ./b FuzzTitle 2s\n"
	const footer = "2 targets: 2 PASS, 0 FAIL, 0 CRASH, 0 DEADLINE\n"
	var out strings.Builder
	require.NoError(t, fuzzSummary(&out, strings.NewReader(summary+footer)))
	require.Equal(t, 2, strings.Count(out.String(), "`FuzzTitle`"))
	for _, invalid := range []string{
		"", summary, summary + "2 targets:", summary + footer + "FAIL\n",
		summary + "2 targets: 0 PASS, 1 FAIL, 0 CRASH, 1 DEADLINE",
		strings.Replace(summary, "2s", "2s FAIL", 1) + footer,
		strings.Replace(summary, "2s", "unknown", 1) + footer,
		strings.Replace(summary, "PASS ./b", "DEADLINE ./b", 1) + footer,
		strings.Replace(summary, "./b", "./a", 1) + footer,
	} {
		require.Error(t, fuzzSummary(io.Discard, strings.NewReader(invalid)))
	}
}
