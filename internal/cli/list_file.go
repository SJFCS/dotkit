package cli

import (
	"fmt"
	"path/filepath"
	"sort"

	"dotkit/internal/config"
	"dotkit/internal/deploy"
)

type listFileOptions struct {
	hosts []string
	root  string
}

func (a *App) commandListFile(options listFileOptions) error {
	files, err := a.managedTargetFiles(options.root, options.hosts)
	if err != nil {
		return err
	}
	for _, file := range files {
		fmt.Fprintln(a.Stdout, file)
	}
	return nil
}

func (a *App) managedTargetFiles(root string, hosts []string) ([]string, error) {
	cfg, err := a.loadConfig(root)
	if err != nil {
		return nil, err
	}
	return a.managedTargetFilesForConfig(cfg, hosts)
}

func (a *App) managedTargetFilesForConfig(cfg *config.Config, hosts []string) ([]string, error) {
	selection, err := a.selectApplications(cfg, hosts...)
	if err != nil {
		return nil, err
	}
	platform := a.platform()
	managed := map[string]struct{}{}
	for _, app := range selection.Applications {
		for _, rule := range app.Config {
			files, err := deploy.TargetFiles(cfg, rule, platform)
			if err != nil {
				return nil, fmt.Errorf("application %s: %w", app.Name, err)
			}
			for _, file := range files {
				managed[filepath.Clean(file)] = struct{}{}
			}
		}
	}
	files := make([]string, 0, len(managed))
	for file := range managed {
		files = append(files, file)
	}
	sort.Strings(files)
	return files, nil
}
