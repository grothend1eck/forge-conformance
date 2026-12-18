//go:build acceptance

// Package acceptance runs Updatecli against isolated test fixtures.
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
)

// Parallel runs setup and check in the same parallel subtest.
func Parallel[T any](setup func(*testing.T) T, check func(*testing.T, T)) func(*testing.T) {
	return func(t *testing.T) {
		t.Parallel()
		check(t, setup(t))
	}
}

type CLI struct {
	Dir     string
	Env     []string
	Secrets []string
	Timeout time.Duration // Defaults to one minute.
}

type Result struct {
	Stdout, Stderr string
	ExitCode       int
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

	result := Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: cmd.ProcessState.ExitCode()}
	for _, secret := range cli.Secrets {
		if secret != "" {
			result.Stdout = strings.ReplaceAll(result.Stdout, secret, "[redacted]")
			result.Stderr = strings.ReplaceAll(result.Stderr, secret, "[redacted]")
		}
	}
	return result
}

// Pipeline resolves the manifest relative to the test package before changing directories.
func (cli CLI) Pipeline(t *testing.T, mode, manifest string) Result {
	t.Helper()
	config, err := filepath.Abs(manifest)
	require.NoError(t, err)
	return cli.Run(t, "pipeline", mode, "--config", config, "--disable-udash-report")
}
