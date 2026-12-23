package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type dashboardTestPackageAPI struct{}

func (dashboardTestPackageAPI) LookPath(file string) (string, error) {
	return "/usr/bin/" + file, nil
}

func TestBuildApplyDashboardInventoryUsesDeclarations(t *testing.T) {
	root := t.TempDir()
	applicationsDir := filepath.Join(root, ".dotkit", "applications")
	if err := os.MkdirAll(applicationsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Root: root,
		Project: config.Project{
			ApplicationsDir: applicationsDir,
			StateDir:        filepath.Join(root, ".dotkit", ".state"),
		},
		PackageManagers: config.PackageManagers{
			Strategy:  "priority",
			Platforms: map[string][]string{"linux": {"brew"}},
			Managers: map[string]config.PackageManager{
				"brew": {
					Executable: "brew",
					Commands: config.CommandMap{
						"installed": {"$executable", "list", "$package"},
					},
				},
			},
		},
		Config: config.DeploySettings{},
	}
	app := &config.Application{
		Name: "nvim",
		Packages: config.PackageList{
			{Manager: "brew", Package: "neovim"},
			{Manager: "brew", Package: "fd"},
			{Manager: "pacman", Package: "neovim"},
		},
		Config: config.ConfigRules{
			{
				Source: ".configs/nvim",
				Targets: map[string]string{
					"linux": filepath.Join(root, "targets", "nvim"),
				},
			},
			{
				Source: ".configs/nvim/init.lua",
				Targets: map[string]string{
					"linux": filepath.Join(root, "targets", "nvim", "init.lua"),
				},
			},
		},
		Hooks: map[string]config.HookList{
			"pre_install":  {{Run: "echo pre"}},
			"post_install": {{Run: "echo post"}},
		},
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &App{
		Platform:   "linux",
		Facts:      map[string]string{"os": "linux"},
		PackageAPI: dashboardTestPackageAPI{},
	}
	inventory, _, err := runner.buildApplyDashboardInventory(
		cfg,
		store,
		&hostSelection{
			Applications: []*config.Application{app},
			Owner:        "host",
			Label:        "test",
		},
		nil,
		applyFlags{},
	)
	if err != nil {
		t.Fatalf("build inventory: %v", err)
	}
	if len(inventory.apps) != 1 || inventory.apps[0].Name != "nvim" {
		t.Fatalf("apps = %#v", inventory.apps)
	}
	items := inventory.apps[0].Items
	if len(items) != 6 {
		t.Fatalf("item count = %d, want 6 (two hooks, brew packages and two config rules)", len(items))
	}
	if items[0].Kind != tui.ItemHook ||
		items[0].Name != "pre_install" ||
		items[0].Command != "echo pre" ||
		items[1].Kind != tui.ItemPackage ||
		items[1].Name != "neovim" ||
		items[1].Manager != "brew" ||
		items[2].Kind != tui.ItemPackage ||
		items[2].Name != "fd" ||
		items[3].Kind != tui.ItemConfig ||
		items[3].Template ||
		items[4].Kind != tui.ItemConfig ||
		items[4].Template ||
		items[5].Kind != tui.ItemHook ||
		items[5].Name != "post_install" ||
		items[5].Command != "echo post" {
		t.Fatalf("inventory order or metadata = %#v", items)
	}
	if items[1].Check == nil || items[3].Check == nil {
		t.Fatal("apply inventory items must have asynchronous checks")
	}
	if result := items[3].Check(context.Background()); result.Err == nil {
		t.Fatalf("missing config source should become a check failure, got %#v", result)
	}

	installItems, visible := inventory.operationItems(planner.Operation{
		Kind:    planner.PackageInstall,
		Manager: "brew",
		Package: "neovim",
	})
	if !visible || !reflect.DeepEqual(installItems, []int{1}) {
		t.Fatalf("install mapping = %v visible=%v", installItems, visible)
	}
	observeItems, visible := inventory.operationItems(planner.Operation{
		Kind:    planner.PackageObserve,
		Manager: "brew",
		Package: "neovim",
	})
	if visible || !reflect.DeepEqual(observeItems, []int{1}) {
		t.Fatalf("observe mapping = %v visible=%v", observeItems, visible)
	}
	preHook := runner.hookOperations(cfg, app, "pre_install", "host")
	if len(preHook) != 1 {
		t.Fatalf("pre_install hook operations = %#v", preHook)
	}
	hookItems, visible := inventory.operationItems(preHook[0])
	if !visible || !reflect.DeepEqual(hookItems, []int{0}) {
		t.Fatalf("hook mapping = %v visible=%v", hookItems, visible)
	}
}

func TestEncryptedRuleDetailsListsFilesAndHonorsExcludes(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, ".configs", "nvim")
	for _, relative := range []string{"init.lua", filepath.Join("lua", "core.lua"), "cache.tmp"} {
		path := filepath.Join(source, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("ENC"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	registered := map[string]config.EncryptionFile{
		filepath.Join(source, "init.lua"):            {Path: filepath.Join(source, "init.lua")},
		filepath.Join(source, "lua", "core.lua"):     {Path: filepath.Join(source, "lua", "core.lua")},
		filepath.Join(source, "cache.tmp"):           {Path: filepath.Join(source, "cache.tmp")},
		filepath.Join(root, ".configs", "other.txt"): {Path: filepath.Join(root, ".configs", "other.txt")},
	}
	encrypted, files := encryptedRuleDetails(
		config.ConfigRule{Exclude: []string{"cache.tmp"}},
		source,
		registered,
	)
	if !encrypted {
		t.Fatal("directory with encrypted files was not marked encrypted")
	}
	if want := []string{"init.lua", "lua/core.lua"}; !reflect.DeepEqual(files, want) {
		t.Fatalf("encrypted files = %v, want %v", files, want)
	}

	plain, plainFiles := encryptedRuleDetails(config.ConfigRule{}, t.TempDir(), registered)
	if plain || len(plainFiles) != 0 {
		t.Fatalf("plain directory = encrypted:%v files:%v", plain, plainFiles)
	}
}

func TestDeployOperationDescriptionOmitsTemplateSuffix(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Root: root}
	app := &config.Application{Name: "example"}
	source := filepath.Join(root, ".configs", "example", "generated.conf.tmpl")
	target := filepath.Join(root, "Library", "Application Support", "example", "generated.conf")
	operation := deployOperation(
		cfg,
		app,
		0,
		config.ConfigRule{Source: ".configs/example/generated.conf.tmpl"},
		target,
		"host",
		nil,
	)
	if !operation.Template {
		t.Fatal("template source was not marked as a template")
	}
	want := fmt.Sprintf("Deploy %s -> %s", source, target)
	if operation.Description != want {
		t.Fatalf("description = %q, want %q", operation.Description, want)
	}
}

func TestBuildApplyDashboardInventoryMarksEncryptedCopyRules(t *testing.T) {
	root := t.TempDir()
	applicationsDir := filepath.Join(root, ".dotkit", "applications")
	if err := os.MkdirAll(applicationsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, ".configs", "dir")
	writeTestFile(t, filepath.Join(source, "secret"), "ENC", 0o644)
	cfg := &config.Config{
		Root: root,
		Project: config.Project{
			ApplicationsDir: applicationsDir,
			StateDir:        filepath.Join(root, ".dotkit", ".state"),
		},
		PackageManagers: config.PackageManagers{
			Strategy:  "priority",
			Platforms: map[string][]string{"linux": {"brew"}},
			Managers:  map[string]config.PackageManager{},
		},
		Config: config.DeploySettings{},
	}
	app := &config.Application{
		Name: "demo",
		Config: config.ConfigRules{
			{
				Source: ".configs/dir",
				Targets: map[string]string{
					"linux": filepath.Join(root, "targets", "dir"),
				},
			},
			{
				Source:  ".configs/dir/secret",
				Encrypt: true,
				Targets: map[string]string{
					"linux": filepath.Join(root, "targets", "dir", "secret"),
				},
			},
		},
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &App{
		Platform:   "linux",
		Facts:      map[string]string{"os": "linux"},
		PackageAPI: dashboardTestPackageAPI{},
	}
	inventory, _, err := runner.buildApplyDashboardInventory(
		cfg,
		store,
		&hostSelection{
			Applications: []*config.Application{app},
			Owner:        "host",
			Label:        "test",
		},
		nil,
		applyFlags{skipPackages: true},
	)
	if err != nil {
		t.Fatalf("build inventory: %v", err)
	}
	items := inventory.apps[0].Items
	if len(items) != 2 {
		t.Fatalf("config item count = %d, want 2", len(items))
	}
	if !items[0].Encrypted || !reflect.DeepEqual(items[0].EncryptedFiles, []string{"secret"}) {
		t.Fatalf("directory rule did not display its encrypted file: %#v", items[0])
	}
	if !items[1].Encrypted || !reflect.DeepEqual(items[1].EncryptedFiles, []string{"secret"}) {
		t.Fatalf("encrypted copy rule = %#v", items[1])
	}
}

func TestBuildApplyPlanReusesDashboardInspections(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX installed check script")
	}
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "checks.log")
	script := filepath.Join(t.TempDir(), "check.sh")
	writeTestFile(
		t,
		script,
		fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexit 1\n", logPath),
		0o755,
	)
	cfg := &config.Config{
		Root: root,
		Project: config.Project{
			StateDir: filepath.Join(root, ".dotkit", ".state"),
		},
		PackageManagers: config.PackageManagers{
			Strategy:  "priority",
			Platforms: map[string][]string{"linux": {"testmgr"}},
			Managers: map[string]config.PackageManager{
				"testmgr": {
					Executable: "testmgr",
					Commands: config.CommandMap{
						"installed": {script, "check", "$package"},
						"install":   {"install", "$package"},
					},
				},
			},
		},
	}
	app := &config.Application{
		Name: "demo",
		Packages: config.PackageList{
			{Manager: "testmgr", Package: "widget"},
		},
	}
	selection := &hostSelection{
		Applications: []*config.Application{app},
		Owner:        "host",
		Label:        "test",
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &App{
		Platform:   "linux",
		Facts:      map[string]string{"os": "linux"},
		PackageAPI: dashboardTestPackageAPI{},
	}
	inventory, inspections, err := runner.buildApplyDashboardInventory(
		cfg,
		store,
		selection,
		nil,
		applyFlags{skipConfig: true},
	)
	if err != nil {
		t.Fatalf("build inventory: %v", err)
	}
	indices, visible := inventory.operationItems(planner.Operation{
		Kind:    planner.PackageInstall,
		Manager: "testmgr",
		Package: "widget",
	})
	if !visible || len(indices) != 1 {
		t.Fatalf("package item mapping = %v visible=%v", indices, visible)
	}
	result := inventory.apps[0].Items[indices[0]].Check(context.Background())
	if result.Err != nil || result.State != tui.CheckPending {
		t.Fatalf("dashboard package check = %#v", result)
	}
	if got := strings.Count(string(mustRead(t, logPath)), "check widget"); got != 1 {
		t.Fatalf("initial check count = %d, want 1", got)
	}

	plan, err := runner.buildApplyPlanWithInspections(
		context.Background(),
		cfg,
		store,
		selection,
		false,
		true,
		inspections,
		nil,
	)
	if err != nil {
		t.Fatalf("build apply plan: %v", err)
	}
	if got := strings.Count(string(mustRead(t, logPath)), "check widget"); got != 1 {
		t.Fatalf("plan reused check count = %d, want 1", got)
	}
	if len(plan.Operations) != 1 || plan.Operations[0].Kind != planner.PackageInstall {
		t.Fatalf("apply operations = %#v", plan.Operations)
	}
}

func TestBuildUnapplyDashboardInventoryPreservesOperationMapping(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "targets", "config")
	cfg := &config.Config{
		Root: root,
		PackageManagers: config.PackageManagers{
			Strategy:  "priority",
			Platforms: map[string][]string{"linux": {"brew"}},
			Managers: map[string]config.PackageManager{
				"brew": {Executable: "brew"},
			},
		},
		Config: config.DeploySettings{},
	}
	app := &config.Application{
		Name: "nvim",
		Packages: config.PackageList{
			{Manager: "brew", Package: "neovim"},
		},
		Config: config.ConfigRules{
			{
				Source: ".configs/nvim/config",
				Targets: map[string]string{
					"linux": target,
				},
			},
		},
	}
	plan := &planner.Plan{Operations: []planner.Operation{
		{
			ID:        "pre-hook",
			Kind:      planner.Hook,
			App:       "nvim",
			HookPhase: "pre_uninstall",
			Hook:      &config.Hook{Run: "echo pre"},
		},
		{
			ID:     "restore",
			Kind:   planner.RestoreFile,
			App:    "nvim",
			Target: target,
			Source: ".configs/nvim/config",
		},
		{
			ID:      "uninstall",
			Kind:    planner.PackageUninstall,
			App:     "nvim",
			Manager: "brew",
			Package: "neovim",
		},
		{
			ID:        "post-hook",
			Kind:      planner.Hook,
			App:       "nvim",
			HookPhase: "post_uninstall",
			Hook:      &config.Hook{Run: "echo post"},
		},
	}}
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.Data.Files[target] = &state.FileRecord{
		Source:    filepath.Join(root, ".configs", "nvim", "config"),
		App:       "nvim",
		Encrypt:   true,
		Owners:    []string{"host"},
		Digest:    "digest",
		UpdatedAt: "now",
	}
	runner := &App{
		Platform:   "linux",
		PackageAPI: dashboardTestPackageAPI{},
	}
	inventory, err := runner.buildUnapplyDashboardInventory(
		cfg,
		store,
		&hostSelection{
			Applications: []*config.Application{app},
			Owner:        "host",
			Label:        "test",
		},
		plan,
		nil,
		false,
		false,
	)
	if err != nil {
		t.Fatalf("build unapply inventory: %v", err)
	}
	if len(inventory.apps) != 1 || len(inventory.apps[0].Items) != 4 {
		t.Fatalf("unapply apps = %#v", inventory.apps)
	}
	preHookItem := inventory.apps[0].Items[0]
	if preHookItem.Kind != tui.ItemHook ||
		preHookItem.Name != "pre_uninstall" ||
		preHookItem.Command != "echo pre" ||
		preHookItem.Labels.Pending != "Pending" {
		t.Fatalf("pre-uninstall hook item = %#v", preHookItem)
	}
	configItem := inventory.apps[0].Items[1]
	if configItem.Kind != tui.ItemConfig ||
		configItem.Template ||
		!configItem.Encrypted ||
		configItem.Labels.Pending != "Pending" {
		t.Fatalf("restore item = %#v", configItem)
	}
	packageItem := inventory.apps[0].Items[2]
	if packageItem.Kind != tui.ItemPackage ||
		packageItem.Name != "neovim" ||
		packageItem.Manager != "brew" ||
		packageItem.Labels.Pending != "Pending" {
		t.Fatalf("package item = %#v", packageItem)
	}
	postHookItem := inventory.apps[0].Items[3]
	if postHookItem.Kind != tui.ItemHook ||
		postHookItem.Name != "post_uninstall" ||
		postHookItem.Command != "echo post" {
		t.Fatalf("post-uninstall hook item = %#v", postHookItem)
	}
	if got := inventory.operationItem(plan.Operations[0]); got != 0 {
		t.Fatalf("pre-uninstall hook item index = %d, want 0", got)
	}
	if got := inventory.operationItem(plan.Operations[1]); got != 1 {
		t.Fatalf("restore item index = %d, want 1", got)
	}
	if got := inventory.operationItem(plan.Operations[2]); got != 2 {
		t.Fatalf("package item index = %d, want 2", got)
	}
	if got := inventory.operationItem(plan.Operations[3]); got != 3 {
		t.Fatalf("post-uninstall hook item index = %d, want 3", got)
	}
}

func TestUnapplyPackageReleaseReportsPreservedPackage(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.Data.Packages[state.PackageKey("brew", "neovim")] = &state.PackageRecord{
		Manager: "brew",
		Package: "neovim",
		Owners:  []string{"host", "other-host"},
	}
	operation := planner.Operation{
		ID:          "release",
		Kind:        planner.PackageRelease,
		App:         "nvim",
		Host:        "host",
		Manager:     "brew",
		Package:     "neovim",
		Description: "Release local management record for package neovim (brew); still referenced by another host or app, so it will not be uninstalled",
	}
	runner := &App{Platform: "linux"}
	inventory, err := runner.buildUnapplyDashboardInventory(
		&config.Config{},
		store,
		&hostSelection{Owner: "host"},
		&planner.Plan{Operations: []planner.Operation{operation}},
		nil,
		false,
		false,
	)
	if err != nil {
		t.Fatalf("build unapply inventory: %v", err)
	}
	if len(inventory.apps) != 1 || len(inventory.apps[0].Items) != 1 {
		t.Fatalf("unapply apps = %#v", inventory.apps)
	}
	item := inventory.apps[0].Items[0]
	if item.Labels.Ready != "Released" ||
		item.Labels.Pending != "Pending" ||
		item.Labels.Running != "Releasing" ||
		item.Labels.Failed != "Release failed" {
		t.Fatalf("package release labels = %#v", item.Labels)
	}
	if item.Note != "Still referenced by another host or app; keep installed and remove only the local management record" {
		t.Fatalf("package release note = %q", item.Note)
	}

	var output bytes.Buffer
	app := &App{}
	if err := app.executeUnapplyOperationWithIO(
		context.Background(),
		nil,
		store,
		operation,
		&output,
		&output,
		nil,
	); err != nil {
		t.Fatalf("execute package release: %v", err)
	}
	if got, want := output.String(), "→ "+operation.Description+"\n"; got != want {
		t.Fatalf("package release log = %q, want %q", got, want)
	}
	if got := store.Data.Packages[state.PackageKey("brew", "neovim")].Owners; !reflect.DeepEqual(got, []string{"other-host"}) {
		t.Fatalf("remaining package owners = %v", got)
	}
}

func TestBuildUnapplyDashboardInventoryShowsDeclarationsWithoutOperations(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "targets", "config")
	cfg := &config.Config{
		Root: root,
		PackageManagers: config.PackageManagers{
			Strategy:  "priority",
			Platforms: map[string][]string{"linux": {"brew"}},
			Managers: map[string]config.PackageManager{
				"brew": {Executable: "brew"},
			},
		},
		Config: config.DeploySettings{},
	}
	app := &config.Application{
		Name: "nvim",
		Packages: config.PackageList{
			{Manager: "brew", Package: "neovim"},
		},
		Config: config.ConfigRules{
			{
				Source: ".configs/nvim/config",
				Targets: map[string]string{
					"linux": target,
				},
			},
		},
	}
	runner := &App{
		Platform:   "linux",
		PackageAPI: dashboardTestPackageAPI{},
	}

	for _, testCase := range []struct {
		name       string
		otherOwner bool
		wantStatus string
	}{
		{name: "already restored or uninstalled", wantStatus: "Restored"},
		{name: "still managed elsewhere", otherOwner: true, wantStatus: "Kept"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if testCase.otherOwner {
				store.Data.Files[target] = &state.FileRecord{
					Owners: []string{"other-host"},
				}
				store.Data.Packages[state.PackageKey("brew", "neovim")] = &state.PackageRecord{
					Manager: "brew",
					Package: "neovim",
					Owners:  []string{"other-host"},
				}
			}
			inventory, err := runner.buildUnapplyDashboardInventory(
				cfg,
				store,
				&hostSelection{
					Applications: []*config.Application{app},
					Owner:        "host",
					Label:        "test",
				},
				&planner.Plan{},
				nil,
				false,
				false,
			)
			if err != nil {
				t.Fatalf("build unapply inventory: %v", err)
			}
			if len(inventory.apps) != 1 || len(inventory.apps[0].Items) != 2 {
				t.Fatalf("unapply declarations = %#v", inventory.apps)
			}
			configItem := inventory.apps[0].Items[0]
			if !configItem.InitiallyReady ||
				configItem.Labels.Ready != testCase.wantStatus ||
				configItem.Target != target {
				t.Fatalf("config placeholder = %#v", configItem)
			}
			packageItem := inventory.apps[0].Items[1]
			wantPackageStatus := "Uninstalled"
			if testCase.otherOwner {
				wantPackageStatus = "Kept"
			}
			if !packageItem.InitiallyReady ||
				packageItem.Labels.Ready != wantPackageStatus {
				t.Fatalf("package placeholder = %#v", packageItem)
			}
		})
	}
}

func TestBuildUnapplyDashboardInventoryMergesLeftoverIntoDeclaredApp(t *testing.T) {
	root := t.TempDir()
	declaredTarget := filepath.Join(root, "targets", "declared")
	leftoverTarget := filepath.Join(root, "targets", "leftover")
	cfg := &config.Config{
		Root:   root,
		Config: config.DeploySettings{},
	}
	app := &config.Application{
		Name: "nvim",
		Config: config.ConfigRules{
			{
				Source: ".configs/nvim/declared",
				Targets: map[string]string{
					"linux": declaredTarget,
				},
			},
		},
	}
	operation := planner.Operation{
		ID:     "restore-leftover",
		Kind:   planner.RestoreFile,
		App:    "nvim",
		Target: leftoverTarget,
		Source: ".configs/nvim/leftover",
	}
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &App{Platform: "linux"}
	inventory, err := runner.buildUnapplyDashboardInventory(
		cfg,
		store,
		&hostSelection{
			Applications: []*config.Application{app},
			Owner:        "host",
		},
		&planner.Plan{Operations: []planner.Operation{operation}},
		nil,
		true,
		false,
	)
	if err != nil {
		t.Fatalf("build unapply inventory: %v", err)
	}
	if len(inventory.apps) != 1 || len(inventory.apps[0].Items) != 2 {
		t.Fatalf("merged unapply apps = %#v", inventory.apps)
	}
	if got, _ := inventory.operationItems(operation); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("leftover operation items = %v, want [1]", got)
	}
}

func TestUnapplyDashboardShowsDeclarationsWhenPlanIsEmpty(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "targets", "config")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/config
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	hostPath := filepath.Join(root, ".dotkit", "hosts", "test.yaml")

	app := newTestApp(root, "")
	var gotApps []tui.PlanApp
	app.dashboard = func(
		ctx context.Context,
		options tui.DashboardOptions,
		apps []tui.PlanApp,
		executor tui.DashboardExecutor,
	) (tui.DashboardResult, error) {
		gotApps = apps
		return tui.DashboardResult{Status: tui.DashboardPreview}, nil
	}
	code := app.Run([]string{
		"unapply",
		"--root", root,
		"-f", hostPath,
		"--dry-run",
	})
	if code != 0 {
		t.Fatalf("unapply exited with %d", code)
	}
	if len(gotApps) != 1 || gotApps[0].Name != "app" || len(gotApps[0].Items) != 1 {
		t.Fatalf("unapply dashboard declarations = %#v", gotApps)
	}
	item := gotApps[0].Items[0]
	if !item.InitiallyReady || item.Labels.Ready != "Restored" || item.Target != target {
		t.Fatalf("unapply placeholder = %#v", item)
	}
}

func TestApplyDashboardReceivesDeclarationInventory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target", "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/config
      targets:
        linux: %q
  hooks:
    pre_install:
      - run: echo pre
    post_install:
      - run: echo post
`, target)
	root = createRepo(t, root, appYAML, "", "")
	hostPath := filepath.Join(root, ".dotkit", "hosts", "test.yaml")

	app := newTestApp(root, "")
	var gotApps []tui.PlanApp
	var gotOptions tui.DashboardOptions
	app.dashboard = func(
		ctx context.Context,
		options tui.DashboardOptions,
		apps []tui.PlanApp,
		executor tui.DashboardExecutor,
	) (tui.DashboardResult, error) {
		gotApps = apps
		gotOptions = options
		return tui.DashboardResult{Status: tui.DashboardPreview}, nil
	}
	code := app.Run([]string{
		"apply",
		"--root", root,
		"-f", hostPath,
		"--dry-run",
	})
	if code != 0 {
		t.Fatalf("apply exited with %d", code)
	}
	if !gotOptions.Preview || gotOptions.Title != "Apply status" {
		t.Fatalf("dashboard options = %#v", gotOptions)
	}
	if len(gotApps) != 1 || gotApps[0].Name != "app" || len(gotApps[0].Items) != 3 {
		t.Fatalf("dashboard declarations = %#v", gotApps)
	}
	preHook := gotApps[0].Items[0]
	if preHook.Kind != tui.ItemHook || preHook.Name != "pre_install" || preHook.Command != "echo pre" {
		t.Fatalf("dashboard pre-install hook = %#v", preHook)
	}
	item := gotApps[0].Items[1]
	if item.Kind != tui.ItemConfig || item.Target != target || item.Check == nil {
		t.Fatalf("dashboard config item = %#v", item)
	}
	postHook := gotApps[0].Items[2]
	if postHook.Kind != tui.ItemHook || postHook.Name != "post_install" || postHook.Command != "echo post" {
		t.Fatalf("dashboard post-install hook = %#v", postHook)
	}
}
