package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
)

type satisfactionChecker struct {
	cfg       *config.Config
	store     *state.Store
	operation planner.Operation
	fileMode  *os.FileMode
	facts     map[string]string
	crypt     *crypto.Manager
	ctx       context.Context
}

type Satisfaction struct {
	Satisfied       bool
	NeedsDecryption bool
}

func IsSatisfied(
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	facts map[string]string,
) (bool, error) {
	manager := &crypto.Manager{
		Settings: cfg.Encryption,
		Root:     cfg.Root,
	}
	satisfaction, err := InspectSatisfaction(
		context.Background(),
		cfg,
		store,
		operation,
		facts,
		manager,
	)
	return satisfaction.Satisfied, err
}

func InspectSatisfaction(
	ctx context.Context,
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	facts map[string]string,
	crypt *crypto.Manager,
) (Satisfaction, error) {
	if operation.Kind != planner.Deploy {
		return Satisfaction{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	source := cfg.ResolveSourcePath(operation.Source)
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return Satisfaction{}, err
	}
	fileMode, err := config.ParsePermissions(operation.Permissions)
	if err != nil {
		return Satisfaction{}, err
	}
	checker := &satisfactionChecker{
		cfg:       cfg,
		store:     store,
		operation: operation,
		fileMode:  fileMode,
		facts:     facts,
		crypt:     crypt,
		ctx:       ctx,
	}
	target := cfg.ResolveTargetPath(operation.Target)
	if sourceInfo.IsDir() {
		return checker.directorySatisfied(source, target)
	}
	return checker.fileSatisfied(source, target)
}

func (c *satisfactionChecker) directorySatisfied(
	sourceRoot, targetRoot string,
) (Satisfaction, error) {
	rootInfo, err := os.Lstat(sourceRoot)
	if err != nil {
		return Satisfaction{}, err
	}
	targetInfo, err := os.Lstat(targetRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return Satisfaction{}, nil
		}
		return Satisfaction{}, err
	}
	if !targetInfo.IsDir() || targetInfo.Mode().Perm() != rootInfo.Mode().Perm() {
		return Satisfaction{}, nil
	}
	entries, err := planDirectoryEntries(sourceRoot, c.operation.Excludes)
	if err != nil {
		return Satisfaction{}, err
	}
	for _, entry := range entries {
		destination := filepath.Join(targetRoot, entry.targetRelative)
		if entry.directory {
			destinationInfo, err := os.Lstat(destination)
			if err != nil {
				if os.IsNotExist(err) {
					return Satisfaction{}, nil
				}
				return Satisfaction{}, err
			}
			if !destinationInfo.IsDir() || destinationInfo.Mode().Perm() != entry.info.Mode().Perm() {
				return Satisfaction{}, nil
			}
			continue
		}
		satisfaction, err := c.fileSatisfied(entry.source, destination)
		if err != nil {
			return Satisfaction{}, err
		}
		if !satisfaction.Satisfied || satisfaction.NeedsDecryption {
			return satisfaction, nil
		}
	}
	return Satisfaction{Satisfied: true}, nil
}

func (c *satisfactionChecker) fileSatisfied(
	source, target string,
) (Satisfaction, error) {
	record := c.store.Data.Files[target]
	encrypted := false
	if c.operation.EncryptionConfigured(source) {
		var err error
		encrypted, err = crypto.IsEncrypted(source, c.cfg.Encryption.Header())
		if err != nil {
			return Satisfaction{}, err
		}
	}
	if !c.recordMatches(record, source, encrypted) {
		return Satisfaction{}, nil
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return Satisfaction{}, err
	}
	if !sourceInfo.Mode().IsRegular() {
		return Satisfaction{}, nil
	}
	desiredMode := sourceInfo.Mode().Perm()
	if c.fileMode != nil {
		desiredMode = *c.fileMode
	}
	if config.IsTemplateFile(source) {
		targetInfo, err := os.Lstat(target)
		if err != nil {
			if os.IsNotExist(err) {
				return Satisfaction{}, nil
			}
			return Satisfaction{}, err
		}
		if !targetInfo.Mode().IsRegular() || targetInfo.Mode().Perm() != desiredMode {
			return Satisfaction{}, nil
		}
		if encrypted && c.crypt == nil {
			return Satisfaction{NeedsDecryption: true}, nil
		}
		prepared := source
		if encrypted {
			temporary, err := os.CreateTemp("", "dotkit-template-check-*")
			if err != nil {
				return Satisfaction{}, err
			}
			path := temporary.Name()
			if err := temporary.Close(); err != nil {
				_ = os.Remove(path)
				return Satisfaction{}, err
			}
			if err := os.Remove(path); err != nil {
				return Satisfaction{}, err
			}
			defer os.Remove(path)
			manager := *c.crypt
			manager.State = nil
			manager.Stdout = nil
			manager.Stderr = nil
			if err := manager.Decrypt(c.ctx, source, path); err != nil {
				return Satisfaction{}, err
			}
			prepared = path
		}
		content, err := os.ReadFile(prepared)
		if err != nil {
			return Satisfaction{}, err
		}
		rendered, err := renderTemplate(
			c.operation.App,
			content,
			applicationMetadata(c.cfg, c.operation.App),
			c.facts,
		)
		if err != nil {
			return Satisfaction{}, nil
		}
		matches, err := regularBytesMatch(rendered, target, desiredMode)
		return Satisfaction{Satisfied: matches}, err
	}
	if encrypted {
		sourceDigest, err := fsutil.Digest(source)
		if err != nil {
			return Satisfaction{}, err
		}
		if record.SourceDigest == "" || record.SourceDigest != sourceDigest {
			return Satisfaction{}, nil
		}
		matches, err := targetMatchesRecord(record, target, desiredMode)
		return Satisfaction{Satisfied: matches}, err
	}
	matches, err := regularFileMatches(source, target, desiredMode)
	return Satisfaction{Satisfied: matches}, err
}

func (c *satisfactionChecker) recordMatches(record *state.FileRecord, source string, encrypted bool) bool {
	if record == nil {
		return false
	}
	if record.Source != source ||
		record.App != c.operation.App ||
		record.Rule != c.operation.Rule ||
		record.Permissions != c.operation.Permissions ||
		record.Encrypt != encrypted {
		return false
	}
	for _, owner := range record.Owners {
		if owner == c.operation.Host {
			return true
		}
	}
	return false
}

func targetMatchesRecord(record *state.FileRecord, target string, desiredMode os.FileMode) (bool, error) {
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != desiredMode {
		return false, nil
	}
	digest, err := fsutil.Digest(target)
	if err != nil {
		return false, err
	}
	return record.Digest == digest, nil
}

func regularFileMatches(source, target string, desiredMode os.FileMode) (bool, error) {
	targetInfo, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Mode().Perm() != desiredMode {
		return false, nil
	}
	sourceDigest, err := fileContentDigest(source)
	if err != nil {
		return false, err
	}
	targetDigest, err := fileContentDigest(target)
	if err != nil {
		return false, err
	}
	return sourceDigest == targetDigest, nil
}

func regularBytesMatch(content []byte, target string, desiredMode os.FileMode) (bool, error) {
	targetInfo, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Mode().Perm() != desiredMode {
		return false, nil
	}
	targetDigest, err := fileContentDigest(target)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(content)
	return targetDigest == hex.EncodeToString(sum[:]), nil
}

func fileContentDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
