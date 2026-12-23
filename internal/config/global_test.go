package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGlobalConfigRoundTripResolvesWorkdirFromHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX home/config path assertions")
	}
	home := t.TempDir()
	configHome := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	path, err := GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(configHome, "dotkit", "config"); path != want {
		t.Fatalf("global config path = %q, want %q", path, want)
	}
	if err := WriteGlobal("repos/dotfiles"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), filepath.Join(home, "repos", "dotfiles")) {
		t.Fatalf("global config does not contain resolved workdir:\n%s", data)
	}
	global, err := LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "repos", "dotfiles"); global.Workdir != want {
		t.Fatalf("workdir = %q, want %q", global.Workdir, want)
	}
}

func TestGlobalConfigPathUsesDotConfigWithoutXDGOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX config path assertion")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	path, err := GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "dotkit", "config"); path != want {
		t.Fatalf("global config path = %q, want %q", path, want)
	}
}

func TestGlobalConfigDefaultsToHomeDotfileWhenAbsent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX home path assertion")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	global, err := LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".dotfile"); global.Workdir != want {
		t.Fatalf("workdir = %q, want %q", global.Workdir, want)
	}
}

func TestGlobalConfigPersistsLocalHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX home path assertion")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	if err := SaveGlobal(Global{
		Workdir: filepath.Join(home, "dotfiles"),
		Host:    "alice-macbook",
	}); err != nil {
		t.Fatal(err)
	}
	if err := SetGlobalHost("alice-linux"); err != nil {
		t.Fatal(err)
	}
	global, err := LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if global.Workdir != filepath.Join(home, "dotfiles") {
		t.Fatalf("workdir = %q", global.Workdir)
	}
	if global.Host != "alice-linux" {
		t.Fatalf("host = %q, want alice-linux", global.Host)
	}
}

func TestLoadRequiresRepositoryRoot(t *testing.T) {
	if _, err := Load(""); err == nil {
		t.Fatal("Load with no root succeeded; cwd discovery must not be used")
	}
}
