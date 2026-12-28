// Command report compares a go test -json run with its declared subtests.
package main

import (
	"cmp"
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
	root         = "github.com/updatecli/updatecli/acceptance/"
)

type declaration struct {
	Suite, Implementation, Capability, State string
}

type plan map[string]declaration

type run struct {
	plan       plan
	results    map[string]string
	start, end time.Time
}

func standalone(pkg, name string) bool {
	return !strings.HasPrefix(pkg, root+"internal/") && !strings.Contains(name, "/") &&
		strings.HasPrefix(name, "Test") && !strings.HasPrefix(name, "TestSuite")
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
		id := strings.TrimPrefix(e.Package, root)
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
			if standalone(e.Package, e.Test) {
				data.plan[id] = declaration{State: expectedCase}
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

func (r run) check(expected plan) summary {
	s := summary{Cases: maps.Clone(expected), Start: r.start, End: r.end, Problems: r.problems()}
	if !maps.Equal(expected, r.plan) {
		s.Problems = append(s.Problems, "test declarations changed after discovery")
	}
	var selected int
	for id, d := range expected {
		if d.State == expectedCase {
			selected++
			d.State = cmp.Or(r.results[id], "missing")
			s.Cases[id] = d
		} else if r.results[id] != "" {
			s.Problems = append(s.Problems, "unexpected execution: "+id)
		}
	}
	if selected == 0 {
		s.Problems = append(s.Problems, "no cases selected")
	}
	return s
}

// Go's -list reports top-level tests without executing their bodies.
func (p plan) addTests(r io.Reader) error {
	dec := json.NewDecoder(r)
	for dec.More() {
		var e struct{ Action, Package, Output string }
		if err := dec.Decode(&e); err != nil {
			return err
		}
		name := strings.TrimSpace(e.Output)
		if e.Action == "output" && standalone(e.Package, name) {
			p[strings.TrimPrefix(e.Package, root)+"/"+name] = declaration{State: expectedCase}
		}
	}
	return nil
}

func discover(file, tests string) (plan, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	discovery, err := read(f, false)
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(discovery.problems()) > 0 {
		return nil, errors.New("failed test discovery")
	}
	if tests != "" {
		f, err := os.Open(tests)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if err := discovery.plan.addTests(f); err != nil {
			return nil, err
		}
	}
	return discovery.plan, nil
}

func main() {
	log.SetFlags(0)
	tests := flag.String("tests", "", "go test -json -list output for standalone tests")
	save := flag.String("save", "", "save results for a combined summary")
	merge := flag.Bool("merge", false, "combine results from separate jobs")
	failed := flag.Bool("failed", false, "an upstream job failed")
	packages := flag.Bool("packages", false, "list packages with selected cases")
	flag.Parse()
	var out io.Writer = os.Stdout //nolint:forbidigo // Output is consumed by GitHub Actions.
	if *merge {
		if err := combine(out, flag.Args(), *failed); err != nil {
			log.Fatal(err)
		}
		return
	}
	if flag.NArg() != 1 {
		log.Fatal("usage: report [flags] PLAN.json")
	}
	expected, err := discover(flag.Arg(0), *tests)
	if err != nil {
		log.Fatal(err)
	}
	if *packages {
		names := expected.packages()
		if len(names) == 0 {
			log.Fatal("no packages selected")
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			fmt.Fprintln(out, root+name)
		}
		return
	}
	actual, err := read(os.Stdin, true)
	if err != nil {
		log.Fatal(err)
	}
	result := actual.check(expected)
	if *save != "" {
		if err := result.save(*save); err != nil {
			log.Fatal(err)
		}
		out = log.Writer()
	}
	if err := result.print(out); err != nil {
		log.Fatal(err)
	}
}
