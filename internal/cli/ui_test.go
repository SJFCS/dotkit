package cli

import (
	"fmt"
	"strconv"
	"strings"
)

type scriptedPrompt struct {
	lines []string
}

func newScriptedPrompt(input string) *scriptedPrompt {
	input = strings.TrimSuffix(input, "\n")
	if input == "" {
		return &scriptedPrompt{}
	}
	return &scriptedPrompt{lines: strings.Split(input, "\n")}
}

func (p *scriptedPrompt) next() (string, bool) {
	if len(p.lines) == 0 {
		return "", false
	}
	value := p.lines[0]
	p.lines = p.lines[1:]
	return value, true
}

func (p *scriptedPrompt) selectOption(_ string, _ string, options []uiOption, defaultIndex int) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("no options available")
	}
	if defaultIndex < 0 || defaultIndex >= len(options) {
		defaultIndex = 0
	}
	value, ok := p.next()
	if !ok || strings.TrimSpace(value) == "" {
		return options[defaultIndex].Value, nil
	}
	for index, option := range options {
		if value == strconv.Itoa(index+1) ||
			strings.EqualFold(value, option.Value) ||
			strings.EqualFold(value, option.Label) {
			return option.Value, nil
		}
	}
	return "", fmt.Errorf("unknown option %q", value)
}

func (p *scriptedPrompt) multiSelect(
	_ string,
	_ string,
	options []uiOption,
	selected []string,
) ([]string, error) {
	if len(options) == 0 {
		return nil, nil
	}
	value, ok := p.next()
	if !ok || strings.TrimSpace(value) == "" {
		chosen := make(map[string]bool, len(selected))
		for _, item := range selected {
			chosen[item] = true
		}
		result := make([]string, 0, len(selected))
		for _, option := range options {
			if chosen[option.Value] {
				result = append(result, option.Value)
			}
		}
		return result, nil
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "all":
		result := make([]string, 0, len(options))
		for _, option := range options {
			result = append(result, option.Value)
		}
		return result, nil
	case "none":
		return []string{}, nil
	}
	chosen := map[string]bool{}
	for _, raw := range strings.Split(value, ",") {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}
		matched := false
		for index, option := range options {
			if token == strconv.Itoa(index+1) ||
				strings.EqualFold(token, option.Value) ||
				strings.EqualFold(token, option.Label) {
				chosen[option.Value] = true
				matched = true
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("unknown option %q", token)
		}
	}
	result := make([]string, 0, len(chosen))
	for _, option := range options {
		if chosen[option.Value] {
			result = append(result, option.Value)
		}
	}
	return result, nil
}

func (p *scriptedPrompt) input(_ string, _ string, initial string, _ string) (string, error) {
	value, ok := p.next()
	if !ok || strings.TrimSpace(value) == "" {
		return initial, nil
	}
	return strings.TrimSpace(value), nil
}

func (p *scriptedPrompt) confirm(_ string, _ string, _ string, _ string) (bool, error) {
	value, ok := p.next()
	if !ok {
		return false, nil
	}
	return parseScriptedConfirm(value), nil
}

func (p *scriptedPrompt) requiredConfirm(_ string, _ string, _ string, _ string) (bool, error) {
	value, ok := p.next()
	if !ok {
		return false, fmt.Errorf("interaction required")
	}
	return parseScriptedConfirm(value), nil
}

func parseScriptedConfirm(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

func (p *scriptedPrompt) machineInput(detected map[string]string) (machineInput, error) {
	values := machineInput{
		username:        detected["user"],
		operatingSystem: detected["os"],
		distro:          detected["distro"],
		hostname:        detected["hostname"],
		architecture:    detected["arch"],
	}
	values.hostName = sanitizeAppName(values.username + "-" + values.hostname)
	for _, target := range []*string{
		&values.username,
		&values.operatingSystem,
		&values.distro,
		&values.hostname,
		&values.architecture,
		&values.hostName,
	} {
		if value, ok := p.next(); ok && strings.TrimSpace(value) != "" {
			*target = strings.TrimSpace(value)
		}
	}
	return values, nil
}
