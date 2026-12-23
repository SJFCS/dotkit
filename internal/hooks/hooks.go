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

type PreparedCommand struct {
	Cmd       *exec.Cmd
	parentCtx context.Context
	runCtx    context.Context
	cancel    context.CancelFunc
	timeout   time.Duration
	run       string
}

func (p *PreparedCommand) Close() {
	if p != nil && p.cancel != nil {
		p.cancel()
	}
}

func (p *PreparedCommand) Run() error {
	return p.Err(p.Cmd.Run())
}

func (p *PreparedCommand) Err(err error) error {
	if err == nil {
		return nil
	}
	if p.parentCtx.Err() != nil {
		return p.parentCtx.Err()
	}
	if p.runCtx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("hook timed out after %s: %s", p.timeout, p.run)
	}
	return fmt.Errorf("hook failed (%s): %w", p.run, err)
}

func (r Runner) Prepare(ctx context.Context, hook config.Hook) (*PreparedCommand, error) {
	if strings.TrimSpace(hook.Run) == "" {
		return nil, fmt.Errorf("hook has no run command")
	}
	timeout := r.Defaults.Timeout.Duration
	if hook.Timeout != nil && hook.Timeout.Duration > 0 {
		timeout = hook.Timeout.Duration
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)

	if runtime.GOOS == "windows" {
		command := exec.CommandContext(runCtx, "cmd", "/C", hook.Run)
		return r.finishPrepare(ctx, runCtx, cancel, hook, timeout, command)
	}
	command := exec.CommandContext(runCtx, "sh", "-c", hook.Run)
	return r.finishPrepare(ctx, runCtx, cancel, hook, timeout, command)
}

func (r Runner) finishPrepare(
	parentCtx, runCtx context.Context,
	cancel context.CancelFunc,
	hook config.Hook,
	timeout time.Duration,
	command *exec.Cmd,
) (*PreparedCommand, error) {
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
	return &PreparedCommand{
		Cmd:       command,
		parentCtx: parentCtx,
		runCtx:    runCtx,
		cancel:    cancel,
		timeout:   timeout,
		run:       hook.Run,
	}, nil
}

func (r Runner) Run(ctx context.Context, hook config.Hook) error {
	prepared, err := r.Prepare(ctx, hook)
	if err != nil {
		return err
	}
	defer prepared.Close()
	return prepared.Run()
}
