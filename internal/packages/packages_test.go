package packages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"dotkit/internal/config"
)

type fakeAPI map[string]bool

func (f fakeAPI) LookPath(file string) (string, error) {
	if f[file] {
		return "/fake/" + file, nil
	}
	return "", os.ErrNotExist
}

func TestSelectForAppUsesPlatformPriorityAndAvailability(t *testing.T) {
	cfg := &config.Config{
		PackageManagers: config.PackageManagers{
			Strategy: "priority",
			Platforms: map[string][]string{
				"linux": {"pacman", "brew"},
			},
			Managers: map[string]config.PackageManager{
				"pacman": {Executable: "pacman"},
				"brew":   {Executable: "brew"},
			},
		},
	}
	app := &config.Application{
		Name: "code",
		Packages: config.PackageList{
			{Manager: "brew", Package: "code", Args: []string{"--cask"}},
			{Manager: "pacman", Package: "code-bin"},
		},
	}
	selected, err := SelectForApp(cfg, app, "linux", fakeAPI{"brew": true})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Manager != "brew" {
		t.Fatalf("manager = %q, want brew", selected.Manager)
	}
	if len(selected.Declarations) != 1 || selected.Declarations[0].Package != "code" {
		t.Fatalf("unexpected declarations: %#v", selected.Declarations)
	}

	selected, err = SelectForApp(cfg, app, "linux", fakeAPI{"pacman": true, "brew": true})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Manager != "pacman" {
		t.Fatalf("manager = %q, want pacman by platform priority", selected.Manager)
	}
	if _, err := SelectForApp(cfg, app, "linux", fakeAPI{}); err == nil {
		t.Fatal("SelectForApp succeeded with no available manager")
	}
}

func TestCommandExpandsPackageArgsAndExecutable(t *testing.T) {
	brew := &Selection{
		Manager: "brew",
		Definition: config.PackageManager{
			Executable: "brew",
			Commands: config.CommandMap{
				"install": {"install", "$package", "$args"},
			},
		},
	}
	declaration := config.PackageDecl{
		Manager: "brew",
		Package: "vscode",
		Args:    []string{"--cask", "--force"},
	}
	argv, err := Command(brew, "install", declaration)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"brew", "install", "vscode", "--cask", "--force"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("argv = %#v, want %#v", argv, want)
	}

	pacman := &Selection{
		Manager: "pacman",
		Definition: config.PackageManager{
			Executable: "pacman",
			Commands: config.CommandMap{
				"install": {"sudo", "pacman", "-S", "--needed", "$package"},
			},
		},
	}
	argv, err = Command(pacman, "install", config.PackageDecl{
		Manager: "pacman",
		Package: "code-bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"sudo", "pacman", "-S", "--needed", "code-bin"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("argv = %#v, want %#v", argv, want)
	}
}

func TestCheckInstalledExitCodes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script adapter test is POSIX-only")
	}
	for _, test := range []struct {
		name string
		code string
		want InstalledState
	}{
		{name: "installed", code: "0", want: Installed},
		{name: "missing", code: "1", want: NotInstalled},
	} {
		t.Run(test.name, func(t *testing.T) {
			script := writeExitScript(t, test.code)
			selection := &Selection{
				Manager: "test",
				Definition: config.PackageManager{
					Executable: script,
					Commands: config.CommandMap{
						"installed": {"$executable", "check", "$package"},
					},
				},
			}
			got, err := CheckInstalled(context.Background(), selection, config.PackageDecl{Package: "pkg"})
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("state = %v, want %v", got, test.want)
			}
		})
	}
	script := writeExitScript(t, "2")
	selection := &Selection{
		Manager: "test",
		Definition: config.PackageManager{
			Executable: script,
			Commands: config.CommandMap{
				"installed": {"$executable", "check", "$package"},
			},
		},
	}
	if _, err := CheckInstalled(context.Background(), selection, config.PackageDecl{Package: "pkg"}); err == nil {
		t.Fatal("CheckInstalled succeeded for exit code 2")
	}
}

func TestCheckInstalledWithoutCommandIsUnknown(t *testing.T) {
	selection := &Selection{
		Manager: "test",
		Definition: config.PackageManager{
			Executable: "unused",
			Commands:   config.CommandMap{},
		},
	}
	got, err := CheckInstalled(context.Background(), selection, config.PackageDecl{Package: "pkg"})
	if err != nil {
		t.Fatal(err)
	}
	if got != Unknown {
		t.Fatalf("state = %v, want Unknown", got)
	}
}

func TestRunWithIOCancellationReturnsContextCanceled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell process cancellation")
	}
	script := filepath.Join(t.TempDir(), "wait.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	err := RunWithIO(ctx, []string{script}, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunWithIO error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("RunWithIO took %s to cancel", elapsed)
	}
}

func writeExitScript(t *testing.T, code string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "check.sh")
	data := "#!/bin/sh\nexit " + code + "\n"
	if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
