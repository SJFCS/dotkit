package config

import (
	"bytes"
	"fmt"
	"os"
	"sort"
	"strings"

	"dotkit/internal/fsutil"

	"gopkg.in/yaml.v3"
)

func AddConfigRule(file, appName string, rule ConfigRule, create bool) error {
	var document yaml.Node
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		document.Kind = yaml.DocumentNode
		document.Content = []*yaml.Node{{Kind: yaml.SequenceNode}}
	} else {
		if err := yaml.Unmarshal(data, &document); err != nil {
			return fmt.Errorf("parse %s: %w", file, err)
		}
	}
	if len(document.Content) == 0 {
		document.Content = []*yaml.Node{{Kind: yaml.SequenceNode}}
	}
	root := document.Content[0]
	if root.Kind == yaml.MappingNode {
		root = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{root}}
		document.Content[0] = root
	}
	if root.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s must contain an application list", file)
	}
	var appNode *yaml.Node
	for _, candidate := range root.Content {
		if candidate.Kind != yaml.MappingNode {
			continue
		}
		if scalarValue(candidate, "name") == appName {
			appNode = candidate
			break
		}
	}
	if appNode == nil {
		if !create {
			return fmt.Errorf("application %q was not found in %s", appName, file)
		}
		appNode = &yaml.Node{Kind: yaml.MappingNode}
		appendMapping(appNode, "name", scalarNode(appName))
		root.Content = append(root.Content, appNode)
	}
	configValue := mappingValue(appNode, "config")
	if configValue == nil {
		configValue = &yaml.Node{Kind: yaml.SequenceNode}
		appendMapping(appNode, "config", configValue)
	} else if configValue.Kind == yaml.MappingNode {
		configValue = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{configValue}}
		setMappingValue(appNode, "config", configValue)
	} else if configValue.Kind == yaml.ScalarNode && configValue.Tag == "!!null" {
		configValue.Kind = yaml.SequenceNode
		configValue.Tag = ""
		configValue.Value = ""
	}
	if configValue.Kind != yaml.SequenceNode {
		return fmt.Errorf("application %q config must be a list or mapping", appName)
	}
	configValue.Content = append(configValue.Content, ruleNode(rule))
	rendered, err := yaml.Marshal(&document)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(file); statErr == nil {
		mode = info.Mode().Perm()
	}
	return fsutil.AtomicWriteFile(file, rendered, mode)
}

func AddHostApplication(file, hostName, appName string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return false, fmt.Errorf("parse %s: %w", file, err)
	}
	if len(document.Content) == 0 {
		return false, fmt.Errorf("%s does not contain a host declaration", file)
	}
	root := document.Content[0]
	var hosts []*yaml.Node
	switch root.Kind {
	case yaml.SequenceNode:
		hosts = root.Content
	case yaml.MappingNode:
		hosts = []*yaml.Node{root}
	default:
		return false, fmt.Errorf("%s must contain a host declaration or list", file)
	}
	var hostNode *yaml.Node
	for _, candidate := range hosts {
		if candidate.Kind == yaml.MappingNode && scalarValue(candidate, "name") == hostName {
			if hostNode != nil {
				return false, fmt.Errorf("host %q is declared more than once in %s", hostName, file)
			}
			hostNode = candidate
		}
	}
	if hostNode == nil {
		return false, fmt.Errorf("host %q was not found in %s", hostName, file)
	}
	applications := mappingValue(hostNode, "applications")
	if applications == nil {
		applications = &yaml.Node{Kind: yaml.MappingNode}
		appendMapping(hostNode, "applications", applications)
	} else if applications.Kind == yaml.ScalarNode && applications.Tag == "!!null" {
		applications.Kind = yaml.MappingNode
		applications.Tag = ""
		applications.Value = ""
	}
	if applications.Kind != yaml.MappingNode {
		return false, fmt.Errorf("host %q applications must be a mapping", hostName)
	}
	include := mappingValue(applications, "include")
	if include == nil {
		include = &yaml.Node{Kind: yaml.SequenceNode}
		appendMapping(applications, "include", include)
	} else {
		switch include.Kind {
		case yaml.SequenceNode:
		case yaml.ScalarNode:
			values := []*yaml.Node{}
			if include.Tag != "!!null" && strings.TrimSpace(include.Value) != "" {
				values = append(values, scalarNode(include.Value))
			}
			include.Kind = yaml.SequenceNode
			include.Tag = ""
			include.Value = ""
			include.Content = values
		default:
			return false, fmt.Errorf("host %q applications.include must be a list", hostName)
		}
	}
	for _, item := range include.Content {
		if item.Kind == yaml.ScalarNode && item.Value == appName {
			return false, nil
		}
	}
	include.Content = append(include.Content, scalarNode(appName))
	rendered, err := yaml.Marshal(&document)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return false, err
	}
	if err := fsutil.AtomicWriteFile(file, rendered, info.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

func ruleNode(rule ConfigRule) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode}
	appendMapping(node, "source", scalarNode(rule.Source))
	if rule.Encrypt {
		appendMapping(node, "encrypt", scalarBoolNode(true))
	}
	if len(rule.Exclude) > 0 {
		exclude := &yaml.Node{Kind: yaml.SequenceNode}
		for _, path := range rule.Exclude {
			exclude.Content = append(exclude.Content, scalarNode(path))
		}
		appendMapping(node, "exclude", exclude)
	}
	if rule.Permissions != "" {
		permissions := scalarNode(rule.Permissions)
		permissions.Style = yaml.DoubleQuotedStyle
		appendMapping(node, "permissions", permissions)
	}
	appendMapping(node, "mode", scalarNode(rule.Mode))
	targets := &yaml.Node{Kind: yaml.MappingNode}
	keys := make([]string, 0, len(rule.Targets))
	for key := range rule.Targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		appendMapping(targets, key, scalarNode(rule.Targets[key]))
	}
	appendMapping(node, "targets", targets)
	return node
}

func scalarNode(value string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
	return node
}

func scalarValue(mapping *yaml.Node, key string) string {
	value := mappingValue(mapping, key)
	if value == nil || value.Kind != yaml.ScalarNode {
		return ""
	}
	return value.Value
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func appendMapping(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content, scalarNode(key), value)
}

func setMappingValue(mapping *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = value
			return
		}
	}
	appendMapping(mapping, key, value)
}
