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
