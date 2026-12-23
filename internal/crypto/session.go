package crypto

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"dotkit/internal/config"
)

type SessionEnv map[string]string

func ExistingSession(settings config.EncryptionSettings) SessionEnv {
	name := settings.SessionEnvName()
	if name == "" {
		return nil
	}
	value, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(value) == "" {
		return nil
	}
	return SessionEnv{name: value}
}

type SessionUnlock struct {
	EnvName string
	Argv    []string
	Timeout time.Duration
}

func SessionUnlockCommand(settings config.EncryptionSettings) (*SessionUnlock, error) {
	if ExistingSession(settings) != nil {
		return nil, nil
	}
	argv := settings.SessionCommand()
	if len(argv) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(argv[0]) == "" {
		return nil, fmt.Errorf("encryption.session.command has no executable")
	}
	return &SessionUnlock{
		EnvName: settings.SessionEnvName(),
		Argv:    argv,
		Timeout: settings.SessionTimeout(),
	}, nil
}

func SessionFromOutput(envName string, output []byte) (SessionEnv, error) {
	value := strings.TrimSpace(string(output))
	if value == "" {
		return nil, fmt.Errorf("encryption session command returned no value for %s", envName)
	}
	return SessionEnv{envName: value}, nil
}

func (s SessionEnv) Overlay(base []string) []string {
	if len(s) == 0 {
		return base
	}
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]string, 0, len(base)+len(names))
	for _, entry := range base {
		key := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			key = entry[:index]
		}
		if _, overridden := s.match(key); overridden {
			continue
		}
		result = append(result, entry)
	}
	for _, name := range names {
		result = append(result, name+"="+s[name])
	}
	return result
}

func (s SessionEnv) match(key string) (string, bool) {
	for name, value := range s {
		if name == key || runtime.GOOS == "windows" && strings.EqualFold(name, key) {
			return value, true
		}
	}
	return "", false
}
