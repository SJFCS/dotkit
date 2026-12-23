package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dotkit/internal/config"
)

type vimWrapperOptions struct {
	hosts []string
	root  string
	all   bool
}

func (a *App) commandVimWrapper(options vimWrapperOptions) error {
	cfg, err := a.loadConfig(options.root)
	if err != nil {
		return err
	}
	hostFiles, err := a.vimWrapperHostFiles(cfg, options)
	if err != nil {
		return err
	}
	var hostList strings.Builder
	hostList.WriteString("dotkit_host_files=(\n")
	for _, file := range hostFiles {
		fmt.Fprintf(&hostList, "  %s\n", shellQuoteWord(file))
	}
	hostList.WriteString(")")
	fmt.Fprintf(
		a.Stdout,
		vimWrapperTemplate,
		shellQuoteWord(cfg.DotfileDir()),
		hostList.String(),
	)
	return nil
}

func (a *App) vimWrapperHostFiles(
	cfg *config.Config,
	options vimWrapperOptions,
) ([]string, error) {
	if len(options.hosts) > 0 {
		seen := map[string]bool{}
		files := make([]string, 0, len(options.hosts))
		for _, host := range options.hosts {
			if host == "" {
				continue
			}
			path, err := a.absolute(host)
			if err != nil {
				return nil, err
			}
			if seen[path] {
				continue
			}
			seen[path] = true
			files = append(files, path)
		}
		if len(files) == 0 {
			return nil, errors.New("at least one -f host declaration file is required")
		}
		return files, nil
	}
	hostFiles, err := config.HostFiles(cfg)
	if err != nil {
		return nil, err
	}
	if len(hostFiles) == 0 {
		return nil, fmt.Errorf("no host declaration files found in %s", cfg.HostsDir())
	}
	if options.all {
		return hostFiles, nil
	}
	selectionOptions := make([]uiOption, 0, len(hostFiles))
	for _, file := range hostFiles {
		selectionOptions = append(selectionOptions, uiOption{
			Label: compactHostFileLabel(cfg, file),
			Value: file,
		})
	}
	selected, err := a.uiMultiSelect(
		"Select host files for the Vim wrapper",
		"Space toggles, / filters, Enter confirms",
		selectionOptions,
		hostFiles,
	)
	if err != nil {
		if errors.Is(err, errNotInteractive) {
			return nil, errors.New("not an interactive terminal; pass -f HOST.yaml or --all")
		}
		return nil, err
	}
	if len(selected) == 0 {
		return nil, errors.New("select at least one host declaration file")
	}
	return selected, nil
}

func shellQuoteWord(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func compactManagedPath(value string) string {
	clean := filepath.Clean(value)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return clean
	}
	relative, err := filepath.Rel(filepath.Clean(home), clean)
	if err != nil || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return clean
	}
	return filepath.Join("~", relative)
}

func compactHostFileLabel(cfg *config.Config, value string) string {
	relative, err := filepath.Rel(cfg.DotfileDir(), filepath.Clean(value))
	if err == nil && relative != "." && relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return relative
	}
	return compactManagedPath(value)
}

const vimWrapperTemplate = `# dotkit Vim wrapper for Zsh
# Regenerate after changing the selected host files.
dotkit_root=%s
%s

vim() {
  local target index list host
  local -a managed args

  if (( $# == 1 )) && [[ "$1" != -* && "$1" != +* ]]; then
    if (( ${#dotkit_host_files} == 0 )); then
      command vim "$@"
      return
    fi
    args=(--root "$dotkit_root")
    for host in "${dotkit_host_files[@]}"; do
      args+=(-f "$host")
    done
    if ! list="$(dotkit list-file "${args[@]}")"; then
      return 1
    fi
    managed=("${(@f)list}")
    for target in "$1" "$PWD/$1" "${1:a}" "${1:A}"; do
      index=${managed[(Ie)$target]}
      if (( index )); then
        dotkit edit "${managed[$index]}"
        return $?
      fi
    done
  fi

  command vim "$@"
}
`
