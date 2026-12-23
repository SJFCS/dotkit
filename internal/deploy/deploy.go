package deploy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/template"
	"time"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
)

type Engine struct {
	Config *config.Config
	State  *state.Store
	Crypto *crypto.Manager
	Facts  map[string]string
	Stdout io.Writer
	Stderr io.Writer
}

type templateData struct {
	AppName  string
	Metadata map[string]any
	Host     map[string]string
}

func (e *Engine) DeployRule(ctx context.Context, operation planner.Operation) error {
	source := e.Config.ResolveSourcePath(operation.Source)
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("config source %s: %w", source, err)
	}
	mode := operation.Mode
	if mode == "" {
		mode = e.Config.DefaultMode()
	}
	fileMode, err := config.ParsePermissions(operation.Permissions)
	if err != nil {
		return err
	}
	target := e.Config.ResolveTargetPath(operation.Target)
	if sourceInfo.IsDir() {
		return e.deployDirectory(ctx, operation, source, target, mode, fileMode)
	}
	return e.deployFile(ctx, operation, source, target, "", mode, fileMode)
}

func (e *Engine) deployDirectory(
	ctx context.Context,
	operation planner.Operation,
	sourceRoot, targetRoot, mode string,
	fileMode *os.FileMode,
) error {
	rootInfo, err := os.Lstat(sourceRoot)
	if err != nil {
		return err
	}
	if exists, err := fsutil.Exists(targetRoot); err != nil {
		return err
	} else if exists {
		info, statErr := os.Lstat(targetRoot)
		if statErr != nil {
			return statErr
		}
		if !info.IsDir() {
			backup, err := e.prepareReplacement(targetRoot, "")
			if err != nil {
				return err
			}
			e.reportBackup(targetRoot, backup)
			if err := fsutil.Remove(targetRoot); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(targetRoot, rootInfo.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Chmod(targetRoot, rootInfo.Mode().Perm()); err != nil {
		return err
	}
	return filepath.WalkDir(sourceRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == sourceRoot {
			return nil
		}
		relative, err := filepath.Rel(sourceRoot, path)
		if err != nil {
			return err
		}
		if config.RuleExcludes(config.ConfigRule{Exclude: operation.Excludes}, relative) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			destination := filepath.Join(targetRoot, relative)
			if err := os.MkdirAll(destination, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chmod(destination, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported source entry %s", path)
		}
		destination := filepath.Join(targetRoot, relative)
		return e.deployFile(ctx, operation, path, destination, relative, mode, fileMode)
	})
}

func (e *Engine) deployFile(
	ctx context.Context,
	operation planner.Operation,
	source, target, relative, mode string,
	fileMode *os.FileMode,
) error {
	encrypted := false
	if operation.EncryptionConfigured(source) {
		var err error
		encrypted, err = crypto.IsEncrypted(source, e.Config.Encryption.Header())
		if err != nil {
			return err
		}
	}
	return e.deployEntry(ctx, operation, source, target, relative, mode, fileMode, encrypted)
}

func (e *Engine) deployEntry(
	ctx context.Context,
	operation planner.Operation,
	source, target, relative, mode string,
	fileMode *os.FileMode,
	encrypted bool,
) error {
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return err
	}
	desiredMode := sourceInfo.Mode().Perm()
	if fileMode != nil && mode != "symlink" {
		desiredMode = *fileMode
	}
	existingRecord := e.State.Data.Files[target]
	if existingRecord != nil && existingRecord.Source != source {
		return fmt.Errorf("target %s is already owned by %s; refusing shared target", target, existingRecord.Source)
	}
	beforeExists, err := fsutil.Exists(target)
	if err != nil {
		return err
	}
	beforeDigest := ""
	if beforeExists {
		beforeDigest, err = fsutil.Digest(target)
		if err != nil {
			return err
		}
	}
	backup, err := e.prepareReplacement(target, beforeDigest)
	if err != nil {
		return err
	}
	e.reportBackup(target, backup)
	var temporary string
	cleanupTemporary := func() {
		if temporary != "" {
			_ = fsutil.Remove(temporary)
		}
	}
	defer cleanupTemporary()

	switch mode {
	case "copy":
		prepared := source
		if encrypted {
			temporary = e.tempPath()
			if err := e.Crypto.Decrypt(ctx, source, temporary); err != nil {
				return fmt.Errorf("decrypt %s: %w", source, err)
			}
			prepared = temporary
		}
		if err := fsutil.AtomicCopyFile(prepared, target, desiredMode); err != nil {
			return err
		}
	case "template":
		prepared := source
		if encrypted {
			temporary = e.tempPath()
			if err := e.Crypto.Decrypt(ctx, source, temporary); err != nil {
				return fmt.Errorf("decrypt %s: %w", source, err)
			}
			prepared = temporary
		}
		content, err := os.ReadFile(prepared)
		if err != nil {
			return err
		}
		rendered, err := e.render(operation.App, content)
		if err != nil {
			return fmt.Errorf("render template %s: %w", source, err)
		}
		if err := fsutil.AtomicWriteFile(target, rendered, desiredMode); err != nil {
			return err
		}
	case "symlink":
		if encrypted {
			return fmt.Errorf("encrypted source %s does not support symlink mode; use copy or template", source)
		}
		linkTarget := source
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		temp, err := os.CreateTemp(filepath.Dir(target), ".dotkit-link-*")
		if err != nil {
			return err
		}
		tempName := temp.Name()
		_ = temp.Close()
		_ = os.Remove(tempName)
		if err := os.Symlink(linkTarget, tempName); err != nil {
			return err
		}
		if err := fsutil.ReplacePath(tempName, target); err != nil {
			_ = os.Remove(tempName)
			return err
		}
	default:
		return fmt.Errorf("invalid deploy mode %q", mode)
	}
	digest, err := fsutil.Digest(target)
	if err != nil {
		return err
	}
	sourceDigest, err := fsutil.Digest(source)
	if err != nil {
		return err
	}
	record := &state.FileRecord{
		Source:       source,
		App:          operation.App,
		Rule:         operation.Rule,
		Mode:         mode,
		Permissions:  operation.Permissions,
		Encrypt:      encrypted,
		SourceDigest: sourceDigest,
		Digest:       digest,
		Backup:       backup,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
	}
	if existingRecord != nil {
		record.Backup = existingRecord.Backup
		record.Owners = append(record.Owners, existingRecord.Owners...)
	}
	if backup != "" {
		record.Backup = backup
	}
	record.Owners = state.AddOwner(record.Owners, operation.Host)
	e.State.Data.Files[target] = record
	return e.State.Save()
}

func (e *Engine) prepareReplacement(target, currentDigest string) (string, error) {
	exists, err := fsutil.Exists(target)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	record := e.State.Data.Files[target]
	if record != nil && currentDigest != "" && record.Digest == currentDigest {
		return "", nil
	}
	if !e.Config.Config.Overwrite {
		return "", fmt.Errorf("target %s exists and overwrite is disabled", target)
	}
	if !e.Config.Config.BackupExisting {
		return "", nil
	}
	suffix := e.Config.Config.BackupSuffix
	if suffix == "" {
		suffix = ".dotkit.bak"
	}
	backupPath := e.State.BackupPath(target, suffix)
	if err := fsutil.Backup(target, backupPath); err != nil {
		return "", fmt.Errorf("backup %s: %w", target, err)
	}
	return backupPath, nil
}

func (e *Engine) reportBackup(target, backup string) {
	if e.Stdout == nil || backup == "" {
		return
	}
	fmt.Fprintf(e.Stdout, "  Backed up %s -> %s\n", target, backup)
}

func (e *Engine) tempPath() string {
	dir := filepath.Join(e.State.Dir, "tmp")
	_ = os.MkdirAll(dir, 0o700)
	name := fmt.Sprintf("plain-%d-%d", os.Getpid(), time.Now().UnixNano())
	return filepath.Join(dir, name)
}

func (e *Engine) render(appName string, content []byte) ([]byte, error) {
	return renderTemplate(appName, content, applicationMetadata(e.Config, appName), e.Facts)
}

func renderTemplate(appName string, content []byte, metadata map[string]any, facts map[string]string) ([]byte, error) {
	functions := template.FuncMap{
		"env":        os.Getenv,
		"expandHome": config.ExpandHome,
		"default": func(fallback, value any) any {
			if value == nil {
				return fallback
			}
			if text, ok := value.(string); ok && text == "" {
				return fallback
			}
			return value
		},
	}
	parsed, err := template.New(filepath.Base(appName)).Funcs(functions).Option("missingkey=error").Parse(string(content))
	if err != nil {
		return nil, err
	}
	var rendered bytes.Buffer
	data := templateData{
		AppName:  appName,
		Metadata: metadata,
		Host:     facts,
	}
	if err := parsed.Execute(&rendered, data); err != nil {
		return nil, err
	}
	return rendered.Bytes(), nil
}

func applicationMetadata(cfg *config.Config, name string) map[string]any {
	apps, err := config.LoadApplications(cfg)
	if err != nil {
		return map[string]any{}
	}
	for _, app := range apps {
		if app.Name == name {
			if app.Metadata == nil {
				return map[string]any{}
			}
			return app.Metadata
		}
	}
	return map[string]any{}
}
