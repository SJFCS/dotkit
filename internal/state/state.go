package state

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"dotkit/internal/fsutil"

	"gopkg.in/yaml.v3"
)

const currentVersion = 1

type FileRecord struct {
	Source       string   `yaml:"source"`
	App          string   `yaml:"app"`
	Rule         string   `yaml:"rule"`
	Mode         string   `yaml:"mode"`
	Permissions  string   `yaml:"permissions,omitempty"`
	Encrypt      bool     `yaml:"encrypt,omitempty"`
	SourceDigest string   `yaml:"source_digest,omitempty"`
	Digest       string   `yaml:"digest"`
	Backup       string   `yaml:"backup,omitempty"`
	SecretCopy   string   `yaml:"secret_copy,omitempty"`
	Owners       []string `yaml:"owners,omitempty"`
	UpdatedAt    string   `yaml:"updated_at"`
}

type PackageRecord struct {
	Manager           string   `yaml:"manager"`
	Package           string   `yaml:"package"`
	Args              []string `yaml:"args,omitempty"`
	Owners            []string `yaml:"owners,omitempty"`
	InstalledByDotkit bool     `yaml:"installed_by_dotkit"`
	DriftUnknown      bool     `yaml:"drift_unknown,omitempty"`
}

type HookRecord struct {
	App        string `yaml:"app,omitempty"`
	Phase      string `yaml:"phase,omitempty"`
	Run        string `yaml:"run,omitempty"`
	ExecutedAt string `yaml:"executed_at,omitempty"`
	Succeeded  bool   `yaml:"succeeded"`
	Error      string `yaml:"error,omitempty"`
}

type Data struct {
	Version  int                       `yaml:"version"`
	Files    map[string]*FileRecord    `yaml:"files"`
	Packages map[string]*PackageRecord `yaml:"packages"`
	Hooks    map[string]*HookRecord    `yaml:"hooks,omitempty"`
}

type Checkpoint struct {
	Version        int    `yaml:"version"`
	Operation      string `yaml:"operation"`
	Target         string `yaml:"target"`
	Temp           string `yaml:"temp"`
	OriginalDigest string `yaml:"original_digest,omitempty"`
	NewDigest      string `yaml:"new_digest"`
	Mode           string `yaml:"mode,omitempty"`
	CreatedAt      string `yaml:"created_at"`
}

type Store struct {
	Dir  string
	Data *Data
}

func Open(dir string) (*Store, error) {
	store := &Store{
		Dir: dir,
		Data: &Data{
			Version:  currentVersion,
			Files:    map[string]*FileRecord{},
			Packages: map[string]*PackageRecord{},
			Hooks:    map[string]*HookRecord{},
		},
	}
	path := filepath.Join(dir, "state.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return store, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(data, store.Data); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", path, err)
	}
	if store.Data.Files == nil {
		store.Data.Files = map[string]*FileRecord{}
	}
	if store.Data.Packages == nil {
		store.Data.Packages = map[string]*PackageRecord{}
	}
	if store.Data.Hooks == nil {
		store.Data.Hooks = map[string]*HookRecord{}
	}
	if store.Data.Version == 0 {
		store.Data.Version = currentVersion
	}
	return store, nil
}

func (s *Store) Save() error {
	s.Data.Version = currentVersion
	data, err := yaml.Marshal(s.Data)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.Dir, "state.yaml"), data, 0o600)
}

func (s *Store) BackupPath(target, suffix string) string {
	id := time.Now().UTC().Format("20060102T150405.000000000")
	name := filepath.Base(target) + suffix
	return filepath.Join(s.Dir, "backups", id, name)
}

func (s *Store) SecretPath(ruleID, relative string) string {
	sum := sha256.Sum256([]byte(ruleID))
	return filepath.Join(s.Dir, "secrets", hex.EncodeToString(sum[:8]), filepath.FromSlash(relative))
}

func (s *Store) WriteCheckpoint(checkpoint Checkpoint) error {
	checkpoint.Version = currentVersion
	checkpoint.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := yaml.Marshal(checkpoint)
	if err != nil {
		return err
	}
	path := filepath.Join(s.Dir, "checkpoint.yaml")
	return atomicWrite(path, data, 0o600)
}

func (s *Store) ReadCheckpoint() (*Checkpoint, error) {
	path := filepath.Join(s.Dir, "checkpoint.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var checkpoint Checkpoint
	if err := yaml.Unmarshal(data, &checkpoint); err != nil {
		return nil, fmt.Errorf("parse checkpoint %s: %w", path, err)
	}
	return &checkpoint, nil
}

func (s *Store) ClearCheckpoint() error {
	err := os.Remove(filepath.Join(s.Dir, "checkpoint.yaml"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func PackageKey(manager, pkg string) string {
	return manager + ":" + pkg
}

func AddOwner(owners []string, owner string) []string {
	if owner == "" {
		return owners
	}
	for _, existing := range owners {
		if existing == owner {
			return owners
		}
	}
	owners = append(owners, owner)
	sort.Strings(owners)
	return owners
}

func HasOwner(owners []string, owner string) bool {
	if owner == "" {
		return false
	}
	for _, existing := range owners {
		if existing == owner {
			return true
		}
	}
	return false
}

func RemoveOwner(owners []string, owner string) []string {
	result := make([]string, 0, len(owners))
	for _, existing := range owners {
		if existing != owner {
			result = append(result, existing)
		}
	}
	return result
}

func (s *Store) AddFileOwner(path, owner string) {
	record := s.Data.Files[path]
	if record != nil {
		record.Owners = AddOwner(record.Owners, owner)
	}
}

func (s *Store) AddPackageOwner(manager, pkg, owner string, owned *bool, driftUnknown *bool) {
	key := PackageKey(manager, pkg)
	record := s.Data.Packages[key]
	if record == nil {
		record = &PackageRecord{Manager: manager, Package: pkg}
		s.Data.Packages[key] = record
	}
	record.Owners = AddOwner(record.Owners, owner)
	if owned != nil {
		record.InstalledByDotkit = *owned
	}
	if driftUnknown != nil {
		record.DriftUnknown = *driftUnknown
	}
}

func (s *Store) SetPackageOwner(
	manager, pkg string,
	args []string,
	owner string,
	owned *bool,
	driftUnknown *bool,
) {
	key := PackageKey(manager, pkg)
	record := s.Data.Packages[key]
	if record == nil {
		record = &PackageRecord{Manager: manager, Package: pkg}
		s.Data.Packages[key] = record
	}
	record.Args = append([]string(nil), args...)
	record.Owners = AddOwner(record.Owners, owner)
	if owned != nil {
		record.InstalledByDotkit = *owned
	}
	if driftUnknown != nil {
		record.DriftUnknown = *driftUnknown
	}
}

func (s *Store) RemovePackageOwner(manager, pkg, owner string) *PackageRecord {
	key := PackageKey(manager, pkg)
	record := s.Data.Packages[key]
	if record == nil {
		return nil
	}
	record.Owners = RemoveOwner(record.Owners, owner)
	return record
}

func (s *Store) RecordHook(id, app, phase, run string, succeeded bool, message string) error {
	if s.Data.Hooks == nil {
		s.Data.Hooks = map[string]*HookRecord{}
	}
	s.Data.Hooks[id] = &HookRecord{
		App:        app,
		Phase:      phase,
		Run:        run,
		ExecutedAt: time.Now().UTC().Format(time.RFC3339),
		Succeeded:  succeeded,
		Error:      message,
	}
	return s.Save()
}

type Lock struct {
	path string
}

func AcquireLock(stateDir string) (*Lock, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(stateDir, "lock")
	for attempt := 0; attempt < 2; attempt++ {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, writeErr := fmt.Fprintf(file, "%d\n%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
			closeErr := file.Close()
			if writeErr != nil {
				_ = os.Remove(path)
				return nil, writeErr
			}
			if closeErr != nil {
				_ = os.Remove(path)
				return nil, closeErr
			}
			return &Lock{path: path}, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		stale, staleErr := staleLock(path)
		if staleErr != nil {
			return nil, staleErr
		}
		if !stale {
			return nil, fmt.Errorf("dotkit is already running (lock: %s)", path)
		}
		_ = os.Remove(path)
	}
	return nil, errors.New("cannot acquire dotkit lock")
}

func staleLock(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	lines := strings.Fields(string(data))
	if len(lines) < 2 {
		return true, nil
	}
	created, err := time.Parse(time.RFC3339Nano, lines[1])
	if err != nil {
		return true, nil
	}
	return time.Since(created) > 24*time.Hour, nil
}

func (l *Lock) Release() error {
	if l == nil || l.path == "" {
		return nil
	}
	err := os.Remove(l.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".dotkit-state-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if err := temp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	if err := fsutil.ReplacePath(tempName, path); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	return nil
}

func ParsePID(lockPath string) (int, error) {
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, errors.New("empty lock")
	}
	return strconv.Atoi(fields[0])
}
