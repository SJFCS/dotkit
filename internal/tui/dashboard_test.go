package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestDashboardStartsCollapsedAndUsesDeclarationOrder(t *testing.T) {
	apps := []PlanApp{
		{
			Name: "nvim",
			Items: []PlanItem{
				{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
				{Kind: ItemPackage, Name: "fd", Manager: "brew", Check: pendingCheck()},
				{Kind: ItemConfig, Name: "~/.config/nvim", Mode: "symlink", Check: pendingCheck()},
				{Kind: ItemConfig, Name: "~/.config/nvim/init.lua", Mode: "copy", Encrypted: true, Check: pendingCheck()},
			},
		},
		{
			Name: "zsh",
			Items: []PlanItem{
				{Kind: ItemConfig, Name: "~/.zshrc", Mode: "copy", Check: pendingCheck()},
			},
		},
	}
	model := newDashboardModel(DashboardOptions{Title: "Apply status"}, apps, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()

	if got, want := rowLabels(model), []string{"app:nvim", "app:zsh"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("collapsed rows = %v, want %v", got, want)
	}
	view := ansi.Strip(model.View())
	for _, want := range []string{"▸ nvim", "Packages …/2", "Configs …/2", "▸ zsh"} {
		if !strings.Contains(view, want) {
			t.Fatalf("collapsed view does not contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "init.lua") {
		t.Fatalf("collapsed view unexpectedly rendered child rows:\n%s", view)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	if got, want := rowLabels(model), []string{
		"app:nvim",
		"item:neovim",
		"item:fd",
		"item:~/.config/nvim",
		"item:~/.config/nvim/init.lua",
		"app:zsh",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded rows = %v, want %v", got, want)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model.handleKey(tea.KeyMsg{Type: tea.KeyLeft})
	if !reflect.DeepEqual(rowLabels(model), []string{"app:nvim", "app:zsh"}) {
		t.Fatalf("left did not collapse current app: %v", rowLabels(model))
	}
	if model.cursor != 0 {
		t.Fatalf("cursor = %d, want focused app row 0", model.cursor)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if got := len(model.buildRows()); got != 7 {
		t.Fatalf("space expanded rows = %d, want 7", got)
	}
}

func TestDashboardRendersHooksInsideExpandedApp(t *testing.T) {
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemHook, Name: "pre_install", Command: "echo pre"},
			{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
			{Kind: ItemConfig, Target: "~/.config/nvim", Mode: "symlink", Check: readyCheck()},
		},
	}}
	model := newDashboardModel(DashboardOptions{Title: "Apply status"}, apps, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()

	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	if got, want := rowLabels(model), []string{
		"app:nvim",
		"item:pre_install",
		"item:neovim",
		"item:~/.config/nvim",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded rows = %v, want %v", got, want)
	}
	view := ansi.Strip(model.View())
	for _, want := range []string{"pre_install", "Hook", "Pending", "Packages …/1", "Configs …/1"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expanded view does not contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Packages …/2") || strings.Contains(view, "Configs …/2") {
		t.Fatalf("hook was counted as package or config:\n%s", view)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model.states[0] = ItemReady
	model.refreshDetailContent()
	view = ansi.Strip(model.View())
	for _, want := range []string{"Hook · pre_install", "Command", "echo pre", "Executed"} {
		if !strings.Contains(view, want) {
			t.Fatalf("hook detail does not contain %q:\n%s", want, view)
		}
	}
}

func TestDashboardUsesRecordedHookStateAsInitialStatus(t *testing.T) {
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemHook, Name: "pre_install", InitiallyReady: true},
			{Kind: ItemHook, Name: "post_install"},
		},
	}}
	model := newDashboardModel(DashboardOptions{Title: "Apply status"}, apps, nil)
	if model.states[0] != ItemReady {
		t.Fatalf("recorded hook state = %v, want ready", model.states[0])
	}
	if model.states[1] != ItemPending {
		t.Fatalf("unrecorded hook state = %v, want pending", model.states[1])
	}
}

func TestDashboardChecksUpdateCountsAndGateExecution(t *testing.T) {
	started := false
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
			{Kind: ItemPackage, Name: "fd", Manager: "brew", Check: pendingCheck()},
			{Kind: ItemConfig, Name: "~/.config/nvim", Mode: "symlink", Check: readyCheck()},
			{Kind: ItemConfig, Name: "~/.config/nvim/init.lua", Mode: "copy", Encrypted: true, Check: pendingCheck()},
		},
	}}
	model := newDashboardModel(DashboardOptions{Title: "Apply status"}, apps, func(
		ctx context.Context,
		api DashboardExecAPI,
	) error {
		started = true
		return nil
	})
	model.width = 120
	model.height = 32
	model.recalcLayout()

	model.Update(itemCheckDoneMsg{item: 0, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 1, result: CheckResult{State: CheckPending}})
	model.Update(itemCheckDoneMsg{item: 2, result: CheckResult{State: CheckReady}})
	if model.checksDone {
		t.Fatal("dashboard reported checks done before the last result")
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if model.phase != dashboardReview || started {
		t.Fatalf("enter before checks finished changed phase=%v started=%v", model.phase, started)
	}
	view := ansi.Strip(model.View())
	if !strings.Contains(view, "Packages 1/2") || !strings.Contains(view, "Configs …/2") {
		t.Fatalf("partially checked summary exposed misleading counts:\n%s", view)
	}

	model.Update(itemCheckDoneMsg{item: 3, result: CheckResult{State: CheckPending}})
	if !model.checksDone {
		t.Fatal("dashboard did not mark checks done after the final result")
	}
	model.expandAll()
	view = ansi.Strip(model.View())
	for _, want := range []string{
		"Packages 1/2",
		"Configs 1/2",
		"● Installed",
		"○ Not installed",
		"● Synced",
		"○ Pending",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("completed view does not contain %q:\n%s", want, view)
		}
	}
	for _, forbidden := range []string{"PackageRef", "brew:neovim", "package_observe"} {
		if strings.Contains(view, forbidden) {
			t.Fatalf("view contains internal term %q:\n%s", forbidden, view)
		}
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if model.phase != dashboardRunning {
		t.Fatalf("enter after checks changed phase to %v, want running", model.phase)
	}
}

func TestDashboardAutoStartWaitsForDetection(t *testing.T) {
	model := newDashboardModel(DashboardOptions{AutoStart: true}, []PlanApp{{
		Name:  "nvim",
		Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()}},
	}}, nil)
	if model.phase != dashboardReview || model.checksDone || !model.autoStartPending {
		t.Fatalf(
			"initial auto-start state = phase:%v done:%v pending:%v",
			model.phase,
			model.checksDone,
			model.autoStartPending,
		)
	}

	model.Update(itemCheckDoneMsg{item: 0, result: CheckResult{State: CheckReady}})
	if model.phase != dashboardRunning {
		t.Fatalf("phase = %v after checks, want running", model.phase)
	}
	if model.autoStartPending {
		t.Fatal("auto-start remained pending after checks completed")
	}
}

func TestDashboardPreviewFinishesAfterDetection(t *testing.T) {
	model := newDashboardModel(DashboardOptions{Preview: true}, []PlanApp{{
		Name:  "nvim",
		Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()}},
	}}, nil)
	_, command := model.Update(itemCheckDoneMsg{item: 0, result: CheckResult{State: CheckReady}})
	if !model.checksDone || model.result.Status != DashboardPreview {
		t.Fatalf(
			"preview state = checksDone:%v status:%v",
			model.checksDone,
			model.result.Status,
		)
	}
	if command == nil {
		t.Fatal("preview did not schedule exit after detection")
	}
	if _, ok := command().(tea.QuitMsg); !ok {
		t.Fatal("preview exit command did not return tea.QuitMsg")
	}
}

func TestDashboardRendersDeclaredColumnsAndLock(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	initPath := filepath.Join(home, ".config", "nvim", "init.lua")
	displayRoot := "~" + string(filepath.Separator) + filepath.Join(".config", "nvim")
	displayInit := filepath.Join(displayRoot, "init.lua")
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
			{Kind: ItemConfig, Target: filepath.Join(home, ".config", "nvim"), Mode: "symlink", Check: readyCheck()},
			{Kind: ItemConfig, Target: initPath, Mode: "copy", Encrypted: true, Check: pendingCheck()},
		},
	}}
	model := newDashboardModel(DashboardOptions{}, apps, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()
	model.Update(itemCheckDoneMsg{item: 0, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 1, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 2, result: CheckResult{State: CheckPending}})
	model.expandAll()

	view := ansi.Strip(model.View())
	for _, want := range []string{
		displayInit,
		"copy",
		dashboardLockGlyph,
		"○ Pending",
		"neovim",
		"brew",
		"● Installed",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("view does not contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "brew:neovim") {
		t.Fatalf("manager was rendered as a package prefix:\n%s", view)
	}
	if count := strings.Count(view, dashboardLockGlyph); count != 1 {
		t.Fatalf("encrypted lock count = %d, want 1:\n%s", count, view)
	}

	packageLine := lineContaining(view, "neovim")
	if !orderedIndexes(packageLine, "neovim", "brew", "Installed") {
		t.Fatalf("package columns are not ordered name/manager/state: %q", packageLine)
	}
	configLine := lineContaining(view, "init.lua")
	if !orderedIndexes(configLine, "init.lua", "copy", dashboardLockGlyph, "Pending") {
		t.Fatalf("config columns are not ordered path/mode/encrypted/state: %q", configLine)
	}
	if strings.Contains(configLine, "copy "+dashboardLockGlyph) {
		t.Fatalf("encryption lock is still attached to the mode cell: %q", configLine)
	}
}

func TestDashboardDetailShowsSourcePathsAndEncryptedFiles(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	source := filepath.Join(home, "repo", ".configs", "nvim")
	target := filepath.Join(home, ".config", "nvim")
	displayTarget := "~" + string(filepath.Separator) + filepath.Join(".config", "nvim")
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{{
			Kind:           ItemConfig,
			Target:         target,
			Mode:           "copy",
			Encrypted:      true,
			EncryptedFiles: []string{"init.lua", "secrets/token"},
			Source:         ".configs/nvim",
			SourcePath:     source,
			Excludes:       []string{"cache", "tmp"},
			Permissions:    "0640",
			Note:           "Directory config",
		}},
	}}
	model := newDashboardModel(DashboardOptions{}, apps, nil)
	model.width = 300
	model.height = 60
	model.recalcLayout()
	model.expandAll()
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})

	view := ansi.Strip(model.View())
	for _, want := range []string{
		"Config · " + displayTarget,
		".configs/nvim",
		source,
		target,
		"init.lua, secrets/token",
		"cache, tmp",
		"0640",
		"Encrypted",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("detail view does not contain %q:\n%s", want, view)
		}
	}
	modeLine := lineContaining(view, "Mode")
	if !strings.Contains(modeLine, "copy") || strings.Contains(modeLine, dashboardLockGlyph) {
		t.Fatalf("mode detail should not contain the encryption lock: %q", modeLine)
	}
	encryptedLine := lineContaining(view, "Encrypted")
	if !strings.Contains(encryptedLine, "Yes") || strings.Contains(encryptedLine, dashboardLockGlyph) {
		t.Fatalf("encrypted detail should show text without the task lock marker: %q", encryptedLine)
	}
	if count := strings.Count(view, dashboardLockGlyph); count != 1 {
		t.Fatalf("encryption lock should only appear in the task row, count = %d:\n%s", count, view)
	}
}

func TestDashboardShowsLogsForRunningItem(t *testing.T) {
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name:  "nvim",
		Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew"}},
	}}, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()
	model.phase = dashboardRunning
	model.recalcLayout()
	model.Update(itemStateMsg{item: 0, state: ItemRunning})
	model.Update(logLineMsg{item: 0, line: "Installing neovim"})
	if model.selectedItem() != 0 {
		t.Fatalf("running item selection = %d, want 0", model.selectedItem())
	}

	view := ansi.Strip(model.View())
	for _, want := range []string{"Log · neovim", "Installing", "Installing neovim"} {
		if !strings.Contains(view, want) {
			t.Fatalf("running view does not contain %q:\n%s", want, view)
		}
	}
	model.Update(execFinishedMsg{})
	if model.states[0] != ItemReady || model.result.Status != DashboardSuccess {
		t.Fatalf(
			"successful execution left state=%v result=%v",
			model.states[0],
			model.result.Status,
		)
	}
}

func TestDashboardShowsCheckFailure(t *testing.T) {
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name:  "nvim",
		Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()}},
	}}, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()
	model.Update(itemCheckDoneMsg{
		item:   0,
		result: CheckResult{Err: errors.New("installed command exited with code 2")},
	})
	model.expandAll()
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})

	view := ansi.Strip(model.View())
	for _, want := range []string{"✕ Check failed", "installed command exited with code 2"} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed check view does not contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "…/1") {
		t.Fatalf("finished failed check still shows checking summary:\n%s", view)
	}
}

func TestDashboardFooterKeepsPrimaryActionsAtEightyColumns(t *testing.T) {
	model := newDashboardModel(DashboardOptions{Title: "Apply status"}, []PlanApp{{
		Name:  "demo",
		Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew"}},
	}}, nil)
	model.width = 80
	model.height = 24
	model.recalcLayout()
	lines := strings.Split(ansi.Strip(model.View()), "\n")
	footer := lines[len(lines)-1]
	for _, want := range []string{"PgDn", "Details", "enter", "Run", "esc/q", "Cancel"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("80-column footer lost %q: %q", want, footer)
		}
	}
	if strings.Contains(footer, "…") {
		t.Fatalf("80-column footer was truncated: %q", footer)
	}
}

func TestTruncateDashboardPathPreservesBasename(t *testing.T) {
	got := truncateDashboardPath("/Users/admin/.dotfile/.configs/nvim/init.lua", 28)
	if !strings.HasSuffix(got, "/init.lua") || !strings.Contains(got, "…") {
		t.Fatalf("truncated path = %q", got)
	}
	if ansi.StringWidth(got) > 28 {
		t.Fatalf("truncated path width = %d, want <= 28: %q", ansi.StringWidth(got), got)
	}
}

func readyCheck() ItemCheck {
	return func(context.Context) CheckResult {
		return CheckResult{State: CheckReady}
	}
}

func pendingCheck() ItemCheck {
	return func(context.Context) CheckResult {
		return CheckResult{State: CheckPending}
	}
}

func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Fatalf("test home = %q, %v, want %q", got, err, home)
	}
}

func lineContaining(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func orderedIndexes(text string, values ...string) bool {
	previous := -1
	for _, value := range values {
		index := strings.Index(text, value)
		if index < 0 || index <= previous {
			return false
		}
		previous = index
	}
	return true
}

func rowLabels(model *dashboardModel) []string {
	rows := model.buildRows()
	result := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.kind == rowApp {
			result = append(result, "app:"+model.apps[row.app].Name)
			continue
		}
		result = append(result, "item:"+model.items[row.item].displayName())
	}
	return result
}
