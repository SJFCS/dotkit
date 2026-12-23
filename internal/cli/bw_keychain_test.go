package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBWKeychainScriptUnlockFeedsPasswordThroughFileDescriptor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell helper")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "bw-keychain.sh")
	writeTestFile(t, script, string(defaultBWKeychainScript), 0o755)
	securityLog := filepath.Join(dir, "security.log")
	bwLog := filepath.Join(dir, "bw.log")
	passwordLog := filepath.Join(dir, "password.log")
	security := writeFakeSecurityScript(t, securityLog)
	bw := writeFakeBWScript(t, bwLog, passwordLog)

	t.Setenv("DOTKIT_BW_SECURITY_BIN", security)
	t.Setenv("USER", "tester")
	t.Setenv("PATH", filepath.Dir(bw)+string(os.PathListSeparator)+os.Getenv("PATH"))

	output, err := exec.Command(script).Output()
	if err != nil {
		t.Fatalf("unlock script failed: %v", err)
	}
	if string(output) != "session-token\n" {
		t.Fatalf("unlock output = %q", output)
	}
	if got := string(mustRead(t, passwordLog)); got != "stored-master-password\n" {
		t.Fatalf("password file content = %q", got)
	}
	bwArgs := string(mustRead(t, bwLog))
	if !strings.Contains(bwArgs, "unlock --passwordfile /dev/fd/") ||
		!strings.Contains(bwArgs, "--raw") {
		t.Fatalf("bw arguments = %q", bwArgs)
	}
	if strings.Contains(bwArgs, "stored-master-password") {
		t.Fatalf("master password was passed in argv: %q", bwArgs)
	}
	securityArgs := string(mustRead(t, securityLog))
	if !strings.Contains(securityArgs, "find-generic-password") ||
		!strings.Contains(securityArgs, "-s bw-duriantouch") ||
		!strings.Contains(securityArgs, "-a tester") ||
		!strings.Contains(securityArgs, " -w") {
		t.Fatalf("security arguments = %q", securityArgs)
	}
}

func TestBWKeychainExampleMatchesEmbeddedAsset(t *testing.T) {
	embedded := string(defaultBWKeychainScript)
	example := string(mustRead(t, filepath.Join(
		"..", "..", "examples", "full", ".dotkit", "hooks", "encryption", "bw-keychain.sh",
	)))
	if example != embedded {
		t.Fatal("examples/full bw-keychain.sh differs from the embedded helper")
	}
}

func writeFakeSecurityScript(t *testing.T, logPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "security.sh")
	data := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$SECURITY_LOG"
case "$1" in
  find-generic-password)
    case " $* " in
      *" -w "*) printf 'stored-master-password\n' ;;
    esac
    ;;
  *) exit 2 ;;
esac
`
	writeTestFile(t, script, data, 0o755)
	t.Setenv("SECURITY_LOG", logPath)
	return script
}

func writeFakeBWScript(t *testing.T, argsLog, passwordLog string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "bw")
	data := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$BW_ARGS_LOG"
while [ $# -gt 0 ]; do
  if [ "$1" = "--passwordfile" ]; then
    shift
    cat "$1" >> "$BW_PASSWORD_LOG"
  fi
  shift
done
printf 'session-token\n'
`
	writeTestFile(t, script, data, 0o755)
	t.Setenv("BW_ARGS_LOG", argsLog)
	t.Setenv("BW_PASSWORD_LOG", passwordLog)
	return script
}
