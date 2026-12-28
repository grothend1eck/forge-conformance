// Package acceptance runs the same checks against different implementations.
package acceptance

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type Cases[T any] map[string]func(*testing.T, T)

type Capability[T any] struct {
	name  string
	cases Cases[T]
}

func Define[T any](name string, cases Cases[T]) Capability[T] {
	return Capability[T]{name, cases}
}

type Binding struct {
	name, state string
	tests       []testCase
}

type testCase struct {
	name string
	run  func(*testing.T)
}

// Bind opens a fresh fixture for each case.
func (c Capability[T]) Bind(open func(*testing.T) T) Binding {
	b := Binding{name: c.name}
	for _, name := range slices.Sorted(maps.Keys(c.cases)) {
		check := c.cases[name]
		if open == nil || check == nil {
			return Binding{name: c.name}
		}
		b.tests = append(b.tests, testCase{name, func(t *testing.T) { check(t, open(t)) }})
	}
	return b
}

// Gap means the provider supports the operation but Updatecli doesn't.
func (c Capability[T]) Gap() Binding {
	return Binding{name: c.name, state: "gap"}
}

func (c Capability[T]) NotApplicable() Binding {
	return Binding{name: c.name, state: "na"}
}

func (c Capability[T]) Untested() Binding {
	return Binding{name: c.name, state: "untested"}
}

// The zero value runs with test-owned data and no external credentials.
type Environment string

const Public Environment = "public"

func Protected(name string) Environment { return Environment("protected:" + name) }

type Implementation struct {
	Environment   Environment
	Start         func(*testing.T) // Once per implementation.
	ParallelCases bool
	Capabilities  []Binding
}

type Suite map[string]Implementation

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$`)

func (s Suite) Run(t *testing.T) {
	t.Helper()
	if name, ok := strings.CutPrefix(t.Name(), "TestSuite"); !ok || name == "" || strings.Contains(name, "/") {
		t.Fatal("declare the suite in a top-level TestSuiteXxx function")
	}
	env := Environment(os.Getenv("ACCEPTANCE_ENVIRONMENT"))
	public := os.Getenv("ACCEPTANCE_PUBLIC") == "true"
	features := make(map[string]bool)
	for _, impl := range s {
		for _, b := range impl.Capabilities {
			features[b.name] = true
		}
	}

	var declared int
	for _, name := range slices.Sorted(maps.Keys(s)) {
		impl := s[name]
		// The default run declares the whole matrix. A credentialed run
		// contributes only its own implementations.
		if env != "" && impl.Environment != env {
			continue
		}
		selected := impl.Environment == env || (impl.Environment == Public && public)
		tests := impl.plan(t, name, maps.Clone(features), selected)
		declared += len(tests)
		if !selected || len(tests) == 0 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			if impl.Start != nil {
				impl.Start(t)
			}
			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					if impl.ParallelCases {
						t.Parallel()
					}
					test.run(t)
				})
			}
		})
	}
	if declared == 0 && env == "" {
		t.Fatal("no acceptance cases declared")
	}
}

// Declare cases on the parent. CI can list them with -run '^TestSuite.*/^$'
// without starting services or opening fixtures.
func (impl Implementation) plan(t *testing.T, name string, missing map[string]bool, selected bool) []testCase {
	t.Helper()
	if !validName.MatchString(name) {
		t.Fatalf("invalid implementation %q", name)
	}
	if e := impl.Environment; e != "" && e != Public {
		if profile, ok := strings.CutPrefix(string(e), "protected:"); !ok || !validName.MatchString(profile) {
			t.Fatalf("%s: invalid environment %q", name, e)
		}
	}
	key := "acceptance.expect"
	if !selected {
		key = "acceptance.deferred"
	}
	var tests []testCase
	for _, b := range impl.Capabilities {
		id := name + "/" + b.name
		if !validName.MatchString(b.name) || !missing[b.name] {
			t.Fatalf("invalid or duplicate capability %q", id)
		}
		delete(missing, b.name)
		if b.state != "" {
			t.Attr("acceptance."+b.state, id)
			continue
		}
		if len(b.tests) == 0 {
			t.Fatalf("%s: missing fixture or cases", id)
		}
		for _, test := range b.tests {
			if !validName.MatchString(test.name) {
				t.Fatalf("%s: invalid case %q", id, test.name)
			}
			t.Attr(key, id+"/"+test.name)
			tests = append(tests, testCase{b.name + "/" + test.name, test.run})
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%s: missing bindings for %v", name, slices.Sorted(maps.Keys(missing)))
	}
	return tests
}
