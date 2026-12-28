package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	capability = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	executions = regexp.MustCompile(`^fuzz: elapsed: .*execs: [1-9]`)
	corpusID   = regexp.MustCompile(`^([\w-][\w.-]*|seed#[0-9]+)$`)
)

type result struct {
	name, capability, failure, seed, input string
	generated                              bool
}

// Keep the assertion between the target's own logging and the stack or diff.
type diagnostic struct {
	lines []string
	done  bool
	frame string
}

func (d *diagnostic) add(line, module string) {
	switch {
	case strings.HasPrefix(line, "--- FAIL:"):
		*d = diagnostic{}
	case d.frame != "":
		location, _, _ := strings.Cut(line, " +")
		d.lines[0] = path.Join(d.frame, path.Base(location)) + ": " + d.lines[0]
		d.frame = ""
	case d.done && len(d.lines) == 1 && strings.HasPrefix(d.lines[0], "panic: "):
		// In Go stacks the source location follows the function name.
		if name, ok := strings.CutPrefix(line, module); ok && (strings.HasPrefix(name, "/") || strings.HasPrefix(name, ".")) {
			dir, fn := path.Split(strings.TrimPrefix(name, "/"))
			pkg, _, _ := strings.Cut(fn, ".")
			d.frame = path.Clean(dir + pkg)
		}
	case strings.HasPrefix(line, "testing.go:") && strings.Contains(line, ": panic: "):
		d.lines = []string{line[strings.Index(line, "panic: "):]}
		d.done = true
	case line == "Diff:", line == "To re-run:", strings.HasPrefix(line, "goroutine "):
		d.done = true
	case d.done, line == "", strings.HasPrefix(line, "Error Trace:"), strings.HasPrefix(line, "/"):
		return
	case strings.HasPrefix(line, "Error:") && len(d.lines) > 0:
		d.lines[len(d.lines)-1] += " " + strings.TrimSpace(strings.TrimPrefix(line, "Error:"))
	default:
		d.lines = append(d.lines, line)
		d.lines = d.lines[max(0, len(d.lines)-4):]
	}
}

func (t target) read(log io.Reader) result {
	r := result{name: t.name}
	module := strings.TrimSuffix(t.pkg, "/"+t.dir)
	var ran, fuzzed, passed, complete bool
	var detail diagnostic
	dec := json.NewDecoder(log)
	for {
		var e struct{ Action, Package, Test, Key, Value, Output, OutputType string }
		err := dec.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil || complete || (e.Package != "" && e.Package != t.pkg) {
			return result{name: t.name, failure: "Invalid test log"}
		}
		switch e.Action {
		case "run":
			if ran || e.Test != t.name || e.Package != t.pkg {
				return result{name: t.name, failure: "Unexpected fuzz target: " + e.Test}
			}
			ran = true
		case "attr":
			if e.Test == t.name && e.Key == "capability" && capability.MatchString(e.Value) {
				r.capability = e.Value
			}
		case "pass":
			complete = e.Test == ""
			passed = passed || (ran && e.Test == t.name)
		case "skip":
			r.failure = "Skipped: " + strings.Join(detail.lines, "\n")
		case "fail", "build-fail":
			r.failure = cmp.Or(strings.Join(detail.lines, "\n"), "Test failed")
		case "output", "build-output":
			line := strings.TrimSpace(e.Output)
			switch {
			case e.OutputType == "frame":
				continue
			case strings.HasPrefix(line, "fuzz:"):
				fuzzed = fuzzed || executions.MatchString(line)
			case strings.HasPrefix(line, "Failing input written to testdata/fuzz/"+t.name+"/"),
				strings.HasPrefix(line, "failure while testing seed corpus entry: "+t.name+"/"):
				if seed := path.Base(line); corpusID.MatchString(seed) {
					r.seed = seed
					r.generated = strings.HasPrefix(line, "Failing input")
				}
			case r.failure == "":
				detail.add(line, module)
			}
		}
	}
	switch {
	case r.failure == "" && (!passed || !complete):
		r.failure = "Incomplete test log"
	case r.failure == "" && !fuzzed:
		r.failure = "No fuzz executions recorded"
	}
	return r
}

func (r *result) loadInput(files fs.FS, dir string) {
	if r.seed == "" || strings.HasPrefix(r.seed, "seed#") {
		return
	}
	if !r.generated {
		files = os.DirFS(".")
	}
	input, err := fs.ReadFile(files, path.Join(dir, r.seed))
	if err != nil {
		r.failure += "\nMissing input: " + r.seed
		r.seed = ""
		return
	}
	r.input = strings.TrimSpace(strings.TrimPrefix(string(input), "go test fuzz v1\n"))
}

func excerpt(s string, limit int) string {
	s = html.EscapeString(s)
	if len(s) > limit {
		return strings.ToValidUTF8(s[:limit], "") + "…"
	}
	return s
}

func (r result) print(w io.Writer, dirs []string, artifact, runID string) {
	fmt.Fprintf(w, "\n**%s**\n\n<pre>%s", cmp.Or(r.capability, r.name), excerpt(r.failure, 480))
	if r.input != "" {
		fmt.Fprintf(w, "\n\nInput: %s", excerpt(strings.ReplaceAll(r.input, "\n", ", "), 240))
	}
	fmt.Fprintln(w, "</pre>\n\n```sh")
	if r.seed == "" {
		for _, dir := range dirs {
			fmt.Fprintf(w, "go test ./%s \\\n  -run '^$' -fuzz '^%s$' -fuzztime=1m\n", dir, r.name)
		}
	} else {
		if r.generated && runID != "" {
			fmt.Fprintf(w, "gh run download %s -n %s\n", runID, artifact)
		}
		fmt.Fprintf(w, "go test -run '^%s$/^%s$' \\\n  ./%s\n", r.name, regexp.QuoteMeta(r.seed), strings.Join(dirs, " \\\n  ./"))
	}
	fmt.Fprintln(w, "```")
}

func summary(w io.Writer, files fs.FS, batches [][]target, runID string) error {
	type count struct{ total, failed int }
	families := make(map[string]count)
	var failures strings.Builder
	var total, failed int
	for i, batch := range batches {
		artifact := fmt.Sprintf("fuzz-%d", i+1)
		// Several implementations can fail the same property on the same input.
		var issues []result
		packages := make(map[result][]string)
		var missing []string
		for _, t := range batch {
			total++
			f, err := files.Open(t.logfile())
			if err != nil {
				missing = append(missing, path.Join(t.dir, t.name))
				failed++
				continue
			}
			r := t.read(f)
			f.Close()
			family, _, _ := strings.Cut(r.capability, "/")
			family = cmp.Or(family, "other")
			c := families[family]
			c.total++
			if r.failure != "" {
				r.loadInput(files, t.corpus())
				if packages[r] == nil {
					issues = append(issues, r)
				}
				packages[r] = append(packages[r], t.dir)
				c.failed++
				failed++
			}
			families[family] = c
		}
		for _, issue := range issues {
			issue.print(&failures, packages[issue], artifact, runID)
		}
		if n := len(missing); n > 0 {
			c := families["—"]
			c.total += n
			c.failed += n
			families["—"] = c
			fmt.Fprintf(&failures, "\n**%s** · %d/%d test logs missing\n", artifact, n, len(batch))
			if n <= 3 {
				for _, name := range missing {
					fmt.Fprintf(&failures, "- `%s`\n", name)
				}
			}
		}
	}
	fmt.Fprintf(w, "<details>\n<summary>%d/%d fuzz targets passed</summary>\n\n", total-failed, total)
	fmt.Fprintln(w, "| Family | Targets | Failures |\n|---|---:|---:|")
	for _, family := range slices.Sorted(maps.Keys(families)) {
		c := families[family]
		fmt.Fprintf(w, "| %s | %d | %d |\n", family, c.total, c.failed)
	}
	fmt.Fprintln(w, "\n</details>")
	if failed > 0 {
		fmt.Fprint(w, failures.String())
		return fmt.Errorf("%d fuzz targets failed or incomplete", failed)
	}
	return nil
}
