package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
)

// Limit credentials to packages with cases for this environment.
func (p plan) packages() map[string]bool {
	names := make(map[string]bool)
	for _, d := range p {
		if d.State == expectedCase && d.Suite != "" {
			names[path.Dir(d.Suite)] = true
		}
	}
	return names
}

func (s summary) save(file string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o600)
}

func combine(w io.Writer, files []string, failed bool) error {
	var all summary
	all.Cases = make(plan)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var part summary
		if err := json.Unmarshal(data, &part); err != nil {
			return err
		}
		if len(part.Cases) == 0 {
			return fmt.Errorf("%s: empty acceptance results", file)
		}
		if all.Start.IsZero() || part.Start.Before(all.Start) {
			all.Start = part.Start
		}
		if part.End.After(all.End) {
			all.End = part.End
		}
		all.Problems = append(all.Problems, part.Problems...)
		for id, d := range part.Cases {
			prev, ok := all.Cases[id]
			switch {
			case !ok, prev.State == deferred:
				all.Cases[id] = d
			case d.State == deferred:
			case prev != d || states[d.State] == "":
				return fmt.Errorf("conflicting acceptance results: %s", id)
			}
		}
	}
	if len(files) == 0 {
		return errors.New("no results to combine")
	}
	if failed && len(all.Problems) == 0 {
		all.Problems = append(all.Problems, "failed job: incomplete results")
	}
	return all.print(w)
}
