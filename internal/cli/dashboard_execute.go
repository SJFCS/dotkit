package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/hooks"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type interactiveHookFunc func(ctx context.Context, prepared *hooks.PreparedCommand) error

type dashboardOperationExecutor func(
	ctx context.Context,
	operation planner.Operation,
	writer io.Writer,
	interactiveHook interactiveHookFunc,
) error

func (a *App) dashboardResult(result tui.DashboardResult, err error) error {
	switch result.Status {
	case tui.DashboardCanceled:
		fmt.Fprintln(a.Stdout, "Canceled.")
		return nil
	case tui.DashboardInterrupted:
		return context.Canceled
	case tui.DashboardFailed:
		if err != nil {
			return err
		}
		return errors.New("operation failed")
	default:
		return err
	}
}

func executeDashboardOperations(
	ctx context.Context,
	inventory *dashboardInventory,
	operations []planner.Operation,
	api tui.DashboardExecAPI,
	execute dashboardOperationExecutor,
) error {
	for _, operation := range operations {
		if err := ctx.Err(); err != nil {
			return err
		}
		indices, visible := inventory.operationItems(operation)
		primary := -1
		if len(indices) > 0 {
			primary = indices[0]
		}
		if visible {
			for _, index := range indices {
				api.SetState(index, tui.ItemRunning)
			}
		}
		writer := api.Writer(primary)
		interactiveHook := func(hookCtx context.Context, prepared *hooks.PreparedCommand) error {
			return api.RunInteractive(hookCtx, primary, prepared.Cmd)
		}
		err := execute(ctx, operation, writer, interactiveHook)
		api.Flush(primary)
		if err != nil {
			if visible && ctx.Err() == nil {
				for _, index := range indices {
					api.SetState(index, tui.ItemFailed)
				}
			}
			return err
		}
		if visible {
			for _, index := range indices {
				api.SetState(index, tui.ItemReady)
			}
		}
	}
	return nil
}

func (a *App) recoverDashboardEncryption(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	crypt *crypto.Manager,
	checkpoint *state.Checkpoint,
	recoveryIndex int,
	api tui.DashboardExecAPI,
) error {
	if checkpoint == nil {
		return crypt.Recover(ctx)
	}
	if recoveryIndex >= 0 {
		api.SetState(recoveryIndex, tui.ItemRunning)
	}
	writer := api.Writer(recoveryIndex)
	recovery := a.newCryptoManager(cfg, store, writer, writer)
	if err := recovery.Recover(ctx); err != nil {
		api.Flush(recoveryIndex)
		if recoveryIndex >= 0 && ctx.Err() == nil {
			api.SetState(recoveryIndex, tui.ItemFailed)
		}
		return err
	}
	api.Flush(recoveryIndex)
	if recoveryIndex >= 0 {
		api.SetState(recoveryIndex, tui.ItemReady)
	}
	return nil
}
