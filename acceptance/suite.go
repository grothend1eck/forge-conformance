// Package acceptance runs the same checks against different implementations.
package acceptance

import (
	"maps"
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
	name, state, reason string
	tests               map[string]func(*testing.T)
}

// Bind opens a fresh fixture for each case.
func (c Capability[T]) Bind(open func(*testing.T) T) Binding {
	b := Binding{name: c.name, tests: make(map[string]func(*testing.T))}
	for name, check := range c.cases {
		if open == nil || check == nil {
			return Binding{name: c.name}
		}
		b.tests[name] = func(t *testing.T) { check(t, open(t)) }
	}
	return b
}

// Gap means the provider supports the operation but Updatecli doesn't.
func (c Capability[T]) Gap(reason string) Binding {
	return Binding{name: c.name, state: "gap", reason: reason}
}

func (c Capability[T]) NotApplicable(reason string) Binding {
	return Binding{name: c.name, state: "na", reason: reason}
}

func (c Capability[T]) Untested(reason string) Binding {
	return Binding{name: c.name, state: "untested", reason: reason}
}

type Implementation struct {
	Start         func(*testing.T) // Once per implementation.
	ParallelCases bool
	Capabilities  []Binding
	Deferred      string // Where this implementation can be tested instead.
}

type Suite map[string]Implementation

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$`)

func (s Suite) Run(t *testing.T) {
	t.Helper()
	features := make(map[string]bool)
	for _, impl := range s {
		for _, b := range impl.Capabilities {
			features[b.name] = true
		}
	}

	runnable := false
	for _, name := range slices.Sorted(maps.Keys(s)) {
		impl := s[name]
		tests := impl.plan(t, name, maps.Clone(features))
		if len(tests) == 0 {
			continue
		}
		runnable = true
		t.Run(name, func(t *testing.T) {
			if impl.Start != nil {
				impl.Start(t)
			}
			for _, id := range slices.Sorted(maps.Keys(tests)) {
				t.Run(id, func(t *testing.T) {
					if impl.ParallelCases {
						t.Parallel()
					}
					tests[id](t)
				})
			}
		})
	}
	if !runnable {
		t.Fatal("no runnable acceptance cases")
	}
}

// Declare cases on the parent. CI can list them with -run '^Test.*/^$'
// without starting services or opening fixtures.
func (impl Implementation) plan(t *testing.T, name string, missing map[string]bool) map[string]func(*testing.T) {
	t.Helper()
	if !validName.MatchString(name) {
		t.Fatalf("invalid implementation %q", name)
	}
	tests := make(map[string]func(*testing.T))
	for _, b := range impl.Capabilities {
		id := name + "/" + b.name
		if !validName.MatchString(b.name) || !missing[b.name] {
			t.Fatalf("invalid or duplicate capability %q", id)
		}
		delete(missing, b.name)
		if b.state != "" {
			if strings.TrimSpace(b.reason) == "" || strings.ContainsAny(b.reason, "\r\n") {
				t.Fatalf("%s: %s needs a one-line reason", id, b.state)
			}
			t.Attr("acceptance."+b.state, id+" "+b.reason)
			continue
		}
		if len(b.tests) == 0 {
			t.Fatalf("%s: missing fixture or cases", id)
		}
		for _, test := range slices.Sorted(maps.Keys(b.tests)) {
			if !validName.MatchString(test) {
				t.Fatalf("%s: invalid case %q", id, test)
			}
			if impl.Deferred != "" {
				t.Attr("acceptance.deferred", id+"/"+test+" "+impl.Deferred)
				continue
			}
			t.Attr("acceptance.expect", id+"/"+test)
			tests[b.name+"/"+test] = b.tests[test]
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%s: missing bindings for %v", name, slices.Sorted(maps.Keys(missing)))
	}
	return tests
}
