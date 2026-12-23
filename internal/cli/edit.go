package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/state"
)

func (a *App) commandEdit(root, inputPath string) error {
	cfg, err := a.loadConfig(root)
	if err != nil {
		return err
	}
	input, err := a.absolute(inputPath)
	if err != nil {
		return err
	}
	source, configured, err := resolveManagedFile(cfg, input)
	if err != nil {
		return err
	}
	ctx := a.context()
	var sessionEnv crypto.SessionEnv
	if configured {
		encrypted, err := crypto.IsEncrypted(source, cfg.Encryption.Header())
		if err != nil {
			return err
		}
		if encrypted {
			sessionEnv, _, err = a.acquireEncryptionSession(ctx, cfg, nil, -1)
			if err != nil {
				return err
			}
		}
	}
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		recoverConfig: true,
		stdout:        a.Stdout,
		stderr:        a.Stderr,
		sessionEnv:    sessionEnv,
	}, func(_ *state.Store, crypt *crypto.Manager) error {
		wasEncrypted := false
		if configured {
			var err error
			wasEncrypted, err = crypt.IsEncrypted(source)
			if err != nil {
				return err
			}
			if wasEncrypted {
				if err := a.editEncrypted(ctx, crypt, source); err != nil {
					return err
				}
				fmt.Fprintf(a.Stdout, "Encrypted and updated %s\n", source)
				return nil
			}
		}
		return a.runEditor(source)
	})
}

func (a *App) editEncrypted(ctx context.Context, crypt *crypto.Manager, source string) error {
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("encrypted file %s must be a regular file", source)
	}
	tempDir, err := os.MkdirTemp("", "dotkit-edit-*")
	if err != nil {
		return fmt.Errorf("create private edit directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	plainPath := filepath.Join(tempDir, filepath.Base(source))
	if err := crypt.Decrypt(ctx, source, plainPath); err != nil {
		return err
	}
	if err := a.runEditor(plainPath); err != nil {
		return err
	}
	editedInfo, err := os.Lstat(plainPath)
	if err != nil {
		return fmt.Errorf("inspect edited file: %w", err)
	}
	if !editedInfo.Mode().IsRegular() {
		return fmt.Errorf("edited file %s must be a regular file", plainPath)
	}
	if err := os.Chmod(plainPath, sourceInfo.Mode().Perm()); err != nil {
		return err
	}
	return crypt.Encrypt(ctx, plainPath, source)
}

func resolveManagedFile(cfg *config.Config, input string) (string, bool, error) {
	apps, err := config.LoadApplications(cfg)
	if err != nil {
		return "", false, err
	}
	encryptedFiles, err := config.EncryptionByPath(cfg)
	if err != nil {
		return "", false, err
	}
	var rules []managedRule
	for _, application := range apps {
		for _, rule := range application.Config {
			source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
			ruleInfo := managedRule{
				source: source,
			}
			for _, target := range rule.Targets {
				ruleInfo.targets = append(ruleInfo.targets, cfg.ResolveTargetPath(target))
			}
			rules = append(rules, ruleInfo)
		}
	}
	cleanInput := filepath.Clean(input)
	store, err := state.Open(cfg.StateDir())
	if err == nil {
		if record := store.Data.Files[cleanInput]; record != nil {
			_, configured := encryptedFiles[filepath.Clean(record.Source)]
			return record.Source, configured, nil
		}
	}
	for _, rule := range rules {
		if cleanInput == rule.source {
			_, configured := encryptedFiles[rule.source]
			return rule.source, configured, nil
		}
		if fsutilPathWithin(cleanInput, rule.source) {
			relative, _ := filepath.Rel(rule.source, cleanInput)
			source := filepath.Join(rule.source, relative)
			_, configured := encryptedFiles[source]
			return source, configured, nil
		}
	}
	for _, rule := range rules {
		for _, target := range rule.targets {
			if cleanInput == target {
				_, configured := encryptedFiles[rule.source]
				return rule.source, configured, nil
			}
			if fsutilPathWithin(cleanInput, target) {
				relative, _ := filepath.Rel(target, cleanInput)
				source := filepath.Join(rule.source, relative)
				_, configured := encryptedFiles[source]
				return source, configured, nil
			}
		}
	}
	return "", false, fmt.Errorf("%s is not managed yet; run `dotkit add` first", input)
}

type managedRule struct {
	source  string
	targets []string
}

func fsutilPathWithin(path, parent string) bool {
	relative, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (a *App) runEditor(path string) error {
	editor := os.Getenv("VISUAL")
	if strings.TrimSpace(editor) == "" {
		editor = os.Getenv("EDITOR")
	}
	if strings.TrimSpace(editor) == "" {
		editor = "vi"
	}
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		return fmt.Errorf("empty editor command")
	}
	argv := append(fields[1:], path)
	command := exec.Command(fields[0], argv...)
	command.Stdin = a.Stdin
	command.Stdout = a.Stdout
	command.Stderr = a.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("editor failed: %w", err)
	}
	return nil
}
