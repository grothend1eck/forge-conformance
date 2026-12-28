//go:build acceptance

package acceptance

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/pkg/core/reports"
	"go.yaml.in/yaml/v4"
)

type CLI struct {
	Dir     string
	Env     []string
	Secrets []string
	Timeout time.Duration // Defaults to one minute.
}

type Result struct {
	Stdout, Stderr string
	ExitCode       int
	tmp            string
}

// Run returns the command's exit status, including expected failures.
// A start failure, timeout or signal fails the test.
func (cli CLI) Run(t *testing.T, args ...string) Result {
	t.Helper()
	bin := os.Getenv("UPDATECLI_BIN")
	require.True(t, filepath.IsAbs(bin), "set UPDATECLI_BIN to the absolute path of the binary under test")

	ctx, cancel := context.WithTimeout(t.Context(), cmp.Or(cli.Timeout, time.Minute))
	defer cancel()
	// #nosec G702 -- UPDATECLI_BIN selects the local build under test.
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second // Git may still hold the output pipes on timeout.
	tmp := t.TempDir()
	cmd.Dir = cmp.Or(cli.Dir, tmp)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + tmp, "TMPDIR=" + tmp,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"UPDATECLI_DISABLE_VERSION_CHECK=true",
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost",
	}, cli.Env...)

	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	require.NoError(t, ctx.Err(), "updatecli")
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || !exit.Exited() {
			t.Fatalf("updatecli: %v", err)
		}
	}

	result := Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: cmd.ProcessState.ExitCode(), tmp: tmp}
	for _, secret := range cli.Secrets {
		if secret != "" {
			result.Stdout = strings.ReplaceAll(result.Stdout, secret, "[redacted]")
			result.Stderr = strings.ReplaceAll(result.Stderr, secret, "[redacted]")
		}
	}
	return result
}

// Pipeline expects one successful pipeline. Use RunPipeline for failure cases
// or manifests that expand to multiple pipelines.
func (cli CLI) Pipeline(t *testing.T, mode, manifest string) reports.Report {
	t.Helper()
	run := cli.RunPipeline(t, mode, manifest)
	require.Zero(t, run.ExitCode, "updatecli pipeline %s %s:\n%s\n%s", mode, manifest, run.Stdout, run.Stderr)
	return run.Report(t)
}

// RunPipeline resolves the manifest relative to the test package before changing directories.
func (cli CLI) RunPipeline(t *testing.T, mode, manifest string) Result {
	t.Helper()
	config, err := filepath.Abs(manifest)
	require.NoError(t, err)
	return cli.Run(t, "pipeline", mode, "--config", config, "--disable-udash-report", "--export-report-to-yaml")
}

// Report reads the result of a single-pipeline manifest, including failed runs.
func (r Result) Report(t *testing.T) reports.Report {
	t.Helper()
	all := r.Reports(t)
	require.Len(t, all, 1, "expected one pipeline report")
	return all[0]
}

// Reports includes one entry for each pipeline expanded by a search SCM.
func (r Result) Reports(t *testing.T) reports.Reports {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(r.tmp, "updatecli*", "report", "*", "*.yaml"))
	require.NoError(t, err)
	var all reports.Reports
	for _, path := range files {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var report reports.Report
		require.NoError(t, yaml.Unmarshal(data, &report))
		all = append(all, report)
	}
	return all
}
