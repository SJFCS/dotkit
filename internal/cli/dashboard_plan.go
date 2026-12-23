package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/deploy"
	"dotkit/internal/packages"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

func (a *App) buildApplyDashboardInventory(
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	checkpoint *state.Checkpoint,
	options applyFlags,
) (*dashboardInventory, *applyInspections, error) {
	inventory := newDashboardInventory()
	inspections := newApplyInspections()
	if checkpoint != nil {
		inventory.checkpointAppIndex = len(inventory.apps)
		inventory.appendApp(
			"主机级",
			[]tui.PlanItem{checkpointDashboardItem(checkpoint)},
			[]dashboardItemRef{{}},
		)
	}

	platform := a.platform()
	facts := a.hostFacts()
	registeredFiles := map[string]config.EncryptionFile{}
	if !options.skipConfig {
		var err error
		registeredFiles, err = inventoryEncryptionFiles(cfg, selection.Applications)
		if err != nil {
			return nil, nil, err
		}
	}
	targetSources := map[string]string{}

	for _, app := range selection.Applications {
		var items []tui.PlanItem
		var refs []dashboardItemRef
		for _, operation := range a.hookOperations(cfg, app, "pre_install", selection.Owner) {
			items = append(items, hookDashboardItem(operation, store))
			refs = append(refs, dashboardItemRef{
				key: hookDashboardItemKey(operation.ID),
			})
		}
		if !options.skipPackages {
			packageSelection, err := packages.SelectForApp(cfg, app, platform, a.PackageAPI)
			if err != nil {
				return nil, nil, err
			}
			if packageSelection != nil {
				for _, declaration := range packageSelection.Declarations {
					declaration := declaration
					checkSelection := packageSelection
					packageKey := state.PackageKey(
						packageSelection.Manager,
						declaration.Package,
					)
					note := ""
					if _, ok := packages.InstalledCheckCommand(packageSelection, declaration); !ok {
						note = "未配置安装检测命令，执行时将直接安装"
					}
					item := tui.PlanItem{
						Kind:    tui.ItemPackage,
						Name:    declaration.Package,
						Manager: packageSelection.Manager,
						Args:    append([]string(nil), declaration.Args...),
						Note:    note,
						Check: func(ctx context.Context) tui.CheckResult {
							installed, err := packages.CheckInstalled(ctx, checkSelection, declaration)
							inspections.recordPackage(packageKey, installed, err)
							if err != nil {
								return tui.CheckResult{Err: err}
							}
							switch installed {
							case packages.Installed:
								return tui.CheckResult{State: tui.CheckReady}
							case packages.NotInstalled:
								return tui.CheckResult{State: tui.CheckPending}
							default:
								return tui.CheckResult{State: tui.CheckUnknown}
							}
						},
					}
					items = append(items, item)
					refs = append(refs, dashboardItemRef{
						key: packageDashboardItemKey(
							packageSelection.Manager,
							declaration.Package,
						),
					})
				}
			}
		}
		if !options.skipConfig {
			for index, rule := range app.Config {
				target, ok := config.PlatformTarget(rule, platform)
				if !ok {
					continue
				}
				source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
				target = filepath.Clean(cfg.ResolveTargetPath(target))
				if previousSource, exists := targetSources[target]; exists && previousSource != source {
					return nil, nil, fmt.Errorf("target %s is claimed by both %s and %s", target, previousSource, source)
				}
				targetSources[target] = source
				operation := deployOperation(
					cfg,
					app,
					index,
					rule,
					target,
					selection.Owner,
					registeredFiles,
				)
				encrypted, encryptedFiles := encryptedRuleDetails(rule, source, registeredFiles)
				if operation.Mode == "symlink" {
					encrypted = false
					encryptedFiles = nil
				}
				checkFacts := facts
				item := tui.PlanItem{
					Kind:           tui.ItemConfig,
					Target:         target,
					Mode:           operation.Mode,
					Encrypted:      encrypted,
					EncryptedFiles: encryptedFiles,
					Source:         rule.Source,
					SourcePath:     source,
					Excludes:       append([]string(nil), rule.Exclude...),
					Permissions:    rule.Permissions,
					Check: func(context.Context) tui.CheckResult {
						satisfied, err := deploy.IsSatisfied(cfg, store, operation, checkFacts)
						inspections.recordConfig(operation.Rule, satisfied, err)
						if err != nil {
							return tui.CheckResult{Err: err}
						}
						if satisfied {
							return tui.CheckResult{State: tui.CheckReady}
						}
						return tui.CheckResult{State: tui.CheckPending}
					},
				}
				items = append(items, item)
				refs = append(refs, dashboardItemRef{
					key: ruleDashboardItemKey(operation.Rule),
				})
			}
		}
		for _, operation := range a.hookOperations(cfg, app, "post_install", selection.Owner) {
			items = append(items, hookDashboardItem(operation, store))
			refs = append(refs, dashboardItemRef{
				key: hookDashboardItemKey(operation.ID),
			})
		}
		inventory.appendApp(app.Name, items, refs)
	}
	inventory.rebuildItemIndex()
	return inventory, inspections, nil
}

func inventoryEncryptionFiles(
	cfg *config.Config,
	apps []*config.Application,
) (map[string]config.EncryptionFile, error) {
	result := map[string]config.EncryptionFile{}
	add := func(path string) {
		path = filepath.Clean(path)
		result[path] = config.EncryptionFile{Path: path}
	}
	for _, app := range apps {
		for _, rule := range app.Config {
			if !rule.Encrypt {
				continue
			}
			mode := config.EffectiveRuleMode(cfg, rule)
			if mode != "copy" && mode != "template" {
				return nil, fmt.Errorf(
					"application %q encrypted source %s uses unsupported mode %q; use copy or template",
					app.Name,
					rule.Source,
					mode,
				)
			}
			source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
			info, err := os.Lstat(source)
			if err != nil {
				continue
			}
			if info.Mode().IsRegular() {
				add(source)
				continue
			}
			if !info.IsDir() {
				return nil, fmt.Errorf(
					"application %q encrypted source %s must be a regular file or directory",
					app.Name,
					source,
				)
			}
			_ = filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return nil
				}
				if path == source {
					return nil
				}
				relative, err := filepath.Rel(source, path)
				if err != nil {
					return nil
				}
				if config.RuleExcludes(rule, relative) {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if entry.IsDir() {
					return nil
				}
				info, err := os.Lstat(path)
				if err == nil && info.Mode().IsRegular() {
					add(path)
				}
				return nil
			})
		}
	}
	return result, nil
}

func encryptedRuleDetails(
	rule config.ConfigRule,
	source string,
	registered map[string]config.EncryptionFile,
) (bool, []string) {
	encrypted := rule.Encrypt
	var files []string
	info, err := os.Lstat(source)
	if err == nil && info.IsDir() {
		for path := range registered {
			relative, relErr := filepath.Rel(source, path)
			if relErr != nil ||
				relative == "." ||
				relative == ".." ||
				strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				continue
			}
			relative = filepath.ToSlash(relative)
			if config.RuleExcludes(rule, relative) {
				continue
			}
			files = append(files, relative)
		}
	} else if _, ok := registered[filepath.Clean(source)]; ok {
		files = append(files, filepath.Base(source))
	}
	sort.Strings(files)
	if len(files) > 0 {
		encrypted = true
	}
	return encrypted, files
}

func (a *App) buildUnapplyDashboardInventory(
	cfg *config.Config,
	store *state.Store,
	selection *hostSelection,
	plan *planner.Plan,
	checkpoint *state.Checkpoint,
	skipPackages, skipConfig bool,
) (*dashboardInventory, error) {
	inventory := newDashboardInventory()
	if checkpoint != nil {
		inventory.checkpointAppIndex = len(inventory.apps)
		inventory.appendApp(
			"检查点恢复",
			[]tui.PlanItem{checkpointDashboardItem(checkpoint)},
			[]dashboardItemRef{{}},
		)
	}

	type hookBucket struct {
		app   string
		phase string
	}
	packageOps := map[string]planner.Operation{}
	restoreOps := map[string]planner.Operation{}
	hookOps := map[hookBucket][]planner.Operation{}
	for _, operation := range plan.Operations {
		switch operation.Kind {
		case planner.PackageUninstall, planner.PackageRelease:
			key := state.PackageKey(operation.Manager, operation.Package)
			packageOps[key] = operation
		case planner.RestoreFile:
			restoreOps[operation.Target] = operation
		case planner.Hook:
			bucket := hookBucket{app: operation.App, phase: operation.HookPhase}
			hookOps[bucket] = append(hookOps[bucket], operation)
		}
	}

	matched := map[string]bool{}
	platform := a.platform()
	for _, app := range selection.Applications {
		var items []tui.PlanItem
		var refs []dashboardItemRef
		appendHookPhase := func(phase string) {
			for _, operation := range hookOps[hookBucket{app: app.Name, phase: phase}] {
				items = append(items, hookDashboardItem(operation, store))
				refs = append(refs, dashboardItemRef{
					key: hookDashboardItemKey(operation.ID),
				})
				matched[operation.ID] = true
			}
		}
		appendHookPhase("pre_uninstall")
		if !skipConfig {
			for _, rule := range app.Config {
				target, ok := config.PlatformTarget(rule, platform)
				if !ok {
					continue
				}
				target = filepath.Clean(cfg.ResolveTargetPath(target))
				if operation, ok := restoreOps[target]; ok {
					item, _ := unapplyDashboardItem(operation, store)
					items = append(items, item)
					refs = append(refs, dashboardItemRef{
						key: targetDashboardItemKey(operation.Target),
					})
					matched[operation.ID] = true
					continue
				}
				items = append(
					items,
					unapplyConfigPlaceholder(cfg, store, selection.Owner, rule, target),
				)
				refs = append(refs, dashboardItemRef{})
			}
		}
		if !skipPackages {
			packageSelection, err := packages.SelectForApp(cfg, app, platform, a.PackageAPI)
			if err != nil {
				return nil, err
			}
			if packageSelection != nil {
				for _, declaration := range packageSelection.Declarations {
					key := state.PackageKey(packageSelection.Manager, declaration.Package)
					if operation, ok := packageOps[key]; ok {
						item, _ := unapplyDashboardItem(operation, store)
						items = append(items, item)
						refs = append(refs, dashboardItemRef{
							key: packageDashboardItemKey(
								operation.Manager,
								operation.Package,
							),
						})
						matched[operation.ID] = true
						continue
					}
					items = append(
						items,
						unapplyPackagePlaceholder(
							store,
							selection.Owner,
							packageSelection.Manager,
							declaration,
						),
					)
					refs = append(refs, dashboardItemRef{})
				}
			}
		}
		appendHookPhase("post_uninstall")
		inventory.appendApp(app.Name, items, refs)
	}

	var leftoverOrder []string
	leftoverItems := map[string][]tui.PlanItem{}
	leftoverRefs := map[string][]dashboardItemRef{}
	for _, operation := range plan.Operations {
		if matched[operation.ID] {
			continue
		}
		item, ok := unapplyDashboardItem(operation, store)
		if !ok {
			continue
		}
		appName := strings.TrimSpace(operation.App)
		if appName == "" {
			appName = "主机级"
		}
		if _, exists := leftoverItems[appName]; !exists {
			leftoverOrder = append(leftoverOrder, appName)
		}
		leftoverItems[appName] = append(leftoverItems[appName], item)
		key, _ := dashboardItemKeyForOperation(operation)
		leftoverRefs[appName] = append(
			leftoverRefs[appName],
			dashboardItemRef{key: key},
		)
	}
	for _, appName := range leftoverOrder {
		inventory.appendOrMergeApp(
			appName,
			leftoverItems[appName],
			leftoverRefs[appName],
		)
	}
	inventory.rebuildItemIndex()
	return inventory, nil
}

func unapplyDashboardItem(
	operation planner.Operation,
	store *state.Store,
) (tui.PlanItem, bool) {
	switch operation.Kind {
	case planner.RestoreFile:
		var record *state.FileRecord
		if store != nil {
			record = store.Data.Files[operation.Target]
		}
		mode := operation.Mode
		encrypted := false
		permissions := operation.Permissions
		if record != nil {
			if mode == "" {
				mode = record.Mode
			}
			encrypted = record.Encrypt && mode != "symlink"
			if permissions == "" {
				permissions = record.Permissions
			}
		}
		note := "移除 dotkit 管理的目标"
		if operation.Backup != "" {
			note = "从部署前备份恢复"
		} else if operation.Force {
			note = "先备份当前内容，再移除目标"
		}
		return tui.PlanItem{
			Kind:        tui.ItemConfig,
			Target:      operation.Target,
			Mode:        mode,
			Encrypted:   encrypted,
			Source:      operation.Source,
			Permissions: permissions,
			Note:        note,
			Labels: tui.ItemLabels{
				Ready:   "已恢复",
				Pending: "待恢复",
				Running: "恢复中",
				Failed:  "恢复失败",
			},
		}, true
	case planner.PackageUninstall:
		return tui.PlanItem{
			Kind:    tui.ItemPackage,
			Name:    operation.Package,
			Manager: operation.Manager,
			Args:    append([]string(nil), operation.Args...),
			Note:    "卸载所选应用声明的软件包",
			Labels: tui.ItemLabels{
				Ready:   "已卸载",
				Pending: "待卸载",
				Running: "卸载中",
				Failed:  "卸载失败",
			},
		}, true
	case planner.PackageRelease:
		return tui.PlanItem{
			Kind:    tui.ItemPackage,
			Name:    operation.Package,
			Manager: operation.Manager,
			Note:    "仍被其他主机或应用引用，不卸载，只移除本机管理记录",
			Labels: tui.ItemLabels{
				Ready:   "已解除管理",
				Pending: "待解除管理",
				Running: "解除管理中",
				Failed:  "解除失败",
			},
		}, true
	case planner.Hook:
		return hookDashboardItem(operation, store), true
	default:
		return tui.PlanItem{}, false
	}
}

func unapplyConfigPlaceholder(
	cfg *config.Config,
	store *state.Store,
	owner string,
	rule config.ConfigRule,
	target string,
) tui.PlanItem {
	mode := config.EffectiveRuleMode(cfg, rule)
	ready := "已恢复"
	note := "没有需要恢复的 dotkit 部署记录"
	if store != nil {
		if record := store.Data.Files[target]; record != nil &&
			len(record.Owners) > 0 && !state.HasOwner(record.Owners, owner) {
			ready = "已保留"
			note = "目标仍由其他主机或应用管理，本机无需恢复"
		}
	}
	return tui.PlanItem{
		Kind:           tui.ItemConfig,
		Target:         target,
		Mode:           mode,
		Encrypted:      rule.Encrypt && mode != "symlink",
		Source:         rule.Source,
		SourcePath:     filepath.Clean(cfg.ResolveSourcePath(rule.Source)),
		Excludes:       append([]string(nil), rule.Exclude...),
		Permissions:    rule.Permissions,
		Note:           note,
		InitiallyReady: true,
		Labels: tui.ItemLabels{
			Ready:   ready,
			Pending: "待恢复",
			Running: "恢复中",
			Failed:  "恢复失败",
		},
	}
}

func unapplyPackagePlaceholder(
	store *state.Store,
	owner, manager string,
	declaration config.PackageDecl,
) tui.PlanItem {
	ready := "已卸载"
	note := "没有需要卸载的本机软件包记录"
	if store != nil {
		key := state.PackageKey(manager, declaration.Package)
		if record := store.Data.Packages[key]; record != nil &&
			len(record.Owners) > 0 && !state.HasOwner(record.Owners, owner) {
			ready = "已保留"
			note = "仍由其他主机或应用管理，本机无需卸载"
		}
	}
	return tui.PlanItem{
		Kind:           tui.ItemPackage,
		Name:           declaration.Package,
		Manager:        manager,
		Args:           append([]string(nil), declaration.Args...),
		Note:           note,
		InitiallyReady: true,
		Labels: tui.ItemLabels{
			Ready:   ready,
			Pending: "待卸载",
			Running: "卸载中",
			Failed:  "卸载失败",
		},
	}
}

func hookDashboardItem(operation planner.Operation, store *state.Store) tui.PlanItem {
	command := ""
	if operation.Hook != nil {
		command = operation.Hook.Run
	}
	item := tui.PlanItem{
		Kind:    tui.ItemHook,
		Name:    operation.HookPhase,
		Command: command,
		Labels: tui.ItemLabels{
			Ready:   "已执行",
			Pending: "待执行",
			Running: "执行中",
			Failed:  "执行失败",
		},
	}
	if store != nil {
		if record := store.Data.Hooks[operation.ID]; record != nil {
			if record.Succeeded {
				item.InitiallyReady = true
				if record.ExecutedAt != "" {
					item.Note = "上次执行：" + record.ExecutedAt
				}
			} else if record.Error != "" {
				item.Note = "上次执行失败：" + record.Error
			}
		}
	}
	return item
}
