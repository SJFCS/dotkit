package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dotkit/internal/fsutil"

	"gopkg.in/yaml.v3"
)

type EncryptionFile struct {
	Path         string
	Applications []string
}

func EffectiveRuleMode(cfg *Config, rule ConfigRule) string {
	if rule.Mode != "" {
		return rule.Mode
	}
	return cfg.DefaultMode()
}

func RuleExcludes(rule ConfigRule, relative string) bool {
	target := filepath.Clean(filepath.FromSlash(relative))
	for _, raw := range rule.Exclude {
		excluded := filepath.Clean(filepath.FromSlash(raw))
		if target == excluded || pathIsWithin(target, excluded) {
			return true
		}
	}
	return false
}

func RegisteredEncryptionFiles(cfg *Config) ([]EncryptionFile, error) {
	apps, err := LoadApplications(cfg)
	if err != nil {
		return nil, err
	}
	byPath := map[string]*EncryptionFile{}
	add := func(path, appName string) {
		path = filepath.Clean(path)
		entry := byPath[path]
		if entry == nil {
			entry = &EncryptionFile{Path: path}
			byPath[path] = entry
		}
		for _, existing := range entry.Applications {
			if existing == appName {
				return
			}
		}
		entry.Applications = append(entry.Applications, appName)
	}
	for _, app := range apps {
		for _, rule := range app.Config {
			if !rule.Encrypt {
				continue
			}
			mode := EffectiveRuleMode(cfg, rule)
			if mode != "copy" && mode != "template" {
				return nil, fmt.Errorf(
					"application %q encrypted source %s uses unsupported mode %q; use copy or template",
					app.Name,
					rule.Source,
					mode,
				)
			}
			source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
			info, err := os.Lstat(source)
			if err != nil {
				return nil, fmt.Errorf("inspect encrypted source %s: %w", source, err)
			}
			if info.Mode().IsRegular() {
				add(source, app.Name)
				continue
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("encrypted source %s must be a regular file or directory", source)
			}
			err = filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if path == source {
					return nil
				}
				relative, err := filepath.Rel(source, path)
				if err != nil {
					return err
				}
				if RuleExcludes(rule, relative) {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if entry.IsDir() {
					return nil
				}
				info, err := os.Lstat(path)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("encrypted source %s contains unsupported entry %s", source, path)
				}
				add(path, app.Name)
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	files := make([]EncryptionFile, 0, len(byPath))
	for _, entry := range byPath {
		sort.Strings(entry.Applications)
		files = append(files, *entry)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func EncryptionByPath(cfg *Config) (map[string]EncryptionFile, error) {
	files, err := RegisteredEncryptionFiles(cfg)
	if err != nil {
		return nil, err
	}
	result := make(map[string]EncryptionFile, len(files))
	for _, file := range files {
		result[filepath.Clean(file.Path)] = file
	}
	return result, nil
}

func EnsureEncryptionRule(cfg *Config, input string) ([]string, error) {
	absolute := filepath.Clean(input)
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Clean(filepath.Join(cfg.Root, filepath.FromSlash(input)))
	}
	rootRelative, err := filepath.Rel(cfg.Root, absolute)
	if err != nil {
		return nil, err
	}
	if rootRelative == "." || rootRelative == ".." || strings.HasPrefix(rootRelative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("encryption path %s is outside the repository", input)
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("encryption path %s must be a regular file", absolute)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		return nil, err
	}
	byFile := map[string]bool{}
	for _, app := range apps {
		for _, rule := range app.Config {
			source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
			if source == absolute || pathIsWithin(absolute, source) {
				byFile[app.File] = true
			}
		}
	}
	if len(byFile) == 0 {
		return nil, fmt.Errorf("encryption path %s does not belong to any application config source", absolute)
	}
	var changed []string
	var files []string
	for file := range byFile {
		files = append(files, file)
	}
	sort.Strings(files)
	for _, file := range files {
		before, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var document yaml.Node
		if err := yaml.Unmarshal(before, &document); err != nil {
			return nil, fmt.Errorf("parse %s: %w", file, err)
		}
		changedApps, err := ensureEncryptionInDocument(cfg, &document, absolute, filepath.ToSlash(rootRelative))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if len(changedApps) == 0 {
			continue
		}
		rendered, err := yaml.Marshal(&document)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(file)
		if err != nil {
			return nil, err
		}
		if err := fsutil.AtomicWriteFile(file, rendered, info.Mode().Perm()); err != nil {
			return nil, err
		}
		changed = append(changed, changedApps...)
	}
	sort.Strings(changed)
	return changed, nil
}

func ensureEncryptionInDocument(
	cfg *Config,
	document *yaml.Node,
	absolute, rootRelative string,
) ([]string, error) {
	if len(document.Content) == 0 {
		return nil, nil
	}
	root := document.Content[0]
	var applications []*yaml.Node
	switch root.Kind {
	case yaml.SequenceNode:
		applications = root.Content
	case yaml.MappingNode:
		applications = []*yaml.Node{root}
	default:
		return nil, nil
	}
	var changed []string
	for _, application := range applications {
		if application.Kind != yaml.MappingNode {
			continue
		}
		name := scalarValue(application, "name")
		configValue := mappingValue(application, "config")
		if configValue == nil {
			continue
		}
		if configValue.Kind == yaml.MappingNode {
			configValue = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{configValue}}
			setMappingValue(application, "config", configValue)
		} else if configValue.Kind == yaml.ScalarNode && configValue.Tag == "!!null" {
			configValue.Kind = yaml.SequenceNode
			configValue.Tag = ""
			configValue.Value = ""
		}
		if configValue.Kind != yaml.SequenceNode {
			continue
		}
		type candidate struct {
			rule   ConfigRule
			node   *yaml.Node
			source string
			rel    string
		}
		var exact []candidate
		var directories []candidate
		for _, node := range configValue.Content {
			if node.Kind != yaml.MappingNode {
				continue
			}
			var rule ConfigRule
			if err := node.Decode(&rule); err != nil {
				return nil, err
			}
			rule = normalizeRule(rule)
			source := filepath.Clean(cfg.ResolveSourcePath(rule.Source))
			if source == absolute {
				exact = append(exact, candidate{rule: rule, node: node, source: source})
				continue
			}
			if pathIsWithin(absolute, source) {
				info, err := os.Lstat(source)
				if err == nil && info.IsDir() {
					relative, err := filepath.Rel(source, absolute)
					if err != nil {
						return nil, err
					}
					directories = append(directories, candidate{
						rule:   rule,
						node:   node,
						source: source,
						rel:    filepath.ToSlash(relative),
					})
				}
			}
		}
		appChanged := false
		for _, match := range exact {
			if setRuleEncrypted(cfg, match.node, match.rule) {
				appChanged = true
			}
		}
		for _, match := range directories {
			if addRuleExclude(match.node, match.rule, match.rel) {
				appChanged = true
			}
		}
		if len(exact) == 0 {
			if len(directories) == 0 {
				continue
			}
			if len(directories) > 1 {
				return nil, fmt.Errorf(
					"application %q has %d directory rules covering %s; split the file rule manually",
					name,
					len(directories),
					rootRelative,
				)
			}
			parent := directories[0]
			childMode := EffectiveRuleMode(cfg, parent.rule)
			if childMode != "copy" && childMode != "template" {
				childMode = "copy"
			}
			targets := make(map[string]string, len(parent.rule.Targets))
			for platform, target := range parent.rule.Targets {
				targets[platform] = joinDeclaredTarget(target, parent.rel)
			}
			child := ConfigRule{
				Source:      rootRelative,
				Encrypt:     true,
				Permissions: parent.rule.Permissions,
				Mode:        childMode,
				Targets:     targets,
			}
			configValue.Content = append(configValue.Content, ruleNode(child))
			appChanged = true
		}
		if appChanged {
			changed = append(changed, name)
		}
	}
	return changed, nil
}

func setRuleEncrypted(cfg *Config, node *yaml.Node, rule ConfigRule) bool {
	changed := false
	if !rule.Encrypt {
		setMappingValue(node, "encrypt", scalarBoolNode(true))
		changed = true
	}
	mode := EffectiveRuleMode(cfg, rule)
	if mode != "copy" && mode != "template" {
		setMappingValue(node, "mode", scalarNode("copy"))
		changed = true
	}
	return changed
}

func addRuleExclude(node *yaml.Node, rule ConfigRule, relative string) bool {
	if RuleExcludes(rule, relative) {
		return false
	}
	value := mappingValue(node, "exclude")
	if value == nil {
		value = &yaml.Node{Kind: yaml.SequenceNode}
		appendMapping(node, "exclude", value)
	} else if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
		value.Kind = yaml.SequenceNode
		value.Tag = ""
		value.Value = ""
	}
	value.Content = append(value.Content, scalarNode(relative))
	return true
}

func scalarBoolNode(value bool) *yaml.Node {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!bool",
		Value: fmt.Sprintf("%t", value),
	}
}

func joinDeclaredTarget(parent, relative string) string {
	separator := "/"
	if strings.Contains(parent, `\`) && !strings.Contains(parent, "/") {
		separator = `\`
	}
	parent = strings.TrimRight(parent, `/\`)
	return parent + separator + filepath.ToSlash(relative)
}

func pathIsWithin(path, parent string) bool {
	relative, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
