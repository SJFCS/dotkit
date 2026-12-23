package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
)

type addOptions struct {
	name        string
	permissions string
	target      string
	root        string
	onConflict  string
	replace     bool
}

func (a *App) commandAdd(options addOptions, source string) error {
	if options.permissions != "" {
		if err := config.ValidatePermissions(options.permissions); err != nil {
			return err
		}
	}
	if options.onConflict != "" && options.onConflict != "overwrite" &&
		options.onConflict != "rename" && options.onConflict != "prompt" {
		return fmt.Errorf("invalid --on-conflict %q", options.onConflict)
	}
	cfg, err := a.loadConfig(options.root)
	if err != nil {
		return err
	}
	sourcePath, err := a.absolute(source)
	if err != nil {
		return err
	}
	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", sourcePath, err)
	}
	appName := options.name
	if appName == "" {
		appName = inferAppName(sourcePath, sourceInfo.IsDir())
	}
	if err := validateAppName(appName); err != nil {
		return err
	}
	targetPath := options.target
	if targetPath == "" {
		targetPath = sourcePath
		if !sourceInfo.IsDir() && config.IsTemplateFile(sourcePath) {
			targetPath = filepath.Join(
				filepath.Dir(sourcePath),
				config.DeployedRelativePath(filepath.Base(sourcePath)),
			)
		}
	} else {
		targetPath, err = a.absolute(targetPath)
		if err != nil {
			return err
		}
	}
	if fsutil.IsWithin(sourcePath, cfg.DotfileDir()) && options.target == "" {
		return fmt.Errorf("SOURCE is already inside the dotfile repository; pass --target for the deployed path")
	}
	if options.permissions == "" && sourceInfo.Mode().IsRegular() {
		options.permissions = fmt.Sprintf("%04o", sourceInfo.Mode().Perm())
	}

	repoSource, sourceRelative := localRepoSource(cfg, appName, sourcePath, sourceInfo.IsDir())
	conflictExists, err := fsutil.Exists(repoSource)
	if err != nil {
		return err
	}
	if conflictExists && filepath.Clean(sourcePath) != filepath.Clean(repoSource) {
		resolution, err := a.resolveAddConflict(options.onConflict, repoSource)
		if err != nil {
			return err
		}
		if resolution == "rename" {
			appName = availableAppName(cfg, appName)
			repoSource, sourceRelative = localRepoSource(cfg, appName, sourcePath, sourceInfo.IsDir())
		}
		if resolution == "overwrite" {
			if err := fsutil.Remove(repoSource); err != nil {
				return err
			}
		}
	}
	localHost, err := a.resolveLocalHost(cfg, "")
	if err != nil {
		return err
	}
	if filepath.Clean(sourcePath) != filepath.Clean(repoSource) {
		if err := os.MkdirAll(filepath.Dir(repoSource), 0o755); err != nil {
			return err
		}
		if err := fsutil.CopyEntry(sourcePath, repoSource, fsutil.CopyOptions{}); err != nil {
			return fmt.Errorf("copy %s into repository: %w", sourcePath, err)
		}
	}
	platform := a.platform()
	rule := config.ConfigRule{
		Source:      filepath.ToSlash(sourceRelative),
		Permissions: options.permissions,
		Targets: map[string]string{
			platform: targetForDeclaration(cfg, targetPath),
		},
	}
	appFile := filepath.Join(cfg.ApplicationsDir(), appName+".yaml")
	if err := os.MkdirAll(cfg.ApplicationsDir(), 0o755); err != nil {
		return err
	}
	if err := config.AddConfigRule(appFile, appName, rule, true); err != nil {
		return err
	}
	hostChanged, err := config.AddHostApplication(localHost.File, localHost.Name, appName)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "Registered app %s: %s\n", appName, appFile)
	fmt.Fprintf(a.Stdout, "  source: %s\n  target: %s\n", repoSource, targetPath)
	if !sourceInfo.IsDir() && config.IsTemplateFile(repoSource) {
		fmt.Fprintln(a.Stdout, "  template: .tmpl suffix")
	}
	if options.permissions != "" {
		fmt.Fprintf(a.Stdout, "  permissions: %s\n", options.permissions)
	}
	if hostChanged {
		fmt.Fprintf(a.Stdout, "Added to local host %s: %s\n", localHost.Name, localHost.File)
	}
	if !options.replace {
		return nil
	}
	ctx := a.context()
	return a.runLockedState(ctx, cfg, lockedStateOptions{
		recoverConfig: true,
		stdout:        a.Stdout,
		stderr:        a.Stderr,
	}, func(store *state.Store, crypt *crypto.Manager) error {
		engine := a.newDeployEngine(cfg, store, crypt, a.Stdout, a.Stderr)
		owner := fmt.Sprintf("add:%s:%s", appName, targetPath)
		ruleID := planner.RuleID(appName, 0, repoSource, targetPath)
		template := !sourceInfo.IsDir() && config.IsTemplateFile(repoSource)
		description := fmt.Sprintf("Deploy %s -> %s", repoSource, targetPath)
		operation := planner.Operation{
			ID:          planner.StableID(planner.Deploy, ruleID),
			Kind:        planner.Deploy,
			Description: description,
			Host:        owner,
			App:         appName,
			Source:      rule.Source,
			Target:      targetPath,
			Rule:        ruleID,
			Template:    template,
			Permissions: options.permissions,
		}
		return engine.DeployRule(ctx, operation)
	})
}

func (a *App) resolveAddConflict(strategy, repoSource string) (string, error) {
	if strategy == "" || strategy == "prompt" {
		answer, err := a.uiSelect(
			"Repository path already exists",
			repoSource,
			[]uiOption{
				{Label: "Overwrite existing file", Value: "overwrite"},
				{Label: "Use a new name and keep both", Value: "rename"},
				{Label: "Cancel", Value: "cancel"},
			},
			2,
		)
		if err != nil {
			return "", err
		}
		strategy = answer
	}
	switch strategy {
	case "overwrite", "o":
		return "overwrite", nil
	case "rename", "r":
		return "rename", nil
	case "cancel", "c", "":
		return "", fmt.Errorf("add cancelled")
	default:
		return "", fmt.Errorf("unknown conflict choice %q", strategy)
	}
}

func inferAppName(sourcePath string, isDir bool) string {
	clean := filepath.Clean(sourcePath)
	if _, app, ok := configAppLocation(clean); ok {
		return sanitizeAppName(app)
	}
	if isDir {
		return sanitizeAppName(filepath.Base(clean))
	}
	base := strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
	return sanitizeAppName(base)
}

func sanitizeAppName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, " ", "-")
	value = strings.ReplaceAll(value, `\`, "-")
	value = strings.ReplaceAll(value, "/", "-")
	return value
}

func validateAppName(value string) error {
	if value == "" || value == "." || value == ".." {
		return fmt.Errorf("invalid application name %q", value)
	}
	if strings.ContainsAny(value, `/\`) {
		return fmt.Errorf("application name %q cannot contain path separators", value)
	}
	return nil
}

func localRepoSource(cfg *config.Config, appName, sourcePath string, isDir bool) (string, string) {
	clean := filepath.Clean(sourcePath)
	relative := filepath.Base(clean)
	if root, _, ok := configAppLocation(clean); ok {
		if rel, err := filepath.Rel(root, clean); err == nil && rel != "." {
			relative = rel
		} else {
			relative = ""
		}
	} else if isDir && sanitizeAppName(filepath.Base(clean)) == appName {
		relative = ""
	}
	base := filepath.Join(".configs", appName)
	if relative != "" {
		base = filepath.Join(base, relative)
	}
	return filepath.Join(cfg.DotfileDir(), base), filepath.ToSlash(base)
}

func configAppLocation(sourcePath string) (string, string, bool) {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(sourcePath)), "/")
	for index := len(parts) - 2; index >= 0; index-- {
		if parts[index] == ".config" && index+1 < len(parts) {
			root := filepath.FromSlash(strings.Join(parts[:index+2], "/"))
			return root, parts[index+1], true
		}
	}
	return "", "", false
}

func availableAppName(cfg *config.Config, base string) string {
	for index := 2; ; index++ {
		candidate := fmt.Sprintf("%s-%d", base, index)
		repo := filepath.Join(cfg.DotfileDir(), ".configs", candidate)
		appFile := filepath.Join(cfg.ApplicationsDir(), candidate+".yaml")
		if _, err := os.Stat(repo); os.IsNotExist(err) {
			if _, appErr := os.Stat(appFile); os.IsNotExist(appErr) {
				return candidate
			}
		}
	}
}

func targetForDeclaration(cfg *config.Config, target string) string {
	home, err := os.UserHomeDir()
	if err == nil {
		if relative, relErr := filepath.Rel(home, target); relErr == nil &&
			relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(filepath.Join("~", relative))
		}
	}
	return filepath.ToSlash(target)
}
