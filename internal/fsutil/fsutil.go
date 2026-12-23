package fsutil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func Digest(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	if err := writeDigest(hash, path, "", info); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeDigest(w io.Writer, path, relative string, info os.FileInfo) error {
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "symlink\x00%s\x00%s\n", filepath.ToSlash(relative), target)
	case mode.IsDir():
		fmt.Fprintf(w, "directory\x00%s\x00%04o\n", filepath.ToSlash(relative), mode.Perm())
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			childPath := filepath.Join(path, entry.Name())
			childRelative := filepath.Join(relative, entry.Name())
			childInfo, err := os.Lstat(childPath)
			if err != nil {
				return err
			}
			if err := writeDigest(w, childPath, childRelative, childInfo); err != nil {
				return err
			}
		}
	case mode.IsRegular():
		fmt.Fprintf(w, "file\x00%s\x00%04o\n", filepath.ToSlash(relative), mode.Perm())
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		if _, err := io.Copy(w, file); err != nil {
			return err
		}
		fmt.Fprintln(w)
	default:
		return fmt.Errorf("unsupported file type at %s: %s", path, mode)
	}
	return nil
}

type CopyOptions struct {
	FileMode *os.FileMode
	DirMode  *os.FileMode
}

func CopyEntry(source, destination string, options CopyOptions) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		if err := os.Remove(destination); err != nil && !os.IsNotExist(err) {
			if removeErr := os.RemoveAll(destination); removeErr != nil {
				return removeErr
			}
		}
		return os.Symlink(target, destination)
	case mode.IsDir():
		dirMode := mode.Perm()
		if options.DirMode != nil {
			dirMode = *options.DirMode
		}
		if err := os.MkdirAll(destination, dirMode); err != nil {
			return err
		}
		if err := os.Chmod(destination, dirMode); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := CopyEntry(
				filepath.Join(source, entry.Name()),
				filepath.Join(destination, entry.Name()),
				options,
			); err != nil {
				return err
			}
		}
		return nil
	case mode.IsRegular():
		fileMode := mode.Perm()
		if options.FileMode != nil {
			fileMode = *options.FileMode
		}
		return AtomicCopyFile(source, destination, fileMode)
	default:
		return fmt.Errorf("unsupported file type at %s", source)
	}
}

func AtomicCopyFile(source, destination string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".dotkit-copy-*")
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
	input, err := os.Open(source)
	if err != nil {
		cleanup()
		return err
	}
	_, copyErr := io.Copy(temp, input)
	closeInputErr := input.Close()
	if copyErr != nil {
		cleanup()
		return copyErr
	}
	if closeInputErr != nil {
		cleanup()
		return closeInputErr
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	if err := os.Chmod(tempName, mode); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	if err := ReplacePath(tempName, destination); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	return nil
}

func AtomicWriteFile(destination string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".dotkit-write-*")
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
	if err := os.Chmod(tempName, mode); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	if err := ReplacePath(tempName, destination); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	return nil
}

func ReplacePath(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(destination); err == nil && info.IsDir() {
		if err := os.RemoveAll(destination); err != nil {
			return err
		}
	}
	if err := os.Rename(source, destination); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		return err
	}
	oldPath := destination + ".dotkit-old"
	_ = os.RemoveAll(oldPath)
	if _, err := os.Lstat(destination); err == nil {
		if err := os.Rename(destination, oldPath); err != nil {
			return err
		}
	}
	if err := os.Rename(source, destination); err != nil {
		_ = os.Rename(oldPath, destination)
		return err
	}
	_ = os.RemoveAll(oldPath)
	return nil
}

func Exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func Backup(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	return CopyEntry(source, destination, CopyOptions{})
}

func Remove(path string) error {
	err := os.RemoveAll(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func IsWithin(path, parent string) bool {
	relative, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
