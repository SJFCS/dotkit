package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/deploy"
	"dotkit/internal/fsutil"
	"dotkit/internal/hooks"
	"dotkit/internal/packages"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type applyFlags struct {
	host         string
	root         string
	dryRun       bool
	yes          bool
	skipPackages bool
	skipConfig   bool
}

func (a *App) commandApply(options applyFlags) error {
	if options.skipPackages && options.skipConfig {
		return fmt.Errorf("--skip-packages and --skip-config cannot be used together")
	}
	ctx := a.context()
	cfg, err := a.loadConfig(options.root)
	if err != nil {
		return err
	}
	selection, err := a.selectApplications(cfg, options.host)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		return err
	}
	var checkpoint *state.Checkpoint
	if !options.skipConfig {
		checkpoint, err = store.ReadCheckpoint()
		if err != nil {
			return err
		}
	}
	if a.useDashboard() {
		return a.commandApplyDashboard(ctx, cfg, store, selection, checkpoint, options)
	}
	inspections := newApplyInspections()
	plan, err := a.buildApplyPlanWithInspections(
		ctx,
		cfg,
		store,
		selection,
		options.skipPackages,
		options.skipConfig,
		inspections,
		a.previewCryptoManager(cfg, store),
	)
	if err != nil {
		return err
	}
	if len(plan.Operations) == 0 && checkpoint == nil {
		(&planner.Plan{}).Print(a.Stdout)
		return nil
	}
	if checkpoint != nil {
		fmt.Fprintf(a.Stdout, "Pending recovery checkpoint: %s -> %s\n", checkpoint.Operation, checkpoint.Target)
	}
	plan.Print(a.Stdout)
	if options.dryRun {
		return nil
	}
	if !options.yes {
		confirmed, err := a.uiConfirm(
			"Run the plan above?",
			"This will modify target files and execute the planned operations",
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
	var sessionEnv crypto.SessionEnv
	if _, requiresEncryption, err := firstEncryptionOperation(cfg, plan.Operations); err != nil {
		return err
	} else if requiresEncryption {
		sessionEnv, _, err = a.acquireEncryptionSession(ctx, cfg, nil, -1)
		if err != nil {
			return err
		}
		planningCrypto := a.newCryptoManagerWithEnv(cfg, store, nil, nil, sessionEnv)
		planningCrypto.State = nil
		finalPlan, err := a.buildApplyPlanWithInspections(
			ctx,
			cfg,
			store,
			selection,
			options.skipPackages,
			options.skipConfig,
			inspections,
			planningCrypto,
		)
		if err != nil {
			return err
		}
		if len(finalPlan.Operations) == 0 && checkpoint == nil {
			(&planner.Plan{}).Print(a.Stdout)
			return nil
		}
		if len(finalPlan.Operations) != len(plan.Operations) {
			finalPlan.Print(a.Stdout)
		}
		plan = finalPlan
	}
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		recoverConfig: !options.skipConfig,
		save:          true,
		stdout:        a.Stdout,
		stderr:        a.Stderr,
		sessionEnv:    sessionEnv,
	}, func(store *state.Store, crypt *crypto.Manager) error {
		engine := a.newDeployEngine(cfg, store, crypt, a.Stdout, a.Stderr)
		for _, operation := range plan.Operations {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := a.executeOperation(ctx, cfg, store, engine, operation); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *App) commandApplyDashboard(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	checkpoint *state.Checkpoint,
	options applyFlags,
) error {
	inventory, inspections, err := a.buildApplyDashboardInventory(
		cfg,
		store,
		selection,
		checkpoint,
		options,
	)
	if err != nil {
		return err
	}
	dashboardOptions := tui.DashboardOptions{
		Title:     "Apply status",
		Hosts:     []string{selection.Label},
		Preview:   options.dryRun,
		AutoStart: options.yes,
		Input:     a.Stdin,
		Output:    a.Stdout,
	}
	result, err := a.runDashboard(ctx, dashboardOptions, inventory.apps, func(
		execCtx context.Context,
		api tui.DashboardExecAPI,
	) error {
		return a.executeApplyDashboardTasks(
			execCtx,
			cfg,
			store,
			selection,
			checkpoint,
			options,
			inventory,
			inspections,
			api,
		)
	})
	return a.dashboardResult(result, err)
}

func (a *App) executeApplyDashboardTasks(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	checkpoint *state.Checkpoint,
	options applyFlags,
	inventory *dashboardInventory,
	inspections *applyInspections,
	api tui.DashboardExecAPI,
) error {
	preliminary, err := a.buildApplyPlanWithInspections(
		ctx,
		cfg,
		store,
		selection,
		options.skipPackages,
		options.skipConfig,
		inspections,
		a.previewCryptoManager(cfg, store),
	)
	if err != nil {
		return err
	}
	authItem := -1
	var sessionEnv crypto.SessionEnv
	if !options.skipConfig {
		if operationIndex, ok, err := firstEncryptionOperation(cfg, preliminary.Operations); err != nil {
			return err
		} else if ok {
			authItem = inventory.operationItem(preliminary.Operations[operationIndex])
			runInteractive := func(runCtx context.Context, item int, command *exec.Cmd) error {
				if item >= 0 {
					api.SetState(item, tui.ItemRunning)
				}
				return api.RunInteractive(runCtx, item, command)
			}
			var ran bool
			sessionEnv, ran, err = a.acquireEncryptionSession(ctx, cfg, runInteractive, authItem)
			if err != nil {
				if ran && authItem >= 0 {
					api.SetState(authItem, tui.ItemFailed)
				}
				return err
			}
			if ran {
				api.Log(authItem, "Encryption session authorized")
			}
		}
	}
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		save:       true,
		sessionEnv: sessionEnv,
	}, func(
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
		plan, err := a.buildApplyPlanWithInspections(
			ctx,
			cfg,
			store,
			selection,
			options.skipPackages,
			options.skipConfig,
			inspections,
			crypt,
		)
		if err != nil {
			return err
		}
		a.refreshPendingCryptoItems(inventory, inspections, api)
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
				operationCrypto := a.newCryptoManagerWithEnv(
					cfg,
					store,
					writer,
					writer,
					sessionEnv,
				)
				engine := a.newDeployEngine(cfg, store, operationCrypto, writer, writer)
				_, err := a.executeOperationWithIO(
					operationCtx,
					cfg,
					store,
					engine,
					operation,
					writer,
					writer,
					interactiveHook,
				)
				return err
			},
		)
	})
}

func (a *App) buildApplyPlan(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	skipPackages, skipConfig bool,
) (*planner.Plan, error) {
	return a.buildApplyPlanWithInspections(
		ctx,
		cfg,
		store,
		selection,
		skipPackages,
		skipConfig,
		nil,
		nil,
	)
}

func (a *App) buildApplyPlanWithInspections(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	skipPackages, skipConfig bool,
	inspections *applyInspections,
	crypt *crypto.Manager,
) (*planner.Plan, error) {
	plan := &planner.Plan{Hosts: []string{selection.Label}}
	platform := a.platform()
	registeredFiles := map[string]config.EncryptionFile{}
	if !skipConfig {
		var err error
		registeredFiles, err = config.EncryptionByPath(cfg)
		if err != nil {
			return nil, err
		}
	}
	targetSources := map[string]string{}
	seenPackages := map[string]bool{}
	for _, app := range selection.Applications {
		if !skipConfig {
			for _, rule := range app.Config {
				source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
				target, ok := config.PlatformTarget(rule, platform)
				if !ok {
					continue
				}
				if _, err := os.Lstat(source); err != nil {
					return nil, fmt.Errorf("config source %s for %s: %w", source, app.Name, err)
				}
				target = filepath.Clean(cfg.ResolveTargetPath(target))
				if previousSource, exists := targetSources[target]; exists && previousSource != source {
					return nil, fmt.Errorf("target %s is claimed by both %s and %s", target, previousSource, source)
				}
				targetSources[target] = source
			}
		}
		var appOperations []planner.Operation
		if !skipPackages {
			packageOps, err := a.packageInstallOperations(
				ctx,
				cfg,
				store,
				app,
				platform,
				selection.Owner,
				inspections,
			)
			if err != nil {
				return nil, err
			}
			for _, operation := range packageOps {
				key := state.PackageKey(operation.Manager, operation.Package)
				if seenPackages[key] {
					continue
				}
				seenPackages[key] = true
				appOperations = append(appOperations, operation)
			}
		}
		if !skipConfig {
			deployOps, err := a.deployOperations(
				ctx,
				cfg,
				store,
				app,
				platform,
				selection.Owner,
				registeredFiles,
				inspections,
				crypt,
			)
			if err != nil {
				return nil, err
			}
			appOperations = append(appOperations, deployOps...)
		}
		plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "pre_install", selection.Owner)...)
		plan.Operations = append(plan.Operations, appOperations...)
		plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "post_install", selection.Owner)...)
	}
	return plan, nil
}

func (a *App) deployOperations(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	app *config.Application,
	platform, owner string,
	registeredFiles map[string]config.EncryptionFile,
	inspections *applyInspections,
	crypt *crypto.Manager,
) ([]planner.Operation, error) {
	var operations []planner.Operation
	for index, rule := range app.Config {
		target, ok := config.PlatformTarget(rule, platform)
		if !ok {
			continue
		}
		operation := deployOperation(cfg, app, index, rule, target, owner, registeredFiles)
		satisfied, inspected := inspections.configSatisfied(operation.Rule)
		if !inspected {
			result, err := deploy.InspectSatisfaction(
				ctx,
				cfg,
				store,
				operation,
				a.hostFacts(),
				crypt,
			)
			if err != nil {
				return nil, err
			}
			if !result.NeedsDecryption {
				inspections.recordConfig(operation.Rule, result.Satisfied, nil)
			}
			satisfied = result.Satisfied
		}
		if satisfied {
			continue
		}
		operations = append(operations, operation)
	}
	return operations, nil
}

func deployOperation(
	cfg *config.Config,
	app *config.Application,
	index int,
	rule config.ConfigRule,
	target, owner string,
	registeredFiles map[string]config.EncryptionFile,
) planner.Operation {
	target = filepath.Clean(cfg.ResolveTargetPath(target))
	source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
	ruleID := planner.RuleID(app.Name, index, source, target)
	description := fmt.Sprintf("Deploy %s -> %s", source, target)
	template := config.IsTemplateFile(source)
	return planner.Operation{
		ID:             planner.StableID(planner.Deploy, ruleID),
		Kind:           planner.Deploy,
		Description:    description,
		Host:           owner,
		App:            app.Name,
		Source:         rule.Source,
		Target:         target,
		Rule:           ruleID,
		Template:       template,
		EncryptedFiles: encryptedSourceSet(registeredFiles),
		Excludes:       append([]string(nil), rule.Exclude...),
		Permissions:    rule.Permissions,
	}
}

func encryptedSourceSet(registered map[string]config.EncryptionFile) map[string]bool {
	result := make(map[string]bool, len(registered))
	for path := range registered {
		result[path] = true
	}
	return result
}

func (a *App) packageInstallOperations(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	app *config.Application,
	platform, owner string,
	inspections *applyInspections,
) ([]planner.Operation, error) {
	selection, err := packages.SelectForApp(cfg, app, platform, a.PackageAPI)
	if err != nil || selection == nil {
		return nil, err
	}
	var operations []planner.Operation
	for _, declaration := range selection.Declarations {
		key := state.PackageKey(selection.Manager, declaration.Package)
		installed, inspected := inspections.packageState(key)
		if !inspected {
			var err error
			installed, err = packages.CheckInstalled(ctx, selection, declaration)
			if err != nil {
				return nil, err
			}
		}
		existing := store.Data.Packages[key]
		existingOwned := existing != nil && existing.InstalledByDotkit
		switch installed {
		case packages.Installed:
			operations = append(operations, planner.Operation{
				ID:           planner.StableID(planner.PackageObserve, key),
				Kind:         planner.PackageObserve,
				Description:  fmt.Sprintf("Record installed package %s (%s)", declaration.Package, selection.Manager),
				Host:         owner,
				App:          app.Name,
				Manager:      selection.Manager,
				Package:      declaration.Package,
				Args:         declaration.Args,
				SetOwned:     true,
				Owned:        existingOwned,
				DriftUnknown: false,
			})
		case packages.NotInstalled:
			if _, err := packages.Command(selection, "install", declaration); err != nil {
				return nil, err
			}
			operations = append(operations, planner.Operation{
				ID:          planner.StableID(planner.PackageInstall, key),
				Kind:        planner.PackageInstall,
				Description: fmt.Sprintf("Install package %s (%s)", declaration.Package, selection.Manager),
				Host:        owner,
				App:         app.Name,
				Manager:     selection.Manager,
				Package:     declaration.Package,
				Args:        declaration.Args,
				SetOwned:    true,
				Owned:       true,
			})
		default:
			if _, err := packages.Command(selection, "install", declaration); err != nil {
				return nil, err
			}
			operations = append(operations, planner.Operation{
				ID:           planner.StableID(planner.PackageInstall, key),
				Kind:         planner.PackageInstall,
				Description:  fmt.Sprintf("Install package %s (%s, status unknown)", declaration.Package, selection.Manager),
				Host:         owner,
				App:          app.Name,
				Manager:      selection.Manager,
				Package:      declaration.Package,
				Args:         declaration.Args,
				SetOwned:     true,
				Owned:        existingOwned,
				DriftUnknown: true,
			})
		}
	}
	return operations, nil
}

func (a *App) hookOperations(
	cfg *config.Config,
	app *config.Application,
	phase, owner string,
) []planner.Operation {
	hooksForPhase := app.Hooks[phase]
	var operations []planner.Operation
	for index := range hooksForPhase {
		hook := hooksForPhase[index]
		continueOnError := cfg.Config.ContinueOnError || cfg.Hooks.Defaults.ContinueOnError
		if hook.ContinueOnError != nil {
			continueOnError = *hook.ContinueOnError
		}
		key := fmt.Sprintf("%s:%s:%d:%s", app.Name, phase, index, hook.Run)
		operations = append(operations, planner.Operation{
			ID:            planner.StableID(planner.Hook, key),
			Kind:          planner.Hook,
			Description:   fmt.Sprintf("Run %s hook: %s", phase, hook.Run),
			Host:          owner,
			App:           app.Name,
			HookPhase:     phase,
			Hook:          &hook,
			ContinueOnErr: continueOnError,
		})
	}
	return operations
}

func (a *App) executeOperation(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	engine *deploy.Engine,
	operation planner.Operation,
) error {
	_, err := a.executeOperationWithIO(
		ctx,
		cfg,
		store,
		engine,
		operation,
		a.Stdout,
		a.Stderr,
		nil,
	)
	return err
}

func (a *App) executeOperationWithIO(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	engine *deploy.Engine,
	operation planner.Operation,
	out, errOut io.Writer,
	interactiveHook interactiveHookFunc,
) (string, error) {
	switch operation.Kind {
	case planner.Deploy:
		fmt.Fprintf(out, "→ %s\n", operation.Description)
		return "", engine.DeployRule(ctx, operation)
	case planner.Hook:
		return a.executeHookOperation(ctx, cfg, store, operation, out, errOut, interactiveHook)
	case planner.PackageObserve:
		owned := operation.Owned
		drift := operation.DriftUnknown
		store.SetPackageOwner(
			operation.Manager,
			operation.Package,
			operation.Args,
			operation.Host,
			&owned,
			&drift,
		)
		return "", store.Save()
	case planner.PackageInstall:
		fmt.Fprintf(out, "→ %s\n", operation.Description)
		return "", a.executePackageInstallWithIO(ctx, cfg, store, operation, out, errOut)
	case planner.PackageUninstall:
		fmt.Fprintf(out, "→ %s\n", operation.Description)
		return "", a.executePackageUninstallWithIO(ctx, cfg, store, operation, out, errOut)
	case planner.PackageRelease:
		return "", a.executePackageRelease(store, operation)
	default:
		return "", fmt.Errorf("unsupported plan operation %s", operation.Kind)
	}
}

func (a *App) executeHookOperation(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	out, errOut io.Writer,
	interactiveHook interactiveHookFunc,
) (string, error) {
	fmt.Fprintf(out, "→ %s\n", operation.Description)
	interactive := cfg.Hooks.Defaults.Interactive
	if operation.Hook.Interactive != nil {
		interactive = *operation.Hook.Interactive
	}
	runner := hooks.Runner{
		Root:     cfg.Root,
		Defaults: cfg.Hooks.Defaults,
		Stdin:    a.Stdin,
		Stdout:   out,
		Stderr:   errOut,
	}
	if interactive && interactiveHook != nil {
		runner.Stdout = a.Stdout
		runner.Stderr = a.Stderr
	}
	var err error
	if interactive && interactiveHook != nil {
		prepared, prepareErr := runner.Prepare(ctx, *operation.Hook)
		if prepareErr != nil {
			err = prepareErr
		} else {
			defer prepared.Close()
			err = prepared.Err(interactiveHook(ctx, prepared))
		}
	} else {
		err = runner.Run(ctx, *operation.Hook)
	}
	run := ""
	if operation.Hook != nil {
		run = operation.Hook.Run
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	var recordErr error
	if store != nil {
		recordErr = store.RecordHook(
			operation.ID,
			operation.App,
			operation.HookPhase,
			run,
			err == nil,
			message,
		)
	}
	if err != nil && !operation.ContinueOnErr {
		if recordErr != nil {
			return "", errors.Join(err, fmt.Errorf("record hook state: %w", recordErr))
		}
		return "", err
	}
	if err != nil {
		warning := fmt.Sprintf("Warning: %v (continue_on_error is enabled)", err)
		fmt.Fprintln(errOut, warning)
		if recordErr != nil {
			return warning, fmt.Errorf("record hook state: %w", recordErr)
		}
		return warning, nil
	}
	if recordErr != nil {
		return "", fmt.Errorf("record hook state: %w", recordErr)
	}
	return "", nil
}

func (a *App) executePackageInstall(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
) error {
	return a.executePackageInstallWithIO(ctx, cfg, store, operation, a.Stdout, a.Stderr)
}

func (a *App) executePackageInstallWithIO(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	stdout, stderr io.Writer,
) error {
	definition, ok := cfg.PackageManagers.Managers[operation.Manager]
	if !ok {
		return fmt.Errorf("package manager %q is not defined", operation.Manager)
	}
	declaration := config.PackageDecl{
		Manager: operation.Manager,
		Package: operation.Package,
		Args:    operation.Args,
	}
	selection := &packages.Selection{
		Manager:      operation.Manager,
		Definition:   definition,
		Declarations: []config.PackageDecl{declaration},
	}
	if status, err := packages.CheckInstalled(ctx, selection, declaration); err == nil && status == packages.Installed {
		owned := false
		if existing := store.Data.Packages[state.PackageKey(operation.Manager, operation.Package)]; existing != nil {
			owned = existing.InstalledByDotkit
		}
		drift := false
		store.SetPackageOwner(operation.Manager, operation.Package, operation.Args, operation.Host, &owned, &drift)
		return store.Save()
	} else if err != nil {
		return err
	}
	argv, err := packages.Command(selection, "install", declaration)
	if err != nil {
		return err
	}
	if err := packages.RunWithIO(ctx, argv, stdout, stderr); err != nil {
		return err
	}
	owned := operation.Owned
	drift := operation.DriftUnknown
	store.SetPackageOwner(operation.Manager, operation.Package, operation.Args, operation.Host, &owned, &drift)
	return store.Save()
}

func (a *App) executePackageUninstall(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
) error {
	return a.executePackageUninstallWithIO(ctx, cfg, store, operation, a.Stdout, a.Stderr)
}

func (a *App) executePackageUninstallWithIO(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	stdout, stderr io.Writer,
) error {
	key := state.PackageKey(operation.Manager, operation.Package)
	record := store.Data.Packages[key]
	if record != nil {
		remaining := state.RemoveOwner(record.Owners, operation.Host)
		if len(remaining) > 0 {
			record.Owners = remaining
			return store.Save()
		}
	}
	definition, ok := cfg.PackageManagers.Managers[operation.Manager]
	if !ok {
		return fmt.Errorf("package manager %q is not defined", operation.Manager)
	}
	declaration := config.PackageDecl{
		Manager: operation.Manager,
		Package: operation.Package,
		Args:    operation.Args,
	}
	selection := &packages.Selection{
		Manager:      operation.Manager,
		Definition:   definition,
		Declarations: []config.PackageDecl{declaration},
	}
	status, err := packages.CheckInstalled(ctx, selection, declaration)
	if err != nil {
		return err
	}
	if status == packages.NotInstalled {
		delete(store.Data.Packages, key)
		return store.Save()
	}
	argv, err := packages.Command(selection, "uninstall", declaration)
	if err != nil {
		return err
	}
	if err := packages.RunWithIO(ctx, argv, stdout, stderr); err != nil {
		return err
	}
	delete(store.Data.Packages, key)
	return store.Save()
}

func (a *App) executePackageRelease(store *state.Store, operation planner.Operation) error {
	record := store.RemovePackageOwner(operation.Manager, operation.Package, operation.Host)
	if record != nil && len(record.Owners) == 0 {
		delete(store.Data.Packages, state.PackageKey(operation.Manager, operation.Package))
	}
	return store.Save()
}

func backupCurrent(store *state.Store, cfg *config.Config, target string) (string, error) {
	exists, err := fsutil.Exists(target)
	if err != nil || !exists {
		return "", err
	}
	suffix := cfg.Config.BackupSuffix
	if suffix == "" {
		suffix = ".dotkit.bak"
	}
	path := store.BackupPath(target, suffix)
	if err := fsutil.Backup(target, path); err != nil {
		return "", err
	}
	return path, nil
}
