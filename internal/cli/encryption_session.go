package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/state"
)

type encryptionSessionRunner func(ctx context.Context, item int, cmd *exec.Cmd) error

func (a *App) previewCryptoManager(
	cfg *config.Config,
	store *state.Store,
) *crypto.Manager {
	env := crypto.ExistingSession(cfg.Encryption)
	if env == nil {
		return nil
	}
	manager := a.newCryptoManagerWithEnv(cfg, store, nil, nil, env)
	manager.State = nil
	return manager
}

func (a *App) acquireEncryptionSession(
	ctx context.Context,
	cfg *config.Config,
	runInteractive encryptionSessionRunner,
	item int,
) (crypto.SessionEnv, bool, error) {
	if env := crypto.ExistingSession(cfg.Encryption); env != nil {
		return env, false, nil
	}
	unlock, err := crypto.SessionUnlockCommand(cfg.Encryption)
	if err != nil {
		return nil, false, err
	}
	if unlock == nil {
		return nil, false, nil
	}

	runCtx, cancel := context.WithTimeout(ctx, unlock.Timeout)
	defer cancel()
	argv := append([]string(nil), unlock.Argv...)
	if cfg.Root != "" && strings.ContainsAny(argv[0], `/\`) && !filepath.IsAbs(argv[0]) {
		argv[0] = filepath.Join(cfg.Root, argv[0])
	}
	command := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	if cfg.Root != "" {
		command.Dir = cfg.Root
	}
	var output bytes.Buffer
	command.Stdout = &output
	interactive := cfg.Encryption.SessionInteractive()
	if interactive {
		command.Stdin = a.Stdin
	}
	command.Stderr = a.Stderr
	if runInteractive != nil && interactive {
		err = runInteractive(ctx, item, command)
	} else {
		err = command.Run()
	}
	if err != nil {
		switch {
		case errors.Is(runCtx.Err(), context.DeadlineExceeded):
			return nil, true, fmt.Errorf(
				"encryption session command timed out after %s",
				unlock.Timeout,
			)
		case errors.Is(runCtx.Err(), context.Canceled),
			errors.Is(ctx.Err(), context.Canceled):
			return nil, true, context.Canceled
		default:
			return nil, true, fmt.Errorf("unlock encryption session: %w", err)
		}
	}
	env, err := crypto.SessionFromOutput(unlock.EnvName, output.Bytes())
	if err != nil {
		return nil, true, err
	}
	return env, true, nil
}
