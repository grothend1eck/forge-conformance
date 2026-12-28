// Command report compares a go test -json run with its declared subtests.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"os"
	"path"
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
	suite, impl, capability, state string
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
			parts := strings.Split(e.Value, "/")
			hasCase := state == expectedCase || state == deferred
			if states[state] == "" || len(parts) < 2 || len(parts) > 3 || (len(parts) == 3) != hasCase {
				return data, fmt.Errorf("invalid declaration: %s %s", e.Key, e.Value)
			}
			key := id + "/" + e.Value
			if _, found := data.plan[key]; found {
				return data, fmt.Errorf("duplicate declaration: %s", key)
			}
			data.plan[key] = declaration{id, parts[0], parts[1], state}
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
	failed := make(map[string]string)
	for id, status := range r.results {
		if status != testPassed {
			failed[id] = status
		}
	}
	// Go also reports a failed subtest on each of its parents.
	for id := range failed {
		for dir := path.Dir(id); dir != "." && dir != "/"; dir = path.Dir(dir) {
			delete(failed, dir)
		}
	}
	var problems []string
	for id, status := range failed {
		if status != "fail" {
			id = status + ": " + id
		}
		problems = append(problems, id)
	}
	return problems
}

type cell struct {
	state         string
	passed, total int
}

func (c cell) String() string {
	if c.total == 0 {
		return states[c.state]
	}
	score := fmt.Sprintf("%d/%d", c.passed, c.total)
	if c.passed < c.total {
		return "**" + score + "**"
	}
	return score
}

type matrix map[string]map[string]cell

func (m matrix) print(w io.Writer, suite string) {
	rows := slices.Sorted(maps.Keys(m))
	providers := slices.Sorted(maps.Keys(m[rows[0]]))
	short := func(name string) string { return name[strings.LastIndexByte(name, '@')+1:] }
	uses := make(map[string]int)
	for _, name := range providers {
		uses[short(name)]++
	}
	var names, labels []string
	summary := strings.TrimPrefix(path.Base(suite), "Test")
	for _, name := range providers {
		var passed, total int
		var isDeferred bool
		for _, row := range m {
			c := row[name]
			passed += c.passed
			total += c.total
			isDeferred = isDeferred || c.state == deferred
		}
		if total == 0 && isDeferred {
			continue
		}
		label := short(name)
		if label == "" || uses[label] > 1 {
			label = name
		}
		names = append(names, name)
		labels = append(labels, label)
		if total > 0 {
			summary += fmt.Sprintf(" · %s %d", label, passed)
		}
		if passed < total {
			summary += fmt.Sprintf("/%d", total)
		}
	}
	if len(names) == 0 {
		return
	}
	fmt.Fprintf(w, "\n<details>\n<summary>%s</summary>\n\n", html.EscapeString(summary))
	fmt.Fprintln(w, "| Capability | "+strings.Join(labels, " | ")+" |")
	fmt.Fprintln(w, "|---|"+strings.Repeat(":---:|", len(names)))
	for _, row := range rows {
		fmt.Fprintf(w, "| %s |", strings.ReplaceAll(row, "-", " "))
		for _, name := range names {
			fmt.Fprintf(w, " %s |", m[row][name])
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w, "\n</details>")
}

func (r run) report(w io.Writer, expected plan) error {
	problems := r.problems()
	if !maps.Equal(expected, r.plan) {
		problems = append(problems, "test declarations changed after discovery")
	}
	suites := make(map[string]matrix)
	passed, total := 0, 0
	var missing []string
	for id, d := range expected {
		if suites[d.suite] == nil {
			suites[d.suite] = make(matrix)
		}
		if suites[d.suite][d.capability] == nil {
			suites[d.suite][d.capability] = make(map[string]cell)
		}
		row := suites[d.suite][d.capability]
		c := row[d.impl]
		c.state = d.state
		if d.state == expectedCase {
			c.total++
			total++
			switch r.results[id] {
			case testPassed:
				c.passed++
				passed++
			case "":
				log.Print("missing: ", id)
				missing = append(missing, id)
			}
		}
		row[d.impl] = c
	}
	if total == 0 {
		problems = append(problems, "no cases selected")
	}
	const limit = 5
	if len(missing) <= limit {
		for _, id := range missing {
			problems = append(problems, "missing: "+id)
		}
	}
	failed := len(problems) > 0 || len(missing) > 0
	if failed {
		fmt.Fprint(w, "**Failed**")
		if passed < total && len(missing) < total {
			fmt.Fprintf(w, " · %d/%d passed", passed, total)
		}
		if len(missing) > 1 {
			fmt.Fprintf(w, " · %d missing", len(missing))
		}
	} else {
		fmt.Fprintf(w, "**%d/%d passed**", passed, total)
	}
	if elapsed := r.end.Sub(r.start).Round(time.Second); elapsed > 0 {
		fmt.Fprintf(w, " · %s", elapsed)
	}
	fmt.Fprintln(w)

	slices.Sort(problems)
	for i, problem := range problems {
		if i >= limit {
			log.Print(problem)
			continue
		}
		if d, ok := expected[problem]; ok && len(suites) == 1 {
			problem = strings.TrimPrefix(problem, d.suite+"/")
		}
		fmt.Fprintf(w, "- `%s`\n", problem)
	}
	if len(problems) > limit {
		fmt.Fprintf(w, "- %d more in the log\n", len(problems)-limit)
	}
	for _, suite := range slices.Sorted(maps.Keys(suites)) {
		suites[suite].print(w, suite)
	}
	if failed {
		return errors.New("acceptance run failed or incomplete")
	}
	return nil
}

func main() {
	log.SetFlags(0)
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: report PLAN.json")
	}
	out := os.Stdout //nolint:forbidigo // Only the Markdown summary goes to stdout.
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
