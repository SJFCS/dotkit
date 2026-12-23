package deploy

import (
	"fmt"
	"os"
	"path/filepath"

	"dotkit/internal/config"
)

type directoryEntry struct {
	source         string
	targetRelative string
	info           os.FileInfo
	directory      bool
}

func TargetFiles(cfg *config.Config, rule config.ConfigRule, platform string) ([]string, error) {
	target, ok := config.PlatformTarget(rule, platform)
	if !ok {
		return nil, nil
	}
	source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
	target = filepath.Clean(cfg.ResolveTargetPath(target))
	info, err := os.Lstat(source)
	if err != nil {
		return nil, fmt.Errorf("config source %s: %w", source, err)
	}
	if !info.IsDir() {
		return []string{target}, nil
	}
	entries, err := planDirectoryEntries(source, rule.Exclude)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.directory {
			continue
		}
		files = append(files, filepath.Join(target, entry.targetRelative))
	}
	return files, nil
}

func planDirectoryEntries(sourceRoot string, excludes []string) ([]directoryEntry, error) {
	var entries []directoryEntry
	outputs := map[string]string{}
	err := filepath.WalkDir(sourceRoot, func(path string, _ os.DirEntry, walkErr error) error {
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
		if config.RuleExcludes(config.ConfigRule{Exclude: excludes}, relative) {
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported source entry %s", path)
		}
		targetRelative := filepath.Clean(relative)
		if !info.IsDir() {
			targetRelative = filepath.Clean(config.DeployedRelativePath(relative))
		}
		if previous, exists := outputs[targetRelative]; exists {
			return fmt.Errorf(
				"source entries %s and %s both deploy to %s",
				previous,
				path,
				targetRelative,
			)
		}
		outputs[targetRelative] = path
		entries = append(entries, directoryEntry{
			source:         path,
			targetRelative: targetRelative,
			info:           info,
			directory:      info.IsDir(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}
