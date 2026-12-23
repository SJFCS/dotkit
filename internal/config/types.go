package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("duration must be a scalar")
	}
	if node.Value == "" {
		d.Duration = 0
		return nil
	}
	value, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", node.Value, err)
	}
	d.Duration = value
	return nil
}

type Project struct {
	ApplicationsDir string `yaml:"applications_dir"`
	HostsDir        string `yaml:"hosts_dir"`
	HooksDir        string `yaml:"hooks_dir"`
	StateDir        string `yaml:"state_dir"`
}

type CommandMap map[string][]string

type PackageManager struct {
	Executable string     `yaml:"executable"`
	Commands   CommandMap `yaml:"commands"`
}

type PackageManagers struct {
	Strategy  string                    `yaml:"strategy"`
	Platforms map[string][]string       `yaml:"platforms"`
	Managers  map[string]PackageManager `yaml:"managers"`
}

type DeploySettings struct {
	BackupExisting  bool   `yaml:"backup_existing"`
	Overwrite       bool   `yaml:"overwrite"`
	BackupSuffix    string `yaml:"backup_suffix"`
	ContinueOnError bool   `yaml:"continue_on_error"`
}

func (s *DeploySettings) UnmarshalYAML(node *yaml.Node) error {
	if mappingValue(node, "default_mod") != nil {
		return fmt.Errorf("default_mod is no longer supported; remove it")
	}
	type plain DeploySettings
	return node.Decode((*plain)(s))
}

type HookDefaults struct {
	WorkingDir      string   `yaml:"working_dir"`
	Timeout         Duration `yaml:"timeout"`
	Interactive     bool     `yaml:"interactive"`
	ContinueOnError bool     `yaml:"continue_on_error"`
}

type HooksSettings struct {
	Defaults HookDefaults `yaml:"defaults"`
}

type RunTemplate []string

func (r *RunTemplate) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if strings.TrimSpace(node.Value) == "" {
			*r = nil
			return nil
		}
		*r = []string{node.Value}
		return nil
	case yaml.SequenceNode:
		values := make([]string, 0, len(node.Content))
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf("command entries must be strings")
			}
			values = append(values, item.Value)
		}
		*r = values
		return nil
	default:
		return fmt.Errorf("command must be a string or list")
	}
}

func (r RunTemplate) Expand(action, file string) ([]string, error) {
	if len(r) == 0 {
		return nil, fmt.Errorf("encryption.run is not configured")
	}
	argv := make([]string, 0, len(r))
	for _, part := range r {
		part = strings.ReplaceAll(part, "{action}", action)
		part = strings.ReplaceAll(part, "{file}", file)
		argv = append(argv, part)
	}
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, fmt.Errorf("encryption.run has no executable")
	}
	return argv, nil
}

type EncryptionSessionSettings struct {
	Env         string      `yaml:"env"`
	Interactive bool        `yaml:"interactive"`
	Command     RunTemplate `yaml:"command"`
	Timeout     Duration    `yaml:"timeout"`
}

type EncryptionSettings struct {
	MagicHeader string                     `yaml:"magic_header"`
	Run         RunTemplate                `yaml:"run"`
	Timeout     Duration                   `yaml:"timeout"`
	Session     *EncryptionSessionSettings `yaml:"session"`
}

func (e EncryptionSettings) Header() string {
	if strings.TrimSpace(e.MagicHeader) == "" {
		return "age-encryption.org/v1"
	}
	return strings.TrimSpace(e.MagicHeader)
}

func (e EncryptionSettings) SessionEnvName() string {
	if e.Session != nil {
		if name := strings.TrimSpace(e.Session.Env); name != "" {
			return name
		}
	}
	return "BW_SESSION"
}

func (e EncryptionSettings) SessionCommand() []string {
	if e.Session == nil {
		return nil
	}
	return append([]string(nil), e.Session.Command...)
}

func (e EncryptionSettings) SessionInteractive() bool {
	if e.Session == nil {
		return false
	}
	return e.Session.Interactive
}

func (e EncryptionSettings) SessionTimeout() time.Duration {
	if e.Session != nil && e.Session.Timeout.Duration > 0 {
		return e.Session.Timeout.Duration
	}
	return 2 * time.Minute
}

type Config struct {
	Root            string             `yaml:"-"`
	Project         Project            `yaml:"project"`
	PackageManagers PackageManagers    `yaml:"package_managers"`
	Config          DeploySettings     `yaml:"config"`
	Hooks           HooksSettings      `yaml:"hooks"`
	Encryption      EncryptionSettings `yaml:"encryption"`
}

func (c *Config) DotfileDir() string {
	return c.Root
}

func (c *Config) ApplicationsDir() string {
	return c.Project.ApplicationsDir
}

func (c *Config) HostsDir() string {
	return c.Project.HostsDir
}

func (c *Config) HooksDir() string {
	return c.Project.HooksDir
}

func (c *Config) StateDir() string {
	return c.Project.StateDir
}

func (c *Config) ResolveTargetPath(value string) string {
	return resolvePath(c.Root, value, c.Root)
}

func (c *Config) ResolveSourcePath(value string) string {
	return resolvePath(c.Root, value, c.Root)
}

func resolvePath(base, value, fallback string) string {
	if value == "" {
		return fallback
	}
	value = ExpandHome(value)
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	if base == "" {
		base = fallback
	}
	return filepath.Clean(filepath.Join(base, value))
}

func ExpandHome(value string) string {
	if value == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return value
	}
	if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, value[2:])
		}
	}
	return value
}

type PackageDecl struct {
	Manager   string
	Package   string
	Args      []string
	Installed []string
}

type PackageList []PackageDecl

func (p *PackageList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && strings.TrimSpace(node.Value) == "" {
		*p = nil
		return nil
	}
	if node.Kind != yaml.SequenceNode {
		return fmt.Errorf("packages must be a list")
	}
	var result []PackageDecl
	for _, item := range node.Content {
		switch item.Kind {
		case yaml.ScalarNode:
			manager, pkg, ok := strings.Cut(item.Value, ":")
			if !ok || strings.TrimSpace(manager) == "" || strings.TrimSpace(pkg) == "" {
				return fmt.Errorf("package scalar must use manager:package")
			}
			result = append(result, PackageDecl{
				Manager: strings.TrimSpace(manager),
				Package: strings.TrimSpace(pkg),
			})
		case yaml.MappingNode:
			result = append(result, decodePackageMapping(item)...)
		default:
			return fmt.Errorf("package entries must be mappings")
		}
	}
	*p = result
	return nil
}

func decodePackageMapping(node *yaml.Node) []PackageDecl {
	var args []string
	var installed []string
	type pair struct {
		manager string
		pkg     string
	}
	var pairs []pair
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "args":
			_ = value.Decode(&args)
		case "installed":
			_ = value.Decode(&installed)
		default:
			if value.Kind == yaml.ScalarNode {
				pairs = append(pairs, pair{manager: key, pkg: value.Value})
			}
		}
	}
	result := make([]PackageDecl, 0, len(pairs))
	for _, pair := range pairs {
		result = append(result, PackageDecl{
			Manager:   pair.manager,
			Package:   pair.pkg,
			Args:      append([]string(nil), args...),
			Installed: append([]string(nil), installed...),
		})
	}
	return result
}

type ConfigRule struct {
	Source      string            `yaml:"source"`
	Encrypt     bool              `yaml:"encrypt"`
	Exclude     []string          `yaml:"exclude"`
	Permissions string            `yaml:"permissions"`
	Targets     map[string]string `yaml:"targets"`
}

func (r *ConfigRule) UnmarshalYAML(node *yaml.Node) error {
	if mode := mappingValue(node, "mode"); mode != nil {
		switch mode.Value {
		case "symlink":
			return fmt.Errorf("symlink deployment is no longer supported; remove mode and deploy as a regular file")
		case "template":
			return fmt.Errorf("rename the template source to end in .tmpl and remove mode")
		default:
			return fmt.Errorf("remove mode; regular files deploy without a content-processing field")
		}
	}
	type plain ConfigRule
	return node.Decode((*plain)(r))
}

type ConfigRules []ConfigRule

func (r *ConfigRules) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if strings.TrimSpace(node.Value) == "" {
			*r = nil
			return nil
		}
	case yaml.SequenceNode:
		var rules []ConfigRule
		if err := node.Decode(&rules); err != nil {
			return err
		}
		*r = rules
		return nil
	case yaml.MappingNode:
		var rule ConfigRule
		if err := node.Decode(&rule); err != nil {
			return err
		}
		*r = []ConfigRule{rule}
		return nil
	}
	return fmt.Errorf("config must be a list of rules")
}

const templateSuffix = ".tmpl"

func IsTemplateFile(path string) bool {
	name := filepath.Base(path)
	return len(name) > len(templateSuffix) && strings.HasSuffix(name, templateSuffix)
}

func DeployedRelativePath(path string) string {
	if !IsTemplateFile(path) {
		return path
	}
	dir, name := filepath.Split(path)
	return filepath.Join(dir, strings.TrimSuffix(name, templateSuffix))
}

type Hook struct {
	Run             string            `yaml:"run"`
	Interactive     *bool             `yaml:"interactive"`
	Timeout         *Duration         `yaml:"timeout"`
	WorkingDir      string            `yaml:"working_dir"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError *bool             `yaml:"continue_on_error"`
}

type HookList []Hook

func (h *HookList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && strings.TrimSpace(node.Value) == "" {
		*h = nil
		return nil
	}
	if node.Kind == yaml.MappingNode {
		var hook Hook
		if err := node.Decode(&hook); err != nil {
			return err
		}
		*h = []Hook{hook}
		return nil
	}
	var hooks []Hook
	if err := node.Decode(&hooks); err != nil {
		return err
	}
	*h = hooks
	return nil
}

type Application struct {
	Name     string              `yaml:"name"`
	Metadata map[string]any      `yaml:"metadata"`
	Depends  []string            `yaml:"depends"`
	Packages PackageList         `yaml:"packages"`
	Config   ConfigRules         `yaml:"config"`
	Hooks    map[string]HookList `yaml:"hooks"`
	File     string              `yaml:"-"`
}

func (a *Application) UnmarshalYAML(node *yaml.Node) error {
	type application Application
	var decoded application
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	if mappingValue(node, "encryption") != nil {
		return fmt.Errorf(
			"application %q uses the removed application-level encryption list; set encrypt: true on the matching config rule instead",
			decoded.Name,
		)
	}
	*a = Application(decoded)
	return nil
}

type AppSelection struct {
	Selector map[string]any `yaml:"selector"`
	Include  []string       `yaml:"include"`
	Exclude  []string       `yaml:"exclude"`
}

type Host struct {
	Name         string         `yaml:"name"`
	When         map[string]any `yaml:"when"`
	Applications AppSelection   `yaml:"applications"`
	File         string         `yaml:"-"`
}
