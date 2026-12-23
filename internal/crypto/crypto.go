package crypto

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"dotkit/internal/config"
	"dotkit/internal/fsutil"
	"dotkit/internal/state"
)

type Manager struct {
	Settings config.EncryptionSettings
	State    *state.Store
	Root     string
	Stdout   io.Writer
	Stderr   io.Writer
	Env      SessionEnv
}

func IsEncrypted(path, header string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	header = strings.TrimSpace(header)
	data, err := io.ReadAll(io.LimitReader(file, int64(len(header)+2)))
	if err != nil {
		return false, fmt.Errorf("read encryption header of %s: %w", path, err)
	}
	line := string(data)
	if newline := strings.IndexByte(line, '\n'); newline >= 0 {
		line = line[:newline]
	}
	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")
	return line == header, nil
}

func (m *Manager) IsEncrypted(path string) (bool, error) {
	return IsEncrypted(path, m.Settings.Header())
}

func (m *Manager) Recover(ctx context.Context) error {
	if m.State == nil {
		return nil
	}
	checkpoint, err := m.State.ReadCheckpoint()
	if err != nil || checkpoint == nil {
		return err
	}
	targetDigest, targetErr := fsutil.Digest(checkpoint.Target)
	targetExists := targetErr == nil
	if targetErr != nil && !os.IsNotExist(targetErr) {
		return fmt.Errorf("recover checkpoint: inspect %s: %w", checkpoint.Target, targetErr)
	}
	tempDigest, tempErr := fsutil.Digest(checkpoint.Temp)
	tempExists := tempErr == nil
	if tempErr != nil && !os.IsNotExist(tempErr) {
		return fmt.Errorf("recover checkpoint: inspect %s: %w", checkpoint.Temp, tempErr)
	}
	if checkpoint.NewDigest != "" && targetExists && targetDigest == checkpoint.NewDigest {
		if err := os.Remove(checkpoint.Temp); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cleanup temporary encryption file %s: %w; checkpoint retained", checkpoint.Temp, err)
		}
		return m.State.ClearCheckpoint()
	}
	originalMatches := false
	if checkpoint.OriginalDigest == "" {
		originalMatches = !targetExists
	} else if targetExists {
		originalMatches = targetDigest == checkpoint.OriginalDigest
	}
	if originalMatches && checkpoint.NewDigest == "" {
		if err := os.Remove(checkpoint.Temp); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cleanup temporary encryption file %s: %w; checkpoint retained", checkpoint.Temp, err)
		}
		return m.State.ClearCheckpoint()
	}
	if originalMatches && tempExists && tempDigest == checkpoint.NewDigest {
		if err := fsutil.ReplacePath(checkpoint.Temp, checkpoint.Target); err != nil {
			return fmt.Errorf("recover checkpoint for %s: %w", checkpoint.Target, err)
		}
		return m.State.ClearCheckpoint()
	}
	return fmt.Errorf(
		"encryption checkpoint is uncertain: target=%s temp=%s; inspect the files before removing %s",
		checkpoint.Target,
		checkpoint.Temp,
		filepath.Join(m.State.Dir, "checkpoint.yaml"),
	)
}

func (m *Manager) Encrypt(ctx context.Context, plainPath, targetPath string) error {
	return m.transform(ctx, "encrypt", plainPath, targetPath, nil)
}

func (m *Manager) EncryptWithBeforeReplace(
	ctx context.Context,
	plainPath, targetPath string,
	beforeReplace func() error,
) error {
	return m.transform(ctx, "encrypt", plainPath, targetPath, beforeReplace)
}

func (m *Manager) Decrypt(ctx context.Context, sourcePath, targetPath string) error {
	return m.transform(ctx, "decrypt", sourcePath, targetPath, nil)
}

func (m *Manager) transform(
	ctx context.Context,
	action, inputPath, outputPath string,
	beforeReplace func() error,
) error {
	if err := m.Recover(ctx); err != nil {
		return err
	}
	inputAbs, err := filepath.Abs(inputPath)
	if err != nil {
		return err
	}
	outputAbs, err := filepath.Abs(outputPath)
	if err != nil {
		return err
	}
	inputInfo, err := os.Stat(inputAbs)
	if err != nil {
		return fmt.Errorf("inspect encryption input %s: %w", inputAbs, err)
	}
	if !inputInfo.Mode().IsRegular() {
		return fmt.Errorf("encryption input %s must be a regular file", inputAbs)
	}
	if err := os.MkdirAll(filepath.Dir(outputAbs), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(outputAbs), ".dotkit-crypto-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	removeTemp := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if err := temp.Chmod(inputInfo.Mode().Perm()); err != nil {
		removeTemp()
		return err
	}
	input, err := os.Open(inputAbs)
	if err != nil {
		removeTemp()
		return err
	}
	_, copyErr := io.Copy(temp, input)
	closeInputErr := input.Close()
	if copyErr != nil {
		removeTemp()
		return copyErr
	}
	if closeInputErr != nil {
		removeTemp()
		return closeInputErr
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}

	originalDigest := ""
	if _, err := os.Lstat(outputAbs); err == nil {
		originalDigest, err = fsutil.Digest(outputAbs)
		if err != nil {
			_ = os.Remove(tempPath)
			return err
		}
	} else if !os.IsNotExist(err) {
		_ = os.Remove(tempPath)
		return err
	}
	if m.State != nil {
		if err := m.State.WriteCheckpoint(state.Checkpoint{
			Operation:      action,
			Target:         outputAbs,
			Temp:           tempPath,
			OriginalDigest: originalDigest,
		}); err != nil {
			_ = os.Remove(tempPath)
			return err
		}
	}
	if err := m.run(ctx, action, tempPath); err != nil {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return err
	}
	if err := os.Chmod(tempPath, inputInfo.Mode().Perm()); err != nil {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return err
	}
	newDigest, err := fsutil.Digest(tempPath)
	if err != nil {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return err
	}
	encrypted, err := m.IsEncrypted(tempPath)
	if err != nil {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return err
	}
	if action == "encrypt" && !encrypted {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return fmt.Errorf("encryption adapter did not produce configured header %q", m.Settings.Header())
	}
	if action == "decrypt" && encrypted {
		_ = os.Remove(tempPath)
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return fmt.Errorf("decryption adapter left configured header %q", m.Settings.Header())
	}
	if beforeReplace != nil {
		if err := beforeReplace(); err != nil {
			_ = os.Remove(tempPath)
			if m.State != nil {
				_ = m.State.ClearCheckpoint()
			}
			return err
		}
	}
	if m.State != nil {
		if err := m.State.WriteCheckpoint(state.Checkpoint{
			Operation:      action,
			Target:         outputAbs,
			Temp:           tempPath,
			OriginalDigest: originalDigest,
			NewDigest:      newDigest,
		}); err != nil {
			return err
		}
	}
	if err := fsutil.ReplacePath(tempPath, outputAbs); err != nil {
		if m.State != nil {
			_ = m.State.ClearCheckpoint()
		}
		return fmt.Errorf("replace %s after %s: %w", outputAbs, action, err)
	}
	if m.State != nil {
		if err := m.State.ClearCheckpoint(); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) run(ctx context.Context, action, file string) error {
	argv, err := m.Settings.Run.Expand(action, file)
	if err != nil {
		return err
	}
	timeout := m.Settings.Timeout.Duration
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if m.Root != "" && strings.ContainsAny(argv[0], `/\`) && !filepath.IsAbs(argv[0]) {
		argv[0] = filepath.Join(m.Root, argv[0])
	}
	command := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	if m.Root != "" {
		command.Dir = m.Root
	}
	if len(m.Env) > 0 {
		command.Env = m.Env.Overlay(os.Environ())
	}
	command.Stdout = m.Stdout
	command.Stderr = m.Stderr
	if err := command.Run(); err != nil {
		if runCtx.Err() == context.Canceled {
			return context.Canceled
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("encryption command timed out after %s", timeout)
		}
		return fmt.Errorf("encryption command %s failed: %w", action, err)
	}
	return nil
}
