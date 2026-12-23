package cli

import (
	"context"
	"io"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/deploy"
	"dotkit/internal/state"
)

type lockedStateOptions struct {
	recoverConfig bool
	save          bool
	stdout        io.Writer
	stderr        io.Writer
	sessionEnv    crypto.SessionEnv
}

func (a *App) runLockedState(
	ctx context.Context,
	cfg *config.Config,
	options lockedStateOptions,
	run func(*state.Store, *crypto.Manager) error,
) error {
	lock, err := state.AcquireLock(cfg.StateDir())
	if err != nil {
		return err
	}
	defer lock.Release()

	store, err := state.Open(cfg.StateDir())
	if err != nil {
		return err
	}
	crypt := a.newCryptoManagerWithEnv(
		cfg,
		store,
		options.stdout,
		options.stderr,
		options.sessionEnv,
	)
	if options.recoverConfig {
		if err := crypt.Recover(ctx); err != nil {
			return err
		}
	}
	if err := run(store, crypt); err != nil {
		return err
	}
	if options.save {
		return store.Save()
	}
	return nil
}

func (a *App) newCryptoManager(
	cfg *config.Config,
	store *state.Store,
	stdout, stderr io.Writer,
) *crypto.Manager {
	return a.newCryptoManagerWithEnv(cfg, store, stdout, stderr, nil)
}

func (a *App) newCryptoManagerWithEnv(
	cfg *config.Config,
	store *state.Store,
	stdout, stderr io.Writer,
	env crypto.SessionEnv,
) *crypto.Manager {
	return &crypto.Manager{
		Settings: cfg.Encryption,
		State:    store,
		Root:     cfg.Root,
		Stdout:   stdout,
		Stderr:   stderr,
		Env:      env,
	}
}

func (a *App) newDeployEngine(
	cfg *config.Config,
	store *state.Store,
	crypt *crypto.Manager,
	stdout, stderr io.Writer,
) *deploy.Engine {
	return &deploy.Engine{
		Config: cfg,
		State:  store,
		Crypto: crypt,
		Facts:  a.hostFacts(),
		Stdout: stdout,
		Stderr: stderr,
	}
}
