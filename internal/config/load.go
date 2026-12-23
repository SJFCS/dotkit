package config

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

func Load(root string) (*Config, error) {
	if root == "" {
		return nil, fmt.Errorf("dotfile repository root is required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	configFile := filepath.Join(root, ".dotkit", "config.yaml")
	data, err := os.ReadFile(configFile)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configFile, err)
	}
	var cfg Config
	if err := decodeYAML(data, &cfg, false); err != nil {
		return nil, fmt.Errorf("parse %s: %w", configFile, err)
	}
	cfg.Root = root
	applyConfigDefaults(&cfg)
	return &cfg, nil
}

func applyConfigDefaults(cfg *Config) {
	if cfg.Project.ApplicationsDir == "" {
		cfg.Project.ApplicationsDir = ".dotkit/applications"
	}
	cfg.Project.ApplicationsDir = resolvePath(cfg.Root, cfg.Project.ApplicationsDir, cfg.Root)
	if cfg.Project.HostsDir == "" {
		cfg.Project.HostsDir = ".dotkit/hosts"
	}
	cfg.Project.HostsDir = resolvePath(cfg.Root, cfg.Project.HostsDir, cfg.Root)
	if cfg.Project.HooksDir == "" {
		cfg.Project.HooksDir = ".dotkit/hooks"
	}
	cfg.Project.HooksDir = resolvePath(cfg.Root, cfg.Project.HooksDir, cfg.Root)
	if cfg.Project.StateDir == "" {
		cfg.Project.StateDir = ".dotkit/.state"
	}
	cfg.Project.StateDir = resolvePath(cfg.Root, cfg.Project.StateDir, cfg.Root)
	if cfg.Config.DefaultMode == "" {
		cfg.Config.DefaultMode = "symlink"
	}
	if cfg.PackageManagers.Strategy == "" {
		cfg.PackageManagers.Strategy = "priority"
	}
	if cfg.Hooks.Defaults.Timeout.Duration == 0 {
		cfg.Hooks.Defaults.Timeout.Duration = 60_000_000_000
	}
}

func LoadApplications(cfg *Config) ([]*Application, error) {
	entries, err := os.ReadDir(cfg.ApplicationsDir())
	if err != nil {
		return nil, fmt.Errorf("read applications directory: %w", err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".yaml" || ext == ".yml" {
			files = append(files, filepath.Join(cfg.ApplicationsDir(), entry.Name()))
		}
	}
	sort.Strings(files)
	var apps []*Application
	seen := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("read application file %s: %w", file, err)
		}
		if len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		var fileApps []*Application
		if err := decodeYAML(data, &fileApps, false); err != nil {
			return nil, fmt.Errorf("parse application file %s: %w", file, err)
		}
		for _, app := range fileApps {
			if app == nil {
				continue
			}
			app.File = file
			if err := ValidateApplication(app); err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
			for index, rule := range app.Config {
				if rule.Encrypt {
					mode := EffectiveRuleMode(cfg, rule)
					if mode != "copy" && mode != "template" {
						return nil, fmt.Errorf(
							"%s: application %q config rule %d enables encryption with unsupported mode %q; use copy or template",
							file,
							app.Name,
							index+1,
							mode,
						)
					}
				}
			}
			if previous, exists := seen[app.Name]; exists {
				return nil, fmt.Errorf("duplicate application %q in %s and %s", app.Name, previous, file)
			}
			seen[app.Name] = file
			apps = append(apps, app)
		}
	}
	return apps, nil
}

func ValidateApplication(app *Application) error {
	if strings.TrimSpace(app.Name) == "" {
		return fmt.Errorf("application name is required")
	}
	for phase := range app.Hooks {
		switch phase {
		case "pre_install", "post_install", "pre_uninstall", "post_uninstall":
		default:
			return fmt.Errorf(
				"application %q uses unsupported hook phase %q; supported phases are pre_install, post_install, pre_uninstall and post_uninstall",
				app.Name,
				phase,
			)
		}
	}
	for index, rule := range app.Config {
		if strings.TrimSpace(rule.Source) == "" {
			return fmt.Errorf("application %q config rule %d has no source", app.Name, index+1)
		}
		if rule.Permissions != "" {
			if err := ValidatePermissions(rule.Permissions); err != nil {
				return fmt.Errorf("application %q config rule %d: %w", app.Name, index+1, err)
			}
		}
		for _, excluded := range rule.Exclude {
			clean := filepath.Clean(filepath.FromSlash(strings.TrimSpace(excluded)))
			if strings.TrimSpace(excluded) == "" || filepath.IsAbs(clean) ||
				clean == "." || clean == ".." ||
				strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				return fmt.Errorf(
					"application %q config rule %d has invalid exclude %q",
					app.Name,
					index+1,
					excluded,
				)
			}
		}
		if rule.Encrypt && rule.Mode == "symlink" {
			return fmt.Errorf(
				"application %q config rule %d enables encryption with unsupported mode %q; use copy or template",
				app.Name,
				index+1,
				rule.Mode,
			)
		}
		for _, mode := range []string{rule.Mode, "copy", "symlink", "template"} {
			if mode == "" {
				continue
			}
			if mode != "copy" && mode != "symlink" && mode != "template" {
				return fmt.Errorf("application %q config rule %d has invalid mode %q", app.Name, index+1, rule.Mode)
			}
			break
		}
	}
	return nil
}

func ValidatePermissions(value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 4 || value[0] == '8' || value[0] == '9' {
		return fmt.Errorf("permissions %q must be an octal mode such as 0644 or 0755", value)
	}
	var parsed uint64
	for _, ch := range value {
		if ch < '0' || ch > '7' {
			return fmt.Errorf("permissions %q must be an octal mode such as 0644 or 0755", value)
		}
		parsed = parsed*8 + uint64(ch-'0')
	}
	if parsed > 0o777 {
		return fmt.Errorf("permissions %q is out of range", value)
	}
	return nil
}

func ParsePermissions(value string) (*os.FileMode, error) {
	if value == "" {
		return nil, nil
	}
	if err := ValidatePermissions(value); err != nil {
		return nil, err
	}
	var parsed uint64
	for _, ch := range value {
		parsed = parsed*8 + uint64(ch-'0')
	}
	mode := os.FileMode(parsed)
	return &mode, nil
}

func LoadHostFile(path string) ([]*Host, error) {
	absolute, err := filepath.Abs(ExpandHome(path))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(absolute)
	if err != nil {
		return nil, fmt.Errorf("read host file %s: %w", absolute, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var hosts []*Host
	if err := decodeYAML(data, &hosts, true); err != nil {
		return nil, fmt.Errorf("parse host file %s: %w", absolute, err)
	}
	for _, host := range hosts {
		host.File = absolute
	}
	return hosts, nil
}

func LoadHosts(cfg *Config) ([]*Host, error) {
	entries, err := os.ReadDir(cfg.HostsDir())
	if err != nil {
		return nil, fmt.Errorf("read hosts directory: %w", err)
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".yaml" || ext == ".yml" {
			files = append(files, filepath.Join(cfg.HostsDir(), entry.Name()))
		}
	}
	sort.Strings(files)
	var hosts []*Host
	for _, file := range files {
		loaded, err := LoadHostFile(file)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, loaded...)
	}
	return hosts, nil
}

func decodeYAML(data []byte, target any, allowNegatedPatterns bool) error {
	if allowNegatedPatterns {
		data = quoteNegatedPatterns(data)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(target); err != nil {
		if err == io.EOF {
			return nil
		}
		return err
	}
	return nil
}

var negatedPattern = regexp.MustCompile(`(^|[\s\[,])(![A-Za-z0-9_.*?\[\]-]+)`)

func quoteNegatedPatterns(data []byte) []byte {
	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		content := line
		comment := []byte(nil)
		if index := commentStart(line); index >= 0 {
			content = line[:index]
			comment = line[index:]
		}
		content = negatedPattern.ReplaceAll(content, []byte(`$1"$2"`))
		lines[i] = append(content, comment...)
	}
	return bytes.Join(lines, []byte("\n"))
}

func commentStart(line []byte) int {
	var quote byte
	for i, ch := range line {
		switch ch {
		case '\'', '"':
			if quote == 0 {
				quote = ch
			} else if quote == ch {
				quote = 0
			}
		case '#':
			if quote == 0 && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				return i
			}
		}
	}
	return -1
}

func PlatformTarget(rule ConfigRule, platform string) (string, bool) {
	value, ok := rule.Targets[platform]
	if !ok || strings.TrimSpace(value) == "" {
		return "", false
	}
	return os.ExpandEnv(ExpandHome(value)), true
}
