package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBatches(t *testing.T) {
	require.Equal(t, time.Minute, fuzzTime(8))
	require.Equal(t, 30*time.Second, fuzzTime(320))
	targets := make([]target, 401)
	for i := range targets {
		targets[i] = target{"pkg", "example/pkg", fmt.Sprintf("Fuzz%d", i)}
	}
	for size, runners := range map[int]int{2: 1, 21: 2, 100: 5, 401: 8} {
		batches := split(targets[:size])
		require.Len(t, batches, runners)
		require.Equal(t, targets[:size], slices.Concat(batches...))
		for _, batch := range batches {
			require.InDelta(t, float64(size)/float64(runners), len(batch), 1)
		}
	}
}

func TestSummary(t *testing.T) {
	const events = `{"Action":"run","Package":"example/a","Test":"FuzzTitle"}
{"Action":"attr","Test":"FuzzTitle","Key":"capability","Value":"forge/title"}
{"Action":"output","Output":"fuzz: elapsed: 1s, execs: 321"}
{"Action":"pass","Test":"FuzzTitle"}
{"Action":"pass"}`
	a := target{"a", "example/a", "FuzzTitle"}
	b := target{"b", "example/b", "FuzzTitle"}
	batches := [][]target{{a}, {b}}
	files := fstest.MapFS{
		a.logfile(): {Data: []byte(events)},
		b.logfile(): {Data: []byte(strings.ReplaceAll(events, "example/a", "example/b"))},
	}
	var out strings.Builder
	require.NoError(t, summary(&out, files, batches, "42"))
	require.Contains(t, out.String(), "2/2 fuzz targets passed")
	require.Contains(t, out.String(), "| forge | 2 | 0 |")
	require.NotContains(t, out.String(), "FuzzTitle")

	for _, invalid := range []string{
		"", events + events, events + "{", strings.Replace(events, "321", "0", 1),
		strings.Replace(events, "pass", "skip", 1), strings.TrimSuffix(events, `{"Action":"pass"}`),
	} {
		require.NotEmpty(t, a.read(strings.NewReader(invalid)).failure)
	}
	delete(files, b.logfile())
	out.Reset()
	require.Error(t, summary(&out, files, batches, "42"))
	require.Contains(t, out.String(), "**fuzz-2** · 1/1 test logs missing")
	require.Contains(t, out.String(), "`b/FuzzTitle`")
	require.Contains(t, out.String(), "| — | 1 | 1 |")
	delete(files, a.logfile())
	out.Reset()
	require.Error(t, summary(&out, files, batches, "42"))
	require.Contains(t, out.String(), "0/2 fuzz targets passed")
	require.Contains(t, out.String(), "| — | 2 | 2 |")
}

func TestReproducer(t *testing.T) {
	a := target{"a", "example/a", "FuzzTitle"}
	b := target{"b", "example/b", "FuzzTitle"}
	const events = `{"Action":"run","Package":"example/b","Test":"FuzzTitle"}
{"Action":"output","Output":"title.go:5: got <draft>"}
{"Action":"output","Output":"Failing input written to testdata/fuzz/FuzzTitle/abcd"}
{"Action":"fail","Test":"FuzzTitle"}`
	input := &fstest.MapFile{Data: []byte("go test fuzz v1\nstring(\"</pre>\")\n")}
	files := fstest.MapFS{
		a.logfile():                      {Data: []byte(strings.ReplaceAll(events, "example/b", "example/a"))},
		b.logfile():                      {Data: []byte(events)},
		"a/testdata/fuzz/FuzzTitle/abcd": input,
		"b/testdata/fuzz/FuzzTitle/abcd": input,
	}
	var out strings.Builder
	require.Error(t, summary(&out, files, [][]target{{a, b}}, "42"))
	require.Contains(t, out.String(), "0/2 fuzz targets passed")
	require.Equal(t, 1, strings.Count(out.String(), "title.go:5: got &lt;draft&gt;"))
	require.Contains(t, out.String(), "&lt;/pre&gt;")
	require.Contains(t, out.String(), "gh run download 42 -n fuzz-1")
	require.Contains(t, out.String(), "go test -run '^FuzzTitle$/^abcd$' \\\n  ./a \\\n  ./b")
}

func TestSavedSeed(t *testing.T) {
	t.Chdir(t.TempDir())
	a := target{"a", "example/a", "FuzzTitle"}
	require.NoError(t, os.MkdirAll(a.corpus(), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(a.corpus(), "issue-42"), []byte("go test fuzz v1\nint(42)\n"), 0o600))
	const events = `{"Action":"run","Package":"example/a","Test":"FuzzTitle"}
{"Action":"output","Output":"failure while testing seed corpus entry: FuzzTitle/issue-42"}
{"Action":"fail","Test":"FuzzTitle"}`
	files := fstest.MapFS{a.logfile(): {Data: []byte(events)}}
	var out strings.Builder
	require.Error(t, summary(&out, files, [][]target{{a}}, "42"))
	require.Contains(t, out.String(), "Input: int(42)")
	require.Contains(t, out.String(), "'^FuzzTitle$/^issue-42$'")
	require.NotContains(t, out.String(), "gh run download")
}

func TestPanic(t *testing.T) {
	var d diagnostic
	for _, line := range []string{
		"testing.go:2078: panic: invalid title",
		"goroutine 20 [running]:",
		"runtime/debug.Stack()",
		"/go/src/runtime/debug/stack.go:26 +0x9b",
		"example.org/appkit.Must()",
		"/go/pkg/mod/appkit/must.go:12",
		"example.org/app/title.Parse(0x0)",
		"/work/app/title/parse.go:31 +0x98",
		"example.org/app/plugin.FuzzTitle.func1()",
		"/work/app/plugin/main_test.go:5",
	} {
		d.add(line, "example.org/app")
	}
	require.Equal(t, []string{"title/parse.go:31: panic: invalid title"}, d.lines)
}
