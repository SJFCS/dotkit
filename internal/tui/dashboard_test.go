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
				{Kind: ItemConfig, Name: "~/.config/nvim", Check: pendingCheck()},
				{Kind: ItemConfig, Name: "~/.config/nvim/init.lua", Template: true, Encrypted: true, Check: pendingCheck()},
			},
		},
		{
			Name: "zsh",
			Items: []PlanItem{
				{Kind: ItemConfig, Name: "~/.zshrc", Check: pendingCheck()},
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
	spinnerGlyph := ansi.Strip(model.spinner.View())
	for _, want := range []string{
		"▸ " + spinnerGlyph + " nvim",
		"Packages …/2",
		"Configs …/2",
		"▸ " + spinnerGlyph + " zsh",
	} {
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
	if got := len(model.buildRows()); got != 6 || model.expandedApps[1] {
		t.Fatalf("space expanded unrelated apps: rows=%d expanded=%v", got, model.expandedApps)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if got := len(model.buildRows()); got != 2 {
		t.Fatalf("second space did not collapse nvim: rows=%d", got)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if got := len(model.buildRows()); got != 2 || model.cursor != 0 {
		t.Fatalf("space on child did not collapse and focus nvim: rows=%d cursor=%d", got, model.cursor)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	model.moveSelection(5)
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if got := len(model.buildRows()); got != 7 || !model.expandedApps[0] {
		t.Fatalf("space on zsh changed nvim: rows=%d expanded=%v", got, model.expandedApps)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if got := len(model.buildRows()); got != 6 || !model.expandedApps[0] || model.expandedApps[1] {
		t.Fatalf("second space on zsh did not collapse only zsh: rows=%d expanded=%v", got, model.expandedApps)
	}
}

func TestConfigMetadataLabelsFileTypes(t *testing.T) {
	if got := (PlanItem{Kind: ItemConfig}).metaLabel(); got != "file" {
		t.Fatalf("regular config type = %q, want file", got)
	}
	if got := (PlanItem{Kind: ItemConfig, Template: true}).metaLabel(); got != "template" {
		t.Fatalf("template config type = %q, want template", got)
	}
	if got := (PlanItem{Kind: ItemConfig, Encrypted: true}).metaLabel(); got != "encrypt" {
		t.Fatalf("encrypted config type = %q, want encrypt", got)
	}
	if got := (PlanItem{Kind: ItemConfig, Template: true, Encrypted: true}).metaLabel(); got != "encrypt" {
		t.Fatalf("encrypted template config type = %q, want encrypt", got)
	}
}

func TestDashboardRendersHooksInsideExpandedApp(t *testing.T) {
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemHook, Name: "pre_install", Command: "echo pre"},
			{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
			{Kind: ItemConfig, Target: "~/.config/nvim", Check: readyCheck()},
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
	if !strings.Contains(view, "Command  echo pre") {
		t.Fatalf("hook command is not compactly aligned:\n%s", view)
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
			{Kind: ItemConfig, Name: "~/.config/nvim", Check: readyCheck()},
			{Kind: ItemConfig, Name: "~/.config/nvim/init.lua", Template: true, Encrypted: true, Check: pendingCheck()},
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
	expandAllForTest(model)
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

func TestDashboardRendersAlignedColumnsAndFileTypes(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	initPath := filepath.Join(home, ".config", "nvim", "init.lua")
	plainPath := filepath.Join(home, ".config", "example", "settings.conf")
	tokenPath := filepath.Join(home, ".config", "example", "token")
	secretTemplatePath := filepath.Join(home, ".config", "example", "secret.tmpl")
	displayRoot := "~" + string(filepath.Separator) + filepath.Join(".config", "nvim")
	displayInit := filepath.Join(displayRoot, "init.lua")
	apps := []PlanApp{{
		Name: "nvim",
		Items: []PlanItem{
			{Kind: ItemPackage, Name: "neovim", Manager: "brew", Check: readyCheck()},
			{Kind: ItemConfig, Target: filepath.Join(home, ".config", "nvim"), Check: readyCheck()},
			{Kind: ItemConfig, Target: initPath, Template: true, Check: pendingCheck()},
			{Kind: ItemConfig, Target: plainPath, Check: readyCheck()},
			{Kind: ItemConfig, Target: tokenPath, Encrypted: true, Check: pendingCheck()},
			{Kind: ItemConfig, Target: secretTemplatePath, Template: true, Encrypted: true, Check: pendingCheck()},
		},
	}}
	model := newDashboardModel(DashboardOptions{}, apps, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()
	model.Update(itemCheckDoneMsg{item: 0, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 1, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 2, result: CheckResult{State: CheckPending}})
	model.Update(itemCheckDoneMsg{item: 3, result: CheckResult{State: CheckReady}})
	model.Update(itemCheckDoneMsg{item: 4, result: CheckResult{State: CheckPending}})
	model.Update(itemCheckDoneMsg{item: 5, result: CheckResult{State: CheckPending}})
	expandAllForTest(model)

	view := ansi.Strip(model.View())
	for _, want := range []string{
		displayInit,
		"file",
		"template",
		"encrypt",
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
	if strings.Contains(view, "\uf15c") || strings.Contains(view, "\uf13e") {
		t.Fatalf("config types still use glyphs:\n%s", view)
	}

	packageLine := lineContaining(view, "neovim")
	if !orderedIndexes(packageLine, "neovim", "brew", "Installed") {
		t.Fatalf("package columns are not ordered name/manager/state: %q", packageLine)
	}
	templateLine := lineContaining(view, "init.lua")
	if !orderedIndexes(templateLine, "init.lua", "template", "Pending") {
		t.Fatalf("template row columns are not ordered: %q", templateLine)
	}
	plainLine := lineContaining(view, "settings.conf")
	if !orderedIndexes(plainLine, "settings.conf", "file", "Synced") {
		t.Fatalf("file row columns are not ordered: %q", plainLine)
	}
	encryptLine := lineContaining(view, "token")
	if !orderedIndexes(encryptLine, "token", "encrypt", "Pending") {
		t.Fatalf("encrypted row columns are not ordered: %q", encryptLine)
	}
	encryptedTemplateLine := lineContaining(view, "secret.tmpl")
	if !orderedIndexes(encryptedTemplateLine, "secret.tmpl", "encrypt", "Pending") {
		t.Fatalf("encrypted template row columns are not ordered: %q", encryptedTemplateLine)
	}

	rows := []struct {
		line  string
		kind  string
		state string
	}{
		{line: packageLine, kind: "brew", state: "Installed"},
		{line: templateLine, kind: "template", state: "Pending"},
		{line: plainLine, kind: "file", state: "Synced"},
		{line: encryptLine, kind: "encrypt", state: "Pending"},
		{line: encryptedTemplateLine, kind: "encrypt", state: "Pending"},
	}
	for _, row := range rows {
		if row.line == "" {
			t.Fatal("missing rendered row")
		}
		if got := columnOf(row.line, row.kind); got != columnOf(rows[0].line, rows[0].kind) {
			t.Fatalf("type column is not aligned for %q at %d", row.line, got)
		}
		if got := columnOf(row.line, row.state); got != columnOf(rows[0].line, rows[0].state) {
			t.Fatalf("state column is not aligned for %q at %d", row.line, got)
		}
	}
}

func TestDashboardDetailOrdersEncryptionPermissionsAndPaths(t *testing.T) {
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
			Template:       true,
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
	expandAllForTest(model)
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})

	view := ansi.Strip(model.View())
	for _, want := range []string{
		"Config · " + displayTarget,
		source,
		target,
		"cache, tmp",
		"0640",
		"Encrypted",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("detail view does not contain %q:\n%s", want, view)
		}
	}
	if !strings.Contains(view, "Source  "+source) || strings.Contains(view, "Source path") {
		t.Fatalf("detail view did not merge source paths:\n%s", view)
	}
	if strings.Contains(view, "Encrypted files") {
		t.Fatalf("detail view should not list encrypted files as a separate field:\n%s", view)
	}
	ordered := []string{
		"Template  ",
		"Encrypted  ",
		"Permissions  ",
		"Excludes  ",
		"Note  ",
		"Source  ",
		"Target  ",
	}
	previous := -1
	for _, label := range ordered {
		index := strings.Index(view, label)
		if index < 0 || index <= previous {
			t.Fatalf("detail fields are not ordered %v:\n%s", ordered, view)
		}
		previous = index
	}
	templateLine := lineContaining(view, "Template")
	if !strings.Contains(templateLine, "Yes") {
		t.Fatalf("template detail is missing: %q", templateLine)
	}
	encryptedLine := lineContaining(view, "Encrypted")
	if !strings.Contains(encryptedLine, "Yes") {
		t.Fatalf("encrypted detail is missing: %q", encryptedLine)
	}
}

func TestDashboardDetailScrollbarTracksViewportOffset(t *testing.T) {
	target := "/Users/admin/.config/example/config"
	source := "/Users/admin/.dotfile/.configs/example/config"
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name: "example",
		Items: []PlanItem{{
			Kind:           ItemConfig,
			Target:         target,
			SourcePath:     source,
			Encrypted:      true,
			EncryptedFiles: []string{"secrets/one", "secrets/two", "secrets/three", "secrets/four"},
			Permissions:    "0640",
			Note:           "A long detail value that needs more lines than the panel can show.",
		}},
	}}, nil)
	model.width = 56
	model.height = 18
	model.recalcLayout()
	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if model.viewport.TotalLineCount() <= model.detailBody {
		t.Fatalf("detail content does not overflow: lines=%d body=%d", model.viewport.TotalLineCount(), model.detailBody)
	}

	view := ansi.Strip(model.View())
	if !strings.Contains(view, dashboardScrollThumb) {
		t.Fatalf("detail view does not show a scrollbar thumb:\n%s", view)
	}
	if !strings.Contains(view, "● Apps") || !strings.Contains(view, "○ Details") {
		t.Fatalf("initial active pane is not visible:\n%s", view)
	}
	barText := func() []string {
		result := make([]string, 0, model.detailBody)
		for _, line := range model.detailScrollbar() {
			result = append(result, ansi.Strip(line))
		}
		return result
	}
	before := barText()
	cursor := model.cursor
	model.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	if model.activePane != paneDetails {
		t.Fatal("Tab did not activate Details")
	}
	focusedView := ansi.Strip(model.View())
	if !strings.Contains(focusedView, "○ Apps") || !strings.Contains(focusedView, "● Details") {
		t.Fatalf("active Details pane is not visible:\n%s", focusedView)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if model.viewport.YOffset == 0 || model.cursor != cursor {
		t.Fatalf("Down did not scroll only Details: offset=%d cursor=%d", model.viewport.YOffset, model.cursor)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	after := barText()
	if reflect.DeepEqual(before, after) {
		t.Fatalf("scrollbar did not track the viewport offset: %v", after)
	}

	model.viewport.GotoTop()
	model.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonWheelDown,
	})
	if model.viewport.YOffset == 0 {
		t.Fatal("mouse wheel did not scroll detail content")
	}
	model.Update(tea.MouseMsg{
		X:      4,
		Y:      3,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if model.activePane != paneList {
		t.Fatal("clicking Apps did not activate the list")
	}
	model.Update(tea.MouseMsg{
		X:      4,
		Y:      2 + model.listHeight + 1,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if model.activePane != paneDetails {
		t.Fatal("clicking Details did not activate the detail pane")
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	model.handleKey(tea.KeyMsg{Type: tea.KeyUp})
	if model.activePane != paneList || model.cursor != cursor-1 {
		t.Fatalf("Up after Tab did not activate and move the list: pane=%v cursor=%d", model.activePane, model.cursor)
	}
}

func TestDashboardKeepsNativeMouseToggleAsFallback(t *testing.T) {
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name:  "example",
		Items: []PlanItem{{Kind: ItemPackage, Name: "example", Manager: "brew"}},
	}}, nil)
	if !model.mouseEnabled {
		t.Fatal("dashboard did not start with mouse capture enabled")
	}
	for _, hint := range model.footerHints() {
		if hint.Key == "v" {
			t.Fatalf("footer still requires v for text selection: %#v", model.footerHints())
		}
	}

	_, release := model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")})
	if model.mouseEnabled || release == nil {
		t.Fatal("v did not release mouse capture for native text selection")
	}
	_, capture := model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")})
	if !model.mouseEnabled || capture == nil {
		t.Fatal("second v did not restore mouse capture")
	}
}

func TestDashboardRestoresMouseAfterInteractiveCommand(t *testing.T) {
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name:  "example",
		Items: []PlanItem{{Kind: ItemPackage, Name: "example", Manager: "brew"}},
	}}, nil)

	_, command := model.Update(interactiveFinishedMsg{})
	if command == nil {
		t.Fatal("interactive command completion did not restore mouse capture")
	}
	if got, want := reflect.TypeOf(command()), reflect.TypeOf(tea.EnableMouseCellMotion()); got != want {
		t.Fatalf("restore mouse message = %v, want %v", got, want)
	}

	model.mouseEnabled = false
	_, command = model.Update(interactiveFinishedMsg{})
	if command != nil {
		t.Fatal("interactive command re-enabled mouse capture after the user disabled it")
	}
}

func TestDashboardDoesNotExpandRunningItem(t *testing.T) {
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
	if model.expandedApps[0] {
		t.Fatal("running item expanded its app")
	}
	spinnerGlyph := ansi.Strip(model.spinner.View())
	if view := ansi.Strip(model.View()); !strings.Contains(view, "▸ "+spinnerGlyph+" nvim") {
		t.Fatalf("running app row does not show spinner after the expand glyph:\n%s", view)
	}
	if row, ok := model.selectedRow(); !ok || row.kind != rowApp {
		t.Fatalf("selected row = %#v, want app row", row)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	model.selectItem(0)
	if !model.expandedApps[0] || model.selectedItem() != 0 {
		t.Fatalf(
			"manual expansion state = %v, selected item = %d",
			model.expandedApps,
			model.selectedItem(),
		)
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
	if !model.expandedApps[0] {
		t.Fatal("user-expanded app was collapsed after execution")
	}
	if view := ansi.Strip(model.View()); strings.Contains(view, "▾ "+spinnerGlyph+" nvim") {
		t.Fatalf("completed app row still shows a spinner:\n%s", view)
	}
}

func TestDashboardPreservesExpansionDuringExecution(t *testing.T) {
	apps := []PlanApp{
		{
			Name:  "nvim",
			Items: []PlanItem{{Kind: ItemPackage, Name: "neovim", Manager: "brew"}},
		},
		{
			Name:  "zsh",
			Items: []PlanItem{{Kind: ItemConfig, Name: "~/.zshrc"}},
		},
	}
	model := newDashboardModel(DashboardOptions{}, apps, nil)
	model.width = 120
	model.height = 32
	model.recalcLayout()
	model.moveSelection(1)
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	model.moveSelection(-1)
	model.phase = dashboardRunning
	model.recalcLayout()
	model.Update(itemStateMsg{item: 0, state: ItemRunning})
	if model.expandedApps[0] || !model.expandedApps[1] {
		t.Fatalf("expanded apps during execution = %v, want only zsh", model.expandedApps)
	}

	model.Update(execFinishedMsg{})
	if model.expandedApps[0] {
		t.Fatal("collapsed app expanded after execution")
	}
	if !model.expandedApps[1] {
		t.Fatal("user-expanded app collapsed after execution")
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
	expandAllForTest(model)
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
	for _, want := range []string{"tab", "Details", "enter", "Run", "esc/q", "Cancel"} {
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

func columnOf(line, value string) int {
	index := strings.Index(line, value)
	if index < 0 {
		return -1
	}
	return ansi.StringWidth(line[:index])
}

func expandAllForTest(model *dashboardModel) {
	for appIndex := range model.apps {
		model.expandedApps[appIndex] = true
	}
	model.refreshDetailContent()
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
