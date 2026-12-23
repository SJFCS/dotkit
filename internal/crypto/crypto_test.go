package crypto

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/fsutil"
	"dotkit/internal/state"
)

func TestEncryptDecryptPreservesExecutableMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode assertion")
	}
	dir := t.TempDir()
	script := writeCryptoScript(t)
	manager, store := newManager(t, dir, script)
	source := filepath.Join(dir, "plain")
	if err := os.WriteFile(source, []byte("secret"), 0o751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0o751); err != nil {
		t.Fatal(err)
	}
	cipherPath := filepath.Join(dir, "cipher")
	if err := manager.Encrypt(context.Background(), source, cipherPath); err != nil {
		t.Fatal(err)
	}
	cipherBytes, err := os.ReadFile(cipherPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(cipherBytes) != "CIPHER:\nsecret" {
		t.Fatalf("ciphertext = %q", cipherBytes)
	}
	info, err := os.Stat(cipherPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o751 {
		t.Fatalf("cipher mode = %04o, want 0751", info.Mode().Perm())
	}
	plainPath := filepath.Join(dir, "plain.out")
	if err := manager.Decrypt(context.Background(), cipherPath, plainPath); err != nil {
		t.Fatal(err)
	}
	plainBytes, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(plainBytes) != "secret" {
		t.Fatalf("decrypted = %q", plainBytes)
	}
	info, err = os.Stat(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o751 {
		t.Fatalf("plain mode = %04o, want 0751", info.Mode().Perm())
	}
	if checkpoint, _ := store.ReadCheckpoint(); checkpoint != nil {
		t.Fatalf("checkpoint remained after success: %#v", checkpoint)
	}
}

func TestEncryptKeepsAdapterTemporaryFilePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode assertion")
	}
	dir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "mode.log")
	script := writeModeRecordingCryptoScript(t, logPath)
	manager, _ := newManager(t, dir, script)
	source := filepath.Join(dir, "plain")
	if err := os.WriteFile(source, []byte("secret"), 0o751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0o751); err != nil {
		t.Fatal(err)
	}
	cipherPath := filepath.Join(dir, "cipher")
	if err := manager.Encrypt(context.Background(), source, cipherPath); err != nil {
		t.Fatal(err)
	}
	mode, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(mode)); got != "600" {
		t.Fatalf("adapter saw temporary file mode %q, want 600", got)
	}
	info, err := os.Stat(cipherPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o751 {
		t.Fatalf("cipher mode = %04o, want 0751", info.Mode().Perm())
	}
}

func TestIsEncryptedMatchesConfiguredFirstLine(t *testing.T) {
	dir := t.TempDir()
	cipher := filepath.Join(dir, "cipher")
	if err := os.WriteFile(cipher, []byte("custom-header\r\npayload"), 0o640); err != nil {
		t.Fatal(err)
	}
	encrypted, err := IsEncrypted(cipher, "custom-header")
	if err != nil {
		t.Fatal(err)
	}
	if !encrypted {
		t.Fatal("configured header was not detected")
	}
	encrypted, err = IsEncrypted(cipher, "age-encryption.org/v1")
	if err != nil {
		t.Fatal(err)
	}
	if encrypted {
		t.Fatal("a different header matched")
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("prefix custom-header"), 0o640); err != nil {
		t.Fatal(err)
	}
	encrypted, err = IsEncrypted(plain, "custom-header")
	if err != nil {
		t.Fatal(err)
	}
	if encrypted {
		t.Fatal("header text outside the first line matched")
	}
}

func TestRecoverResumesPreparedAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, ".state"))
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{State: store}
	target := filepath.Join(dir, "target")
	temp := filepath.Join(dir, "temp")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(temp, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	originalDigest, _ := fsutil.Digest(target)
	newDigest, _ := fsutil.Digest(temp)
	if err := store.WriteCheckpoint(state.Checkpoint{
		Operation:      "encrypt",
		Target:         target,
		Temp:           temp,
		OriginalDigest: originalDigest,
		NewDigest:      newDigest,
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "replacement" {
		t.Fatalf("target = %q, want replacement", data)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("recovered temporary file remains: %v", err)
	}
	if checkpoint, _ := store.ReadCheckpoint(); checkpoint != nil {
		t.Fatalf("checkpoint remained: %#v", checkpoint)
	}
}

func TestRecoverRejectsUncertainCheckpoint(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, ".state"))
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{State: store}
	target := filepath.Join(dir, "target")
	temp := filepath.Join(dir, "temp")
	if err := os.WriteFile(target, []byte("manually changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(temp, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	newDigest, _ := fsutil.Digest(temp)
	if err := store.WriteCheckpoint(state.Checkpoint{
		Operation:      "encrypt",
		Target:         target,
		Temp:           temp,
		OriginalDigest: "not-the-current-digest",
		NewDigest:      newDigest,
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Recover(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "uncertain") {
		t.Fatalf("Recover error = %v, want uncertain checkpoint", err)
	}
	if checkpoint, _ := store.ReadCheckpoint(); checkpoint == nil {
		t.Fatal("uncertain checkpoint was removed")
	}
}

func TestFailedTransformLeavesTargetUnchanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell adapter")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manager, store := newManager(t, dir, script)
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := manager.Decrypt(context.Background(), target, filepath.Join(dir, "out")); err == nil {
		t.Fatal("Decrypt succeeded with failing adapter")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatalf("target changed to %q", data)
	}
	if checkpoint, _ := store.ReadCheckpoint(); checkpoint != nil {
		t.Fatalf("checkpoint remained after handled failure: %#v", checkpoint)
	}
}

func TestTransformRejectsAdapterWithWrongHeaderState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell adapter")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "noop.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manager, store := newManager(t, dir, script)
	target := filepath.Join(dir, "secret")
	if err := os.WriteFile(target, []byte("plain"), 0o640); err != nil {
		t.Fatal(err)
	}
	err := manager.Encrypt(context.Background(), target, target)
	if err == nil || !strings.Contains(err.Error(), "did not produce configured header") {
		t.Fatalf("Encrypt error = %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "plain" {
		t.Fatalf("target changed to %q", data)
	}
	if checkpoint, _ := store.ReadCheckpoint(); checkpoint != nil {
		t.Fatalf("checkpoint remained after invalid output: %#v", checkpoint)
	}
}

func newManager(t *testing.T, dir, script string) (*Manager, *state.Store) {
	t.Helper()
	store, err := state.Open(filepath.Join(dir, ".state"))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	return &Manager{
		Settings: config.EncryptionSettings{
			MagicHeader: "CIPHER:",
			Run:         config.RunTemplate{script, "{action}", "{file}"},
		},
		State:  store,
		Stdout: &output,
		Stderr: &output,
	}, store
}

func writeCryptoScript(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell adapter")
	}
	script := filepath.Join(t.TempDir(), "crypto.sh")
	data := `#!/bin/sh
set -eu
action="$1"
file="$2"
tmp="$file.tmp"
case "$action" in
  encrypt)
    { printf 'CIPHER:\n'; cat "$file"; } > "$tmp"
    mv "$tmp" "$file"
    ;;
  decrypt)
    tail -c +9 "$file" > "$tmp"
    mv "$tmp" "$file"
    ;;
  *)
    exit 3
    ;;
esac
`
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func writeModeRecordingCryptoScript(t *testing.T, logPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "crypto-mode.sh")
	data := fmt.Sprintf(`#!/bin/sh
set -eu
action="$1"
file="$2"
tmp="$file.tmp"
if stat -f '%%Lp' "$file" >/dev/null 2>&1; then
  mode="$(stat -f '%%Lp' "$file")"
else
  mode="$(stat -c '%%a' "$file")"
fi
printf '%%s\n' "$mode" >> %q
case "$action" in
  encrypt)
    { printf 'CIPHER:\n'; cat "$file"; } > "$tmp"
    mv "$tmp" "$file"
    ;;
  decrypt)
    tail -c +9 "$file" > "$tmp"
    mv "$tmp" "$file"
    ;;
  *)
    exit 3
    ;;
esac
`, logPath)
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}
