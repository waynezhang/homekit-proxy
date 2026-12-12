package utils

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultTimeout applies when a command sets no timeout of its own. A
	// command that needs longer, e.g. a script that installs its tools on first
	// run, sets a timeout in its config.
	DefaultTimeout = 60 * time.Second

	// How long to wait for the output pipes to close after the command is
	// killed, in case a process escaped the process group.
	pipeWaitDelay = 5 * time.Second

	// The most stderr kept for logs and errors.
	maxStderr = 2048
)

// Exec runs cmd with sh and returns its trimmed stdout. A timeout of zero or
// less means DefaultTimeout. When the timeout passes, the command and every
// process it started are killed. The returned error carries the command's
// stderr, so a failing script says why it failed.
func Exec(cmd string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	// Run in its own process group, so a timeout kills the whole pipeline and
	// not only sh: a child left running would keep holding the output pipe.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	c.WaitDelay = pipeWaitDelay

	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr

	err := c.Run()
	out := strings.TrimSpace(stdout.String())
	errOut := truncate(strings.TrimSpace(stderr.String()), maxStderr)

	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("timed out after %s", timeout)
	}
	if err != nil {
		if errOut != "" {
			err = fmt.Errorf("%w: %s", err, errOut)
		}
		slog.Error("Error to exec", "cmd", cmd, "err", err)
		return "", err
	}

	// Routine runs are Debug: polling makes them many a minute. Stderr from a
	// successful command is rare and usually worth seeing.
	if errOut != "" {
		slog.Info("Exec", "cmd", cmd, "out", out, "stderr", errOut)
	} else {
		slog.Debug("Exec", "cmd", cmd, "out", out)
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
