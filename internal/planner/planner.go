package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"dotkit/internal/config"
)

type Kind string

const (
	PackageInstall   Kind = "package_install"
	PackageObserve   Kind = "package_observe"
	PackageUninstall Kind = "package_uninstall"
	PackageRelease   Kind = "package_release"
	Deploy           Kind = "deploy"
	RestoreFile      Kind = "restore_file"
	Hook             Kind = "hook"
)

type Operation struct {
	ID             string
	Kind           Kind
	Description    string
	Host           string
	App            string
	Source         string
	Target         string
	Rule           string
	Mode           string
	EncryptedFiles map[string]bool
	Excludes       []string
	Permissions    string
	Manager        string
	Package        string
	Args           []string
	Installed      []string
	HookPhase      string
	Hook           *config.Hook
	ContinueOnErr  bool
	SetOwned       bool
	Owned          bool
	DriftUnknown   bool
	Backup         string
	SecretCopy     string
	Force          bool
}

func (o Operation) EncryptionConfigured(path string) bool {
	return o.EncryptedFiles[filepath.Clean(path)]
}

type Plan struct {
	Hosts      []string
	Operations []Operation
}

func StableID(kind Kind, key string) string {
	sum := sha256.Sum256([]byte(string(kind) + "\x00" + key))
	return string(kind) + "-" + hex.EncodeToString(sum[:6])
}

func RuleID(app string, index int, source, target, mode string) string {
	return fmt.Sprintf("%s:%d:%s:%s:%s", app, index, source, target, mode)
}

func (p *Plan) SortStable() {
	sort.SliceStable(p.Operations, func(i, j int) bool {
		if p.Operations[i].ID == p.Operations[j].ID {
			return strings.Compare(p.Operations[i].Description, p.Operations[j].Description) < 0
		}
		return p.Operations[i].ID < p.Operations[j].ID
	})
}
