package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/state"
)

type encryptionOptions struct {
	root   string
	dryRun bool
}

type encryptionTarget struct {
	Path      string
	Encrypted bool
}

func (a *App) commandEncryptDecrypt(action string, options encryptionOptions, inputs []string) error {
	cfg, err := a.loadConfig(options.root)
	if err != nil {
		return err
	}
	registered, err := config.EncryptionByPath(cfg)
	if err != nil {
		return err
	}
	targets, err := a.encryptionTargets(cfg, registered, inputs)
	if err != nil {
		return err
	}
	if len(inputs) > 0 && action == "decrypt" {
		for _, target := range targets {
			if _, configured := registered[target.Path]; !configured {
				return fmt.Errorf("%s is not configured for encryption", target.Path)
			}
		}
	}
	var selected []encryptionTarget
	for _, target := range targets {
		if action == "encrypt" && (len(inputs) > 0 || !target.Encrypted) {
			selected = append(selected, target)
		}
		if action == "decrypt" && target.Encrypted {
			selected = append(selected, target)
		}
	}
	if len(selected) == 0 {
		if action == "encrypt" {
			fmt.Fprintln(a.Stdout, "No plaintext files need encryption; encrypted files are skipped.")
		} else {
			fmt.Fprintln(a.Stdout, "No encrypted files need decryption; plaintext files are skipped.")
		}
		return nil
	}
	for _, target := range selected {
		if action == "encrypt" && target.Encrypted {
			fmt.Fprintf(a.Stdout, "Already encrypted; skipping: %s\n", target.Path)
		} else {
			fmt.Fprintf(a.Stdout, "%s %s\n", encryptionVerb(action), target.Path)
		}
	}
	if options.dryRun {
		return nil
	}
	ctx := a.context()
	sessionEnv, _, err := a.acquireEncryptionSession(ctx, cfg, nil, -1)
	if err != nil {
		return err
	}
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		recoverConfig: true,
		stdout:        a.Stdout,
		stderr:        a.Stderr,
		sessionEnv:    sessionEnv,
	}, func(_ *state.Store, crypt *crypto.Manager) error {
		for _, target := range selected {
			if err := ctx.Err(); err != nil {
				return err
			}
			if action == "encrypt" {
				if len(inputs) > 0 {
					if target.Encrypted {
						if _, err := config.EnsureEncryptionRule(cfg, target.Path); err != nil {
							return err
						}
						continue
					}
					if err := crypt.EncryptWithBeforeReplace(ctx, target.Path, target.Path, func() error {
						_, err := config.EnsureEncryptionRule(cfg, target.Path)
						return err
					}); err != nil {
						return err
					}
				} else if err := crypt.Encrypt(ctx, target.Path, target.Path); err != nil {
					return err
				}
			} else {
				if err := crypt.Decrypt(ctx, target.Path, target.Path); err != nil {
					return err
				}
			}
			fmt.Fprintf(a.Stdout, "→ %s\n", target.Path)
		}
		return nil
	})
}

func (a *App) encryptionTargets(
	cfg *config.Config,
	registered map[string]config.EncryptionFile,
	inputs []string,
) ([]encryptionTarget, error) {
	var paths []string
	if len(inputs) == 0 {
		for path := range registered {
			paths = append(paths, path)
		}
		sort.Strings(paths)
	} else {
		seen := map[string]bool{}
		for _, input := range inputs {
			absolute, err := a.absolute(input)
			if err != nil {
				return nil, err
			}
			absolute = filepath.Clean(absolute)
			relative, err := filepath.Rel(cfg.Root, absolute)
			if err != nil {
				return nil, err
			}
			if relative == "." || relative == ".." || filepath.IsAbs(relative) ||
				len(relative) > 2 && relative[:3] == ".."+string(filepath.Separator) {
				return nil, fmt.Errorf("encryption path %s is outside the repository", absolute)
			}
			if seen[absolute] {
				continue
			}
			seen[absolute] = true
			paths = append(paths, absolute)
		}
	}
	targets := make([]encryptionTarget, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("inspect encryption file %s: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("encryption file %s must be a regular file", path)
		}
		encrypted, err := crypto.IsEncrypted(path, cfg.Encryption.Header())
		if err != nil {
			return nil, err
		}
		targets = append(targets, encryptionTarget{Path: path, Encrypted: encrypted})
	}
	return targets, nil
}

func encryptionVerb(action string) string {
	if action == "decrypt" {
		return "Decrypt"
	}
	return "Encrypt"
}
