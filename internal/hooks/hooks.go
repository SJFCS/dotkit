package hooks

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"dotkit/internal/config"
)

type Runner struct {
	Root     string
	Defaults config.HookDefaults
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
}

func (r Runner) Run(ctx context.Context, hook config.Hook) error {
	if strings.TrimSpace(hook.Run) == "" {
		return fmt.Errorf("hook has no run command")
	}
	timeout := r.Defaults.Timeout.Duration
	if hook.Timeout != nil && hook.Timeout.Duration > 0 {
		timeout = hook.Timeout.Duration
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	commandText := hook.Run
	if runtime.GOOS == "windows" {
		commandText = "cmd /C " + commandText
	}
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.CommandContext(runCtx, "cmd", "/C", hook.Run)
	} else {
		command = exec.CommandContext(runCtx, "sh", "-c", commandText)
	}
	workingDir := hook.WorkingDir
	if workingDir == "" {
		workingDir = r.Defaults.WorkingDir
	}
	if workingDir != "" {
		workingDir = config.ExpandHome(workingDir)
		if !filepath.IsAbs(workingDir) {
			workingDir = filepath.Join(r.Root, workingDir)
		}
		command.Dir = filepath.Clean(workingDir)
	} else {
		command.Dir = r.Root
	}
	command.Env = os.Environ()
	for key, value := range hook.Env {
		command.Env = append(command.Env, key+"="+value)
	}
	interactive := r.Defaults.Interactive
	if hook.Interactive != nil {
		interactive = *hook.Interactive
	}
	if interactive {
		command.Stdin = r.Stdin
	}
	command.Stdout = r.Stdout
	command.Stderr = r.Stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("hook timed out after %s: %s", timeout, hook.Run)
		}
		return fmt.Errorf("hook failed (%s): %w", hook.Run, err)
	}
	return nil
}
