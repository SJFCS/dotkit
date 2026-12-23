package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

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
	plan, err := a.buildApplyPlan(cfg, store, selection, options.skipPackages, options.skipConfig)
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
	if len(plan.Operations) == 0 && checkpoint == nil {
		(&planner.Plan{}).Print(a.Stdout)
		return nil
	}
	if a.useDashboard() {
		return a.commandApplyDashboard(ctx, cfg, plan, checkpoint, options)
	}
	if checkpoint != nil {
		fmt.Fprintf(a.Stdout, "存在待恢复检查点：%s -> %s\n", checkpoint.Operation, checkpoint.Target)
	}
	plan.Print(a.Stdout)
	if options.dryRun {
		return nil
	}
	if !options.yes {
		confirmed, err := a.uiConfirm(
			"执行以上计划？",
			"确认后将修改目标文件并执行计划中的操作",
			"执行",
			"取消",
		)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(a.Stdout, "已取消。")
			return nil
		}
	}
	lock, err := state.AcquireLock(cfg.StateDir())
	if err != nil {
		return err
	}
	defer lock.Release()
	store, err = state.Open(cfg.StateDir())
	if err != nil {
		return err
	}
	crypt := &crypto.Manager{
		Settings: cfg.Encryption,
		State:    store,
		Root:     cfg.Root,
		Stdout:   a.Stdout,
		Stderr:   a.Stderr,
	}
	if !options.skipConfig {
		if err := crypt.Recover(ctx); err != nil {
			return err
		}
	}
	engine := &deploy.Engine{
		Config: cfg,
		State:  store,
		Crypto: crypt,
		Facts:  a.hostFacts(),
		Stdout: a.Stdout,
		Stderr: a.Stderr,
	}
	for _, operation := range plan.Operations {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.executeOperation(ctx, cfg, store, engine, operation); err != nil {
			return err
		}
	}
	return store.Save()
}

type applyTaskRef struct {
	recovery  bool
	operation planner.Operation
}

func (a *App) commandApplyDashboard(
	ctx context.Context,
	cfg *config.Config,
	plan *planner.Plan,
	checkpoint *state.Checkpoint,
	options applyFlags,
) error {
	tasks, refs := buildPlanDashboardTasks(plan, checkpoint)
	dashboardOptions := tui.DashboardOptions{
		Title:     "执行计划",
		Hosts:     plan.Hosts,
		Preview:   options.dryRun,
		AutoStart: options.yes,
		Input:     a.Stdin,
		Output:    a.Stdout,
	}
	result, err := a.runDashboard(ctx, dashboardOptions, tasks, func(
		execCtx context.Context,
		api tui.DashboardExecAPI,
	) error {
		return a.executeApplyDashboardTasks(execCtx, cfg, checkpoint, options, refs, api)
	})
	switch result.Status {
	case tui.DashboardCanceled:
		fmt.Fprintln(a.Stdout, "已取消。")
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

func buildPlanDashboardTasks(
	plan *planner.Plan,
	checkpoint *state.Checkpoint,
) ([]tui.Task, []applyTaskRef) {
	var tasks []tui.Task
	var refs []applyTaskRef
	if checkpoint != nil {
		tasks = append(tasks, tui.Task{
			ID:          "checkpoint",
			App:         "主机级",
			Group:       "检查点恢复",
			Description: fmt.Sprintf("恢复加密检查点：%s -> %s", checkpoint.Operation, checkpoint.Target),
			Kind:        "checkpoint",
		})
		refs = append(refs, applyTaskRef{recovery: true})
	}
	for _, group := range planner.GroupOperations(plan.Operations) {
		for _, section := range group.Sections {
			for _, operation := range section.Operations {
				tasks = append(tasks, tui.Task{
					ID:          operation.ID,
					App:         group.App,
					Group:       section.Name,
					Description: operation.Description,
					Kind:        string(operation.Kind),
				})
				refs = append(refs, applyTaskRef{operation: operation})
			}
		}
	}
	return tasks, refs
}

func (a *App) executeApplyDashboardTasks(
	ctx context.Context,
	cfg *config.Config,
	checkpoint *state.Checkpoint,
	options applyFlags,
	refs []applyTaskRef,
	api tui.DashboardExecAPI,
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
	recoveryIndex := -1
	if checkpoint != nil {
		recoveryIndex = 0
	}
	if !options.skipConfig {
		if recoveryIndex >= 0 {
			api.SetState(recoveryIndex, tui.TaskRunning)
			writer := api.Writer(recoveryIndex)
			crypt := &crypto.Manager{
				Settings: cfg.Encryption,
				State:    store,
				Root:     cfg.Root,
				Stdout:   writer,
				Stderr:   writer,
			}
			if err := crypt.Recover(ctx); err != nil {
				api.Flush(recoveryIndex)
				api.SetState(recoveryIndex, tui.TaskFailed)
				return err
			}
			api.Flush(recoveryIndex)
			api.SetState(recoveryIndex, tui.TaskSuccess)
		} else {
			crypt := &crypto.Manager{
				Settings: cfg.Encryption,
				State:    store,
				Root:     cfg.Root,
			}
			if err := crypt.Recover(ctx); err != nil {
				return err
			}
		}
	}
	for index, ref := range refs {
		if ref.recovery {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		api.SetState(index, tui.TaskRunning)
		writer := api.Writer(index)
		crypt := &crypto.Manager{
			Settings: cfg.Encryption,
			State:    store,
			Root:     cfg.Root,
			Stdout:   writer,
			Stderr:   writer,
		}
		engine := &deploy.Engine{
			Config: cfg,
			State:  store,
			Crypto: crypt,
			Facts:  a.hostFacts(),
			Stdout: writer,
			Stderr: writer,
		}
		taskIndex := index
		interactiveHook := func(hookCtx context.Context, prepared *hooks.PreparedCommand) error {
			return api.RunInteractive(hookCtx, taskIndex, prepared.Cmd)
		}
		warning, err := a.executeOperationWithIO(
			ctx,
			cfg,
			store,
			engine,
			ref.operation,
			writer,
			writer,
			interactiveHook,
		)
		api.Flush(index)
		if err != nil {
			api.SetState(index, tui.TaskFailed)
			return err
		}
		if warning != "" {
			api.SetState(index, tui.TaskWarning)
		} else {
			api.SetState(index, tui.TaskSuccess)
		}
	}
	return store.Save()
}

func (a *App) buildApplyPlan(
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	skipPackages, skipConfig bool,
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
				target = filepath.Clean(cfg.ResolveProjectPath(target))
				if previousSource, exists := targetSources[target]; exists && previousSource != source {
					return nil, fmt.Errorf("target %s is claimed by both %s and %s", target, previousSource, source)
				}
				targetSources[target] = source
			}
		}
		if !skipPackages {
			plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "pre_install", selection.Owner)...)
			packageOps, err := a.packageInstallOperations(cfg, store, app, platform, selection.Owner)
			if err != nil {
				return nil, err
			}
			for _, operation := range packageOps {
				key := state.PackageKey(operation.Manager, operation.Package)
				if seenPackages[key] {
					continue
				}
				seenPackages[key] = true
				plan.Operations = append(plan.Operations, operation)
			}
			plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "post_install", selection.Owner)...)
		}
		if !skipConfig {
			plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "pre_deploy", selection.Owner)...)
			deployOps, err := a.deployOperations(cfg, store, app, platform, selection.Owner, registeredFiles)
			if err != nil {
				return nil, err
			}
			plan.Operations = append(plan.Operations, deployOps...)
			plan.Operations = append(plan.Operations, a.hookOperations(cfg, app, "post_deploy", selection.Owner)...)
		}
	}
	return plan, nil
}

func (a *App) deployOperations(
	cfg *config.Config,
	store *state.Store,
	app *config.Application,
	platform, owner string,
	registeredFiles map[string]config.EncryptionFile,
) ([]planner.Operation, error) {
	var operations []planner.Operation
	for index, rule := range app.Config {
		target, ok := config.PlatformTarget(rule, platform)
		if !ok {
			continue
		}
		target = filepath.Clean(cfg.ResolveProjectPath(target))
		source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
		mode := rule.Mode
		if mode == "" {
			mode = cfg.DefaultMode()
		}
		ruleID := planner.RuleID(app.Name, index, source, target, mode)
		operation := planner.Operation{
			ID:             planner.StableID(planner.Deploy, ruleID),
			Kind:           planner.Deploy,
			Description:    fmt.Sprintf("部署 %s -> %s (%s)", source, target, mode),
			Host:           owner,
			App:            app.Name,
			Source:         rule.Source,
			Target:         target,
			Rule:           ruleID,
			Mode:           mode,
			EncryptedFiles: encryptedSourceSet(registeredFiles),
			Excludes:       append([]string(nil), rule.Exclude...),
			Permissions:    rule.Permissions,
		}
		satisfied, err := deploy.IsSatisfied(cfg, store, operation, a.hostFacts())
		if err != nil {
			return nil, err
		}
		if satisfied {
			continue
		}
		operations = append(operations, operation)
	}
	return operations, nil
}

func encryptedSourceSet(registered map[string]config.EncryptionFile) map[string]bool {
	result := make(map[string]bool, len(registered))
	for path := range registered {
		result[path] = true
	}
	return result
}

func (a *App) packageInstallOperations(
	cfg *config.Config,
	store *state.Store,
	app *config.Application,
	platform, owner string,
) ([]planner.Operation, error) {
	selection, err := packages.SelectForApp(cfg, app, platform, a.PackageAPI)
	if err != nil || selection == nil {
		return nil, err
	}
	var operations []planner.Operation
	for _, declaration := range selection.Declarations {
		installed, err := packages.CheckInstalled(a.context(), selection, declaration)
		if err != nil {
			return nil, err
		}
		key := state.PackageKey(selection.Manager, declaration.Package)
		existing := store.Data.Packages[key]
		existingOwned := existing != nil && existing.InstalledByDotkit
		switch installed {
		case packages.Installed:
			operations = append(operations, planner.Operation{
				ID:           planner.StableID(planner.PackageObserve, key),
				Kind:         planner.PackageObserve,
				Description:  fmt.Sprintf("登记已安装包引用 %s:%s", selection.Manager, declaration.Package),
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
				Description: fmt.Sprintf("安装 %s:%s", selection.Manager, declaration.Package),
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
				Description:  fmt.Sprintf("执行幂等安装 %s:%s（状态未知）", selection.Manager, declaration.Package),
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
			Description:   fmt.Sprintf("执行 %s Hook：%s", phase, hook.Run),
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

type interactiveHookFunc func(ctx context.Context, prepared *hooks.PreparedCommand) error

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
		if err != nil && !operation.ContinueOnErr {
			return "", err
		}
		if err != nil {
			warning := fmt.Sprintf("警告：%v（continue_on_error 已开启）", err)
			fmt.Fprintln(errOut, warning)
			return warning, nil
		}
		return "", nil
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
	if record == nil {
		return nil
	}
	remaining := without(record.Owners, operation.Host)
	if len(remaining) > 0 || !record.InstalledByDotkit {
		record.Owners = remaining
		if len(record.Owners) == 0 {
			delete(store.Data.Packages, key)
		}
		return store.Save()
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

func sortedPackageRecords(records map[string]*state.PackageRecord, owner string) []*state.PackageRecord {
	var result []*state.PackageRecord
	for _, record := range records {
		for _, candidate := range record.Owners {
			if candidate == owner {
				result = append(result, record)
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return state.PackageKey(result[i].Manager, result[i].Package) <
			state.PackageKey(result[j].Manager, result[j].Package)
	})
	return result
}
