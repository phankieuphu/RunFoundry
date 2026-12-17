// Package shell runs the shell commands workflows name, such as a step's
// check, in the run's folder.
package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"runfoundry/internal/domain/ports"
)

// MaxOutputBytes is how much of the end of a command's output is kept.
const MaxOutputBytes = 16 << 10

// Runner implements ports.Commands with sh -c.
type Runner struct{}

var _ ports.Commands = Runner{}

func (Runner) Run(ctx context.Context, dir, command string) (int, string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), ports.EnvList(ctx)...)
	// Never wait for a prompt or a pager: nobody is at a terminal.
	cmd.Env = append(cmd.Env, "CI=1", "GIT_TERMINAL_PROMPT=0", "PAGER=cat", "NO_COLOR=1")
	// The command and everything it starts form one process group, so a
	// timeout or a cancel stops all of it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return -1, out.String(), ctxErr
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), out.String(), nil
	}
	if err != nil {
		return -1, out.String(), fmt.Errorf("run %q: %w", command, err)
	}
	return 0, out.String(), nil
}

// tail keeps the last MaxOutputBytes written to it, where test and build
// failures are reported.
type tail struct {
	buf     []byte
	dropped bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - MaxOutputBytes; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.dropped = true
	}
	return len(p), nil
}

func (t *tail) String() string {
	if t.dropped {
		return "…(earlier output cut)\n" + string(t.buf)
	}
	return string(t.buf)
}
