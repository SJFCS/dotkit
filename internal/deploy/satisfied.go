package deploy

import (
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
	mode      string
	fileMode  *os.FileMode
	facts     map[string]string
}

func IsSatisfied(
	cfg *config.Config,
	store *state.Store,
	operation planner.Operation,
	facts map[string]string,
) (bool, error) {
	if operation.Kind != planner.Deploy {
		return false, nil
	}
	source := config.ResolveSource(cfg, operation.Source)
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return false, err
	}
	mode := operation.Mode
	if mode == "" {
		mode = cfg.DefaultMode()
	}
	fileMode, err := config.ParsePermissions(operation.Permissions)
	if err != nil {
		return false, err
	}
	checker := &satisfactionChecker{
		cfg:       cfg,
		store:     store,
		operation: operation,
		mode:      mode,
		fileMode:  fileMode,
		facts:     facts,
	}
	target := config.ResolveTarget(operation.Target)
	if sourceInfo.IsDir() {
		return checker.directorySatisfied(source, target)
	}
	return checker.fileSatisfied(source, target, "")
}

func (c *satisfactionChecker) directorySatisfied(sourceRoot, targetRoot string) (bool, error) {
	rootInfo, err := os.Lstat(sourceRoot)
	if err != nil {
		return false, err
	}
	targetInfo, err := os.Lstat(targetRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !targetInfo.IsDir() || targetInfo.Mode().Perm() != rootInfo.Mode().Perm() {
		return false, nil
	}
	satisfied := true
	err = filepath.WalkDir(sourceRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == sourceRoot {
			return nil
		}
		relative, err := filepath.Rel(sourceRoot, path)
		if err != nil {
			return err
		}
		if config.RuleExcludes(config.ConfigRule{Exclude: c.operation.Excludes}, relative) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			destination := filepath.Join(targetRoot, relative)
			destinationInfo, err := os.Lstat(destination)
			if err != nil {
				if os.IsNotExist(err) {
					satisfied = false
					return filepath.SkipDir
				}
				return err
			}
			if !destinationInfo.IsDir() || destinationInfo.Mode().Perm() != info.Mode().Perm() {
				satisfied = false
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			satisfied = false
			return filepath.SkipAll
		}
		destination := filepath.Join(targetRoot, relative)
		fileSatisfied, err := c.fileSatisfied(path, destination, relative)
		if err != nil {
			return err
		}
		if !fileSatisfied {
			satisfied = false
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return satisfied, nil
}

func (c *satisfactionChecker) fileSatisfied(source, target, relative string) (bool, error) {
	record := c.store.Data.Files[target]
	encrypted := false
	if c.operation.EncryptionConfigured(source) {
		var err error
		encrypted, err = crypto.IsEncrypted(source, c.cfg.Encryption.Header())
		if err != nil {
			return false, err
		}
	}
	if !c.recordMatches(record, source, encrypted) {
		return false, nil
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return false, err
	}
	if !sourceInfo.Mode().IsRegular() {
		return false, nil
	}
	desiredMode := sourceInfo.Mode().Perm()
	if c.fileMode != nil && c.mode != "symlink" {
		desiredMode = *c.fileMode
	}
	switch c.mode {
	case "symlink":
		if encrypted {
			return false, nil
		}
		linkTarget := source
		if record.SecretCopy != "" {
			return false, nil
		}
		targetInfo, err := os.Lstat(target)
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		if targetInfo.Mode()&os.ModeSymlink == 0 {
			return false, nil
		}
		link, err := os.Readlink(target)
		if err != nil {
			return false, err
		}
		return filepath.Clean(link) == filepath.Clean(linkTarget), nil
	case "copy":
		if encrypted {
			sourceDigest, err := fsutil.Digest(source)
			if err != nil {
				return false, err
			}
			if record.SourceDigest == "" || record.SourceDigest != sourceDigest {
				return false, nil
			}
			return targetMatchesRecord(record, target, desiredMode)
		}
		return regularFileMatches(source, target, desiredMode)
	case "template":
		if encrypted {
			return false, nil
		}
		content, err := os.ReadFile(source)
		if err != nil {
			return false, err
		}
		rendered, err := renderTemplate(
			c.operation.App,
			content,
			applicationMetadata(c.cfg, c.operation.App),
			c.facts,
		)
		if err != nil {
			return false, nil
		}
		return regularBytesMatch(rendered, target, desiredMode)
	default:
		return false, nil
	}
}

func (c *satisfactionChecker) recordMatches(record *state.FileRecord, source string, encrypted bool) bool {
	if record == nil {
		return false
	}
	if record.Source != source ||
		record.App != c.operation.App ||
		record.Rule != c.operation.Rule ||
		record.Mode != c.mode ||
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
