package cli

import (
	"os"
	"path/filepath"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/planner"
	"dotkit/internal/tui"
)

func firstEncryptionOperation(
	cfg *config.Config,
	operations []planner.Operation,
) (int, bool, error) {
	for index, operation := range operations {
		required, err := operationRequiresDecryption(cfg, operation)
		if err != nil {
			return -1, false, err
		}
		if required {
			return index, true, nil
		}
	}
	return -1, false, nil
}

func operationRequiresDecryption(
	cfg *config.Config,
	operation planner.Operation,
) (bool, error) {
	if operation.Kind != planner.Deploy || len(operation.EncryptedFiles) == 0 {
		return false, nil
	}
	source := filepath.Clean(cfg.ResolveSourcePath(operation.Source))
	info, err := os.Lstat(source)
	if err != nil {
		return false, err
	}
	if info.Mode().IsRegular() {
		return configuredCiphertext(cfg, operation, source)
	}
	if !info.IsDir() {
		return false, nil
	}
	requiresDecryption := false
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == source {
			return nil
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if config.RuleExcludes(config.ConfigRule{Exclude: operation.Excludes}, relative) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		entryInfo, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !entryInfo.Mode().IsRegular() {
			return nil
		}
		required, err := configuredCiphertext(cfg, operation, path)
		if err != nil {
			return err
		}
		if required {
			requiresDecryption = true
			return filepath.SkipAll
		}
		return nil
	})
	return requiresDecryption, err
}

func configuredCiphertext(
	cfg *config.Config,
	operation planner.Operation,
	path string,
) (bool, error) {
	if !operation.EncryptionConfigured(path) {
		return false, nil
	}
	return crypto.IsEncrypted(path, cfg.Encryption.Header())
}

func (a *App) refreshPendingCryptoItems(
	inventory *dashboardInventory,
	inspections *applyInspections,
	api tui.DashboardExecAPI,
) {
	if inventory == nil || inspections == nil || api == nil {
		return
	}
	for _, ruleID := range inspections.cryptoPendingRules() {
		satisfied, inspected := inspections.configSatisfied(ruleID)
		if !inspected || !satisfied {
			continue
		}
		for _, index := range inventory.itemByKey[ruleDashboardItemKey(ruleID)] {
			api.SetState(index, tui.ItemReady)
		}
	}
}
