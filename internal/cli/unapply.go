package cli

import (
	"fmt"
	"sort"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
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
		selection.Owner,
		force,
		options.skipPackages,
		options.skipConfig,
	)
	if err != nil {
		return err
	}
	plan.Hosts = []string{selection.Label}
	plan.Print(a.Stdout)
	if dryRun {
		return nil
	}
	if len(plan.Operations) == 0 {
		return nil
	}
	if !yes {
		description := "确认后将恢复目标文件并清理 dotkit 管理的包与状态"
		if options.skipPackages {
			description = "确认后只恢复目标文件并保留包状态"
		}
		if options.skipConfig {
			description = "确认后只清理 dotkit 管理的包，不恢复目标文件"
		}
		confirmed, err := a.uiConfirm(
			"执行撤销计划？",
			description,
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
	ctx := a.context()
	if !options.skipConfig {
		crypt := &crypto.Manager{Settings: cfg.Encryption, State: store, Root: cfg.Root}
		if err := crypt.Recover(ctx); err != nil {
			return err
		}
	}
	for _, operation := range plan.Operations {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch operation.Kind {
		case planner.RestoreFile:
			if err := a.executeRestoreFile(cfg, store, operation); err != nil {
				return err
			}
		case planner.PackageUninstall:
			fmt.Fprintf(a.Stdout, "→ %s\n", operation.Description)
			if err := a.executePackageUninstall(ctx, cfg, store, operation); err != nil {
				return err
			}
		case planner.PackageRelease:
			if err := a.executePackageRelease(store, operation); err != nil {
				return err
			}
		}
	}
	return store.Save()
}

func (a *App) buildUnapplyPlan(
	cfg *config.Config,
	store *state.Store,
	owner string,
	force bool,
	skipPackages, skipConfig bool,
) (*planner.Plan, error) {
	plan := &planner.Plan{}
	if !skipConfig {
		var targets []string
		for target, record := range store.Data.Files {
			if contains(record.Owners, owner) {
				targets = append(targets, target)
			}
		}
		sort.Strings(targets)
		for _, target := range targets {
			record := store.Data.Files[target]
			otherOwners := without(record.Owners, owner)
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
			description := fmt.Sprintf("恢复或移除 %s", target)
			if record.Backup != "" {
				description = fmt.Sprintf("从备份恢复 %s", target)
			}
			if force {
				description += "（先备份当前内容）"
			}
			plan.Operations = append(plan.Operations, planner.Operation{
				ID:          planner.StableID(planner.RestoreFile, target),
				Kind:        planner.RestoreFile,
				Description: description,
				App:         record.App,
				Source:      record.Source,
				Target:      target,
				Rule:        record.Rule,
				Backup:      record.Backup,
				SecretCopy:  record.SecretCopy,
				Force:       force,
			})
		}
	}
	if !skipPackages {
		for _, record := range sortedPackageRecords(store.Data.Packages, owner) {
			remaining := without(record.Owners, owner)
			key := state.PackageKey(record.Manager, record.Package)
			if len(remaining) > 0 || !record.InstalledByDotkit {
				plan.Operations = append(plan.Operations, planner.Operation{
					ID:          planner.StableID(planner.PackageRelease, key+":"+owner),
					Kind:        planner.PackageRelease,
					Description: fmt.Sprintf("移除包引用 %s:%s（保留软件包）", record.Manager, record.Package),
					Host:        owner,
					Manager:     record.Manager,
					Package:     record.Package,
				})
				continue
			}
			plan.Operations = append(plan.Operations, planner.Operation{
				ID:          planner.StableID(planner.PackageUninstall, key),
				Kind:        planner.PackageUninstall,
				Description: fmt.Sprintf("卸载 dotkit 安装且不再引用的包 %s:%s", record.Manager, record.Package),
				Host:        owner,
				Manager:     record.Manager,
				Package:     record.Package,
				Args:        record.Args,
			})
		}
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

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func without(values []string, unwanted string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != unwanted {
			result = append(result, value)
		}
	}
	return result
}
