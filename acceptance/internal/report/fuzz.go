package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// fuzzrun prints each result twice, once on completion and once in its sorted
// summary. A deadline without a reproducer can still exit zero.
func fuzzSummary(w io.Writer, r io.Reader) error {
	scanner := bufio.NewScanner(r)
	seen := make(map[string]bool)
	summary, complete := false, false
	passed := 0
	for scanner.Scan() {
		line := scanner.Text()
		if complete {
			return errors.New("unexpected data after fuzz summary")
		}
		if line == "== summary ==" {
			if summary {
				return errors.New("duplicate fuzz summary")
			}
			summary = true
			fmt.Fprintln(w, "### Fuzzing\n\n| Package | Target | Result | Duration |")
			fmt.Fprintln(w, "|---|---|---|---:|")
			continue
		}
		if !summary {
			continue
		}
		if line == fmt.Sprintf("%d targets: %d PASS, 0 FAIL, 0 CRASH, 0 DEADLINE", len(seen), passed) {
			complete = passed > 0 && passed == len(seen)
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 || !strings.HasPrefix(fields[1], "./") || !strings.HasPrefix(fields[2], "Fuzz") {
			return fmt.Errorf("invalid fuzz result: %q", line)
		}
		status, pkg, target, elapsed := fields[0], strings.TrimPrefix(fields[1], "./"), fields[2], fields[3]
		if _, err := time.ParseDuration(elapsed); err != nil || (status == "PASS" && len(fields) != 4) {
			return fmt.Errorf("invalid fuzz result: %q", line)
		}
		key := pkg + "/" + target
		if seen[key] {
			return fmt.Errorf("duplicate fuzz target: %s", key)
		}
		seen[key] = true
		if status == "PASS" {
			passed++
		}
		fmt.Fprintf(w, "| `%s` | `%s` | %s | %s |\n", pkg, target, status, elapsed)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !complete {
		return errors.New("fuzz campaign failed or incomplete")
	}
	return nil
}
