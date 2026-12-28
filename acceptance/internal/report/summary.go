package main

import (
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

var states = map[string]string{
	expectedCase: "selected",
	deferred:     "deferred",
	"gap":        "gap",
	"na":         "N/A",
	"untested":   "untested",
}

// Only case identifiers and outcomes cross job boundaries. Test output stays
// in the job that ran the tests.
type summary struct {
	Cases      plan
	Problems   []string
	Start, End time.Time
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
	names := slices.Sorted(maps.Keys(m[rows[0]]))
	short := func(name string) string { return name[strings.LastIndexByte(name, '@')+1:] }
	uses := make(map[string]int)
	for _, name := range names {
		uses[short(name)]++
	}
	var labels []string
	title := strings.TrimPrefix(path.Base(suite), "TestSuite")
	for _, name := range names {
		var passed, total int
		for _, row := range m {
			c := row[name]
			passed += c.passed
			total += c.total
		}
		label := short(name)
		if label == "" || uses[label] > 1 {
			label = name
		}
		labels = append(labels, label)
		if total > 0 {
			title += fmt.Sprintf(" · %s %d", label, passed)
		}
		if passed < total {
			title += fmt.Sprintf("/%d", total)
		}
	}
	fmt.Fprintf(w, "\n<details>\n<summary>%s</summary>\n\n", html.EscapeString(title))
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

func (s summary) print(w io.Writer) error {
	problems := s.Problems
	suites := make(map[string]matrix)
	passed, total := 0, 0
	var missing []string
	for id, d := range s.Cases {
		executed := states[d.State] == ""
		if executed {
			total++
			switch d.State {
			case testPassed:
				passed++
			case "missing":
				log.Print("missing: ", id)
				missing = append(missing, id)
			}
		}
		if d.Suite == "" {
			continue
		}
		if suites[d.Suite] == nil {
			suites[d.Suite] = make(matrix)
		}
		if suites[d.Suite][d.Capability] == nil {
			suites[d.Suite][d.Capability] = make(map[string]cell)
		}
		row := suites[d.Suite][d.Capability]
		c := row[d.Implementation]
		c.state = d.State
		if executed {
			c.total++
			if d.State == testPassed {
				c.passed++
			}
		}
		row[d.Implementation] = c
	}
	const limit = 5
	if len(missing) <= limit {
		for _, id := range missing {
			problems = append(problems, "missing: "+id)
		}
	}
	failed := len(problems) > 0 || passed != total || total == 0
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
	if elapsed := s.End.Sub(s.Start).Round(time.Second); elapsed > 0 {
		fmt.Fprintf(w, " · %s", elapsed)
	}
	fmt.Fprintln(w)

	slices.Sort(problems)
	for i, problem := range problems {
		if i >= limit {
			log.Print(problem)
			continue
		}
		if d, ok := s.Cases[problem]; ok && len(suites) == 1 && d.Suite != "" {
			problem = strings.TrimPrefix(problem, d.Suite+"/")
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
