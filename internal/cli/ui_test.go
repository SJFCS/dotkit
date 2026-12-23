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
		return false, fmt.Errorf("需要交互确认")
	}
	return parseScriptedConfirm(value), nil
}

func parseScriptedConfirm(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "y", "yes", "是", "确认", "继续", "写入":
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
