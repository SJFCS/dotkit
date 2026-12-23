package cli

import (
	"context"
	"fmt"
	"io"
	"sort"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/packages"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type unapplyOptions struct {
	host         string
	root         string
	dryRun       bool
	yes          bool
	force        bool
	skipPackages bool
	skipConfig   bool
}

func (a *App) commandUnapply(options unapplyOptions) error {
	if options.skipPackages && options.skipConfig {
		return fmt.Errorf("--skip-packages and --skip-config cannot be used together")
	}
	ctx := a.context()
	hostPath, root := options.host, options.root
	dryRun, yes, force := options.dryRun, options.yes, options.force
	cfg, err := a.loadConfig(root)
	if err != nil {
		return err
	}
	selection, err := a.selectApplications(cfg, hostPath)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		return err
	}
	plan, err := a.buildUnapplyPlan(
		cfg,
		store,
		selection,
		force,
		options.skipPackages,
		options.skipConfig,
	)
	if err != nil {
		return err
	}
	plan.Hosts = []string{selection.Label}
	var checkpoint *state.Checkpoint
	if !options.skipConfig {
		checkpoint, err = store.ReadCheckpoint()
		if err != nil {
			return err
		}
	}
	if a.useDashboard() {
		return a.commandUnapplyDashboard(
			ctx,
			cfg,
			store,
			selection,
			plan,
			checkpoint,
			options,
		)
	}
	if len(plan.Operations) == 0 && checkpoint == nil {
		(&planner.Plan{}).Print(a.Stdout)
		return nil
	}
	plan.Print(a.Stdout)
	if dryRun {
		return nil
	}
	if !yes {
		description := "This will restore target files and uninstall packages declared by the selected apps"
		if options.skipPackages {
			description = "This will restore target files only and keep package state"
		}
		if options.skipConfig {
			description = "This will handle packages only and skip target files"
		}
		confirmed, err := a.uiConfirm(
			"Run the unapply plan?",
			description,
			"Run",
			"Cancel",
		)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(a.Stdout, "Canceled.")
			return nil
		}
	}
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		recoverConfig: !options.skipConfig,
		save:          true,
	}, func(store *state.Store, crypt *crypto.Manager) error {
		for _, operation := range plan.Operations {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := a.executeUnapplyOperationWithIO(
				ctx,
				cfg,
				store,
				operation,
				a.Stdout,
				a.Stderr,
				nil,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *App) commandUnapplyDashboard(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	plan *planner.Plan,
	checkpoint *state.Checkpoint,
	options unapplyOptions,
) error {
	inventory, err := a.buildUnapplyDashboardInventory(
		cfg,
		store,
		selection,
		plan,
		checkpoint,
		options.skipPackages,
		options.skipConfig,
	)
	if err != nil {
		return err
	}
	dashboardOptions := tui.DashboardOptions{
		Title:     "Unapply status",
		Hosts:     plan.Hosts,
		Preview:   options.dryRun,
		AutoStart: options.yes,
		Input:     a.Stdin,
		Output:    a.Stdout,
	}
	result, err := a.runDashboard(ctx, dashboardOptions, inventory.apps, func(
		execCtx context.Context,
		api tui.DashboardExecAPI,
	) error {
		return a.executeUnapplyDashboardTasks(execCtx, cfg, plan, checkpoint, options, inventory, api)
	})
	return a.dashboardResult(result, err)
}

func (a *App) executeUnapplyDashboardTasks(
	ctx context.Context,
	cfg *config.Config,
	plan *planner.Plan,
	checkpoint *state.Checkpoint,
	options unapplyOptions,
	inventory *dashboardInventory,
	api tui.DashboardExecAPI,
) error {
	return a.runLockedState(ctx, cfg, lockedStateOptions{save: true}, func(
		store *state.Store,
		crypt *crypto.Manager,
	) error {
		if !options.skipConfig {
			if err := a.recoverDashboardEncryption(
				ctx,
				cfg,
				store,
				crypt,
				checkpoint,
				inventory.checkpointIndex,
				api,
			); err != nil {
				return err
			}
		}
		return executeDashboardOperations(
			ctx,
			inventory,
			plan.Operations,
			api,
			func(
				operationCtx context.Context,
				operation planner.Operation,
				writer io.Writer,
				interactiveHook interactiveHookFunc,
			) error {
				return a.executeUnapplyOperationWithIO(
					operationCtx,
					cfg,
					store,
					operation,
					writer,
					writer,
					interactiveHook,
				)
			},
		)
	})
}

func (a *App) executeUnapplyOperationWithIO(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	out, errOut io.Writer,
	interactiveHook interactiveHookFunc,
) error {
	switch operation.Kind {
	case planner.RestoreFile:
		return a.executeRestoreFile(cfg, store, operation)
	case planner.Hook:
		_, err := a.executeHookOperation(
			ctx,
			cfg,
			store,
			operation,
			out,
			errOut,
			interactiveHook,
		)
		return err
	case planner.PackageUninstall:
		fmt.Fprintf(out, "→ %s\n", operation.Description)
		return a.executePackageUninstallWithIO(ctx, cfg, store, operation, out, errOut)
	case planner.PackageRelease:
		if operation.Description != "" {
			fmt.Fprintf(out, "→ %s\n", operation.Description)
		}
		return a.executePackageRelease(store, operation)
	default:
		return fmt.Errorf("unsupported unapply operation %s", operation.Kind)
	}
}

func (a *App) buildUnapplyPlan(
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	force bool,
	skipPackages, skipConfig bool,
) (*planner.Plan, error) {
	plan := &planner.Plan{}
	owner := selection.Owner
	fileOperations := map[string][]planner.Operation{}
	if !skipConfig {
		var targets []string
		for target, record := range store.Data.Files {
			if state.HasOwner(record.Owners, owner) {
				targets = append(targets, target)
			}
		}
		sort.Strings(targets)
		for _, target := range targets {
			record := store.Data.Files[target]
			otherOwners := state.RemoveOwner(record.Owners, owner)
			if len(otherOwners) > 0 && !force {
				return nil, fmt.Errorf("target %s is shared by other hosts/applications; pass --force to backup and remove it", target)
			}
			exists, err := fsutil.Exists(target)
			if err != nil {
				return nil, err
			}
			modified := false
			if exists {
				digest, err := fsutil.Digest(target)
				if err != nil {
					return nil, err
				}
				modified = digest != record.Digest
			}
			if modified && !force {
				return nil, fmt.Errorf("target %s was modified after deployment; pass --force to backup the current content before removing it", target)
			}
			description := fmt.Sprintf("Restore or remove %s", target)
			if record.Backup != "" {
				description = fmt.Sprintf("Restore %s from backup", target)
			}
			if force {
				description += " (back up current content first)"
			}
			fileOperations[record.App] = append(fileOperations[record.App], planner.Operation{
				ID:          planner.StableID(planner.RestoreFile, target),
				Kind:        planner.RestoreFile,
				Description: description,
				App:         record.App,
				Source:      record.Source,
				Target:      target,
				Rule:        record.Rule,
				Template:    config.IsTemplateFile(record.Source),
				Permissions: record.Permissions,
				Backup:      record.Backup,
				SecretCopy:  record.SecretCopy,
				Force:       force,
			})
		}
	}
	packageOperations := map[string][]planner.Operation{}
	if !skipPackages {
		type plannedPackage struct {
			manager string
			pkg     string
			app     string
			args    []string
			record  *state.PackageRecord
		}
		planned := map[string]*plannedPackage{}
		for key, record := range store.Data.Packages {
			if !state.HasOwner(record.Owners, owner) {
				continue
			}
			planned[key] = &plannedPackage{
				manager: record.Manager,
				pkg:     record.Package,
				args:    append([]string(nil), record.Args...),
				record:  record,
			}
		}
		platform := a.platform()
		for _, app := range selection.Applications {
			packageSelection, err := packages.SelectForApp(cfg, app, platform, a.PackageAPI)
			if err != nil {
				return nil, err
			}
			if packageSelection == nil {
				continue
			}
			for _, declaration := range packageSelection.Declarations {
				key := state.PackageKey(packageSelection.Manager, declaration.Package)
				record := store.Data.Packages[key]
				if record != nil &&
					len(record.Owners) > 0 &&
					!state.HasOwner(record.Owners, owner) {
					continue
				}
				entry := planned[key]
				if entry == nil {
					entry = &plannedPackage{
						manager: packageSelection.Manager,
						pkg:     declaration.Package,
						app:     app.Name,
						args:    append([]string(nil), declaration.Args...),
					}
					planned[key] = entry
				}
				if entry.app == "" {
					entry.app = app.Name
				}
				if record != nil {
					entry.record = record
					if entry.args == nil {
						entry.args = append([]string(nil), record.Args...)
					}
				}
			}
		}
		keys := make([]string, 0, len(planned))
		for key := range planned {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			entry := planned[key]
			if entry.record != nil &&
				len(state.RemoveOwner(entry.record.Owners, owner)) > 0 {
				packageOperations[entry.app] = append(packageOperations[entry.app], planner.Operation{
					ID:   planner.StableID(planner.PackageRelease, key+":"+owner),
					Kind: planner.PackageRelease,
					Description: fmt.Sprintf(
						"Release local management record for package %s (%s); still referenced by another host or app, so it will not be uninstalled",
						entry.pkg,
						entry.manager,
					),
					Host:    owner,
					App:     entry.app,
					Manager: entry.manager,
					Package: entry.pkg,
				})
				continue
			}
			packageOperations[entry.app] = append(packageOperations[entry.app], planner.Operation{
				ID:          planner.StableID(planner.PackageUninstall, key),
				Kind:        planner.PackageUninstall,
				Description: fmt.Sprintf("Uninstall package %s (%s)", entry.pkg, entry.manager),
				Host:        owner,
				App:         entry.app,
				Manager:     entry.manager,
				Package:     entry.pkg,
				Args:        append([]string(nil), entry.args...),
			})
		}
	}
	for _, app := range selection.Applications {
		plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "pre_uninstall", owner)...)
		plan.Operations = append(plan.Operations, fileOperations[app.Name]...)
		plan.Operations = append(plan.Operations, packageOperations[app.Name]...)
		plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "post_uninstall", owner)...)
		delete(fileOperations, app.Name)
		delete(packageOperations, app.Name)
	}
	leftovers := map[string]bool{}
	for appName := range fileOperations {
		leftovers[appName] = true
	}
	for appName := range packageOperations {
		leftovers[appName] = true
	}
	leftoverNames := make([]string, 0, len(leftovers))
	for appName := range leftovers {
		leftoverNames = append(leftoverNames, appName)
	}
	sort.Strings(leftoverNames)
	for _, appName := range leftoverNames {
		plan.Operations = append(plan.Operations, fileOperations[appName]...)
		plan.Operations = append(plan.Operations, packageOperations[appName]...)
	}
	return plan, nil
}

func (a *App) executeRestoreFile(
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
) error {
	record := store.Data.Files[operation.Target]
	if record == nil {
		return nil
	}
	if operation.Force {
		if _, err := backupCurrent(store, cfg, operation.Target); err != nil {
			return err
		}
	}
	if operation.Backup != "" {
		exists, err := fsutil.Exists(operation.Backup)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("recorded backup %s for %s is missing", operation.Backup, operation.Target)
		}
		temp := operation.Target + ".dotkit-restore"
		_ = fsutil.Remove(temp)
		if err := fsutil.CopyEntry(operation.Backup, temp, fsutil.CopyOptions{}); err != nil {
			return fmt.Errorf("stage backup restore for %s: %w", operation.Target, err)
		}
		if err := fsutil.ReplacePath(temp, operation.Target); err != nil {
			_ = fsutil.Remove(temp)
			return fmt.Errorf("restore %s: %w", operation.Target, err)
		}
	} else if err := fsutil.Remove(operation.Target); err != nil {
		return err
	}
	if operation.SecretCopy != "" {
		if err := fsutil.Remove(operation.SecretCopy); err != nil {
			return err
		}
	}
	delete(store.Data.Files, operation.Target)
	return store.Save()
}
