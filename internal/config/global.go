package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

const defaultWorkdir = "~/.dotfile"

type Global struct {
	Workdir string `yaml:"workdir"`
	Host    string `yaml:"host"`
}

func GlobalConfigPath() (string, error) {
	var configDir string
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("resolve user config directory: %w", err)
		}
		configDir = dir
	} else {
		configDir = os.Getenv("XDG_CONFIG_HOME")
		if configDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("resolve user home directory: %w", err)
			}
			configDir = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(configDir, "dotkit", "config"), nil
}

func LoadGlobal() (*Global, error) {
	path, err := GlobalConfigPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			workdir, resolveErr := ResolveWorkdir(defaultWorkdir)
			if resolveErr != nil {
				return nil, resolveErr
			}
			return &Global{Workdir: workdir}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var global Global
	if err := yaml.Unmarshal(data, &global); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.TrimSpace(global.Workdir) == "" {
		global.Workdir = defaultWorkdir
	}
	global.Workdir, err = ResolveWorkdir(global.Workdir)
	if err != nil {
		return nil, err
	}
	global.Host = strings.TrimSpace(global.Host)
	return &global, nil
}

func WriteGlobal(workdir string) error {
	return SaveGlobal(Global{Workdir: workdir})
}

func SaveGlobal(global Global) error {
	resolved, err := ResolveWorkdir(global.Workdir)
	if err != nil {
		return err
	}
	global.Workdir = resolved
	global.Host = strings.TrimSpace(global.Host)
	data, err := yaml.Marshal(global)
	if err != nil {
		return fmt.Errorf("encode global config: %w", err)
	}
	path, err := GlobalConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create global config directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func SetGlobalHost(host string) error {
	global, err := LoadGlobal()
	if err != nil {
		return err
	}
	global.Host = host
	return SaveGlobal(*global)
}

func ResolveWorkdir(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = defaultWorkdir
	}
	value = ExpandHome(value)
	if filepath.IsAbs(value) {
		return filepath.Clean(value), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(home, value)), nil
}
