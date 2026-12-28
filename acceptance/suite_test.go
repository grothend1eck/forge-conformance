//go:build !acceptance

package acceptance

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSuiteEnvironments(t *testing.T) {
	var started, ran []string
	check := Define("read", Cases[string]{
		"value": func(t *testing.T, name string) { ran = append(ran, name) },
	})
	fixture := func(name string, env Environment) Implementation {
		return Implementation{
			Environment:  env,
			Start:        func(*testing.T) { started = append(started, name) },
			Capabilities: []Binding{check.Bind(func(*testing.T) string { return name })},
		}
	}
	s := Suite{
		"local":   fixture("local", ""),
		"public":  fixture("public", Public),
		"private": fixture("private", Protected("one")),
		"other":   fixture("other", Protected("two")),
	}
	for _, tt := range []struct {
		env, public string
		want        []string
	}{
		{"", "false", []string{"local"}},
		{"", "true", []string{"local", "public"}},
		{"protected:one", "true", []string{"private"}},
		{"protected:missing", "false", nil},
	} {
		t.Setenv("ACCEPTANCE_ENVIRONMENT", tt.env)
		t.Setenv("ACCEPTANCE_PUBLIC", tt.public)
		started, ran = nil, nil
		s.Run(t)
		require.Equal(t, tt.want, started)
		require.Equal(t, tt.want, ran)
	}
}
