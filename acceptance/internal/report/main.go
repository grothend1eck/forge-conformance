// Command report compares a go test -json run with its declared subtests.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	expectedCase = "expect"
	deferred     = "deferred"
	testPassed   = "pass"
)

type declaration struct {
	suite, impl, capability string
	state, reason           string
}

type plan map[string]declaration

type run struct {
	plan       plan
	results    map[string]string
	start, end time.Time
}

var states = map[string]string{
	expectedCase: "selected",
	deferred:     "deferred",
	"gap":        "gap",
	"na":         "N/A",
	"untested":   "untested",
}

func read(r io.Reader, verbose bool) (run, error) {
	data := run{plan: make(plan), results: make(map[string]string)}
	dec := json.NewDecoder(r)
	for {
		var e struct {
			Time                                      time.Time
			Package, Test, Action, Key, Value, Output string
		}
		err := dec.Decode(&e)
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return data, err
		}
		if !e.Time.IsZero() && (data.start.IsZero() || e.Time.Before(data.start)) {
			data.start = e.Time
		}
		if e.Time.After(data.end) {
			data.end = e.Time
		}
		id := strings.TrimPrefix(e.Package, "github.com/updatecli/updatecli/acceptance/")
		if e.Test != "" {
			id += "/" + e.Test
		}
		switch e.Action {
		case "output", "build-output":
			if verbose {
				log.Print(e.Output)
			}
		case "attr":
			state, ok := strings.CutPrefix(e.Key, "acceptance.")
			if !ok {
				continue
			}
			name, reason, _ := strings.Cut(e.Value, " ")
			parts := strings.Split(name, "/")
			hasCase := state == expectedCase || state == deferred
			if states[state] == "" || len(parts) < 2 || len(parts) > 3 || (len(parts) == 3) != hasCase {
				return data, fmt.Errorf("invalid declaration: %s %s", e.Key, e.Value)
			}
			key := id + "/" + name
			if _, found := data.plan[key]; found {
				return data, fmt.Errorf("duplicate declaration: %s", key)
			}
			data.plan[key] = declaration{id, parts[0], parts[1], state, reason}
		case "run", "start":
			if data.results[id] != "" {
				return data, fmt.Errorf("duplicate run: %s", id)
			}
			data.results[id] = "incomplete"
		case testPassed, "fail", "skip":
			if data.results[id] != "incomplete" {
				return data, fmt.Errorf("unexpected %s: %s", e.Action, id)
			}
			// A package with no tests is skipped by go test.
			if e.Action == "skip" && e.Test == "" {
				delete(data.results, id)
				continue
			}
			data.results[id] = e.Action
		}
	}
}

func (r run) problems() []string {
	var problems []string
	for id, status := range r.results {
		if status != testPassed {
			problems = append(problems, status+": "+id)
		}
	}
	return problems
}

type cell struct {
	label         string
	passed, total int
}

type matrix map[string]map[string]cell

func (m matrix) print(w io.Writer) {
	rows := slices.Sorted(maps.Keys(m))
	names := slices.Sorted(maps.Keys(m[rows[0]]))
	fmt.Fprintln(w, "| Capability | "+strings.Join(names, " | ")+" |")
	fmt.Fprintln(w, "|---|"+strings.Repeat("---|", len(names)))
	for _, row := range rows {
		fmt.Fprintf(w, "| %s |", row)
		for _, name := range names {
			c := m[row][name]
			if c.total > 0 {
				c.label = fmt.Sprintf("%d/%d", c.passed, c.total)
			}
			fmt.Fprintf(w, " %s |", strings.ReplaceAll(c.label, "|", "\\|"))
		}
		fmt.Fprintln(w)
	}
}

func (r run) report(w io.Writer, expected plan) error {
	problems := r.problems()
	if !maps.Equal(expected, r.plan) {
		problems = append(problems, "test declarations changed after discovery")
	}
	suites := make(map[string]matrix)
	counts := make(map[string]int)
	passed, total := 0, 0
	for id, d := range expected {
		if suites[d.suite] == nil {
			suites[d.suite] = make(matrix)
		}
		if suites[d.suite][d.capability] == nil {
			suites[d.suite][d.capability] = make(map[string]cell)
		}
		row := suites[d.suite][d.capability]
		c, ok := row[d.impl]
		if !ok {
			counts[d.state]++
		}
		if d.state != expectedCase {
			c.label = states[d.state] + ": " + d.reason
		} else {
			c.total++
			total++
			switch r.results[id] {
			case testPassed:
				c.passed++
				passed++
			case "":
				problems = append(problems, "missing: "+id)
			}
		}
		row[d.impl] = c
	}
	if total == 0 {
		problems = append(problems, "no cases selected")
	}
	title := "Acceptance"
	if len(problems) > 0 {
		title += " failed"
	}
	fmt.Fprintf(w, "### %s: %d/%d cases passed · %s\n\n", title, passed, total, r.end.Sub(r.start).Round(time.Millisecond))
	fmt.Fprintf(w, "Selected pairs: %d · Deferred: %d · Untested: %d · Gaps: %d · N/A: %d\n",
		counts[expectedCase], counts[deferred], counts["untested"], counts["gap"], counts["na"])
	slices.Sort(problems)
	for _, problem := range problems {
		fmt.Fprintf(w, "- `%s`\n", problem)
	}
	for _, suite := range slices.Sorted(maps.Keys(suites)) {
		fmt.Fprintf(w, "\n#### %s\n\n", suite)
		suites[suite].print(w)
	}
	if len(problems) > 0 {
		return errors.New("acceptance run failed or incomplete")
	}
	return nil
}

func main() {
	log.SetFlags(0)
	fuzz := flag.Bool("fuzz", false, "summarize the fuzzrun campaign")
	flag.Parse()
	out := os.Stdout //nolint:forbidigo // Only the Markdown summary goes to stdout.
	if *fuzz {
		if err := fuzzSummary(out, io.TeeReader(os.Stdin, log.Writer())); err != nil {
			log.Fatal(err)
		}
		return
	}
	if flag.NArg() != 1 {
		log.Fatal("usage: report PLAN.json")
	}
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	discovery, err := read(f, false)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	if len(discovery.problems()) > 0 || len(discovery.plan) == 0 {
		log.Fatal("failed or empty test plan")
	}
	actual, err := read(os.Stdin, true)
	if err != nil {
		log.Fatal(err)
	}
	if err := actual.report(out, discovery.plan); err != nil {
		log.Fatal(err)
	}
}
