package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestDashboardDoubleClickCopiesTextWithoutToggle(t *testing.T) {
	source := "/Users/admin/.dotfile/.configs/example/secrets/token"
	target := "/Users/admin/Library/Application Support/example/secrets/token"
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name: "example",
		Items: []PlanItem{{
			Kind:        ItemConfig,
			Target:      target,
			SourcePath:  source,
			Encrypted:   true,
			Permissions: "0600",
		}},
	}}, nil)
	model.width = 180
	model.height = 50
	model.recalcLayout()
	expandAllForTest(model)
	model.cursor = 1
	model.refreshDetailContent()

	lineIndex := -1
	for index, line := range model.detailPlainLines {
		if strings.Contains(line, source) {
			lineIndex = index
			break
		}
	}
	if lineIndex < 0 {
		t.Fatalf("source path missing from details: %#v", model.detailPlainLines)
	}
	line := model.detailPlainLines[lineIndex]
	pathOffset := strings.Index(line, source)
	cell := ansi.StringWidth(line[:pathOffset]) + 8
	x := 2 + cell
	y := 4 + model.listHeight + lineIndex - model.viewport.YOffset

	now := time.Unix(100, 0)
	model.clock = func() time.Time { return now }
	var copied []string
	model.copyText = func(text string) {
		copied = append(copied, text)
	}

	press := tea.MouseMsg{
		X:      x,
		Y:      y,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	}
	release := tea.MouseMsg{
		X:      x,
		Y:      y,
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
	}
	if _, cmd := model.Update(press); cmd != nil {
		t.Fatal("first click unexpectedly copied text")
	}
	model.Update(release)
	_, cmd := model.Update(press)
	if cmd == nil {
		t.Fatal("double-click did not schedule a copy")
	}
	cmd()
	if len(copied) != 1 || copied[0] != source {
		t.Fatalf("double-click copied %q, want %q", copied, source)
	}
	if !model.mouseEnabled {
		t.Fatal("double-click should not require releasing mouse capture")
	}
	if !strings.Contains(model.View(), "\x1b[7m") {
		t.Fatal("selected text is not highlighted")
	}
}

func TestDashboardDragCopiesSelectedText(t *testing.T) {
	source := "/Users/admin/.dotfile/.configs/example/secrets/token"
	model := newDashboardModel(DashboardOptions{}, []PlanApp{{
		Name: "example",
		Items: []PlanItem{{
			Kind:       ItemConfig,
			Target:     "/Users/admin/.config/example/secrets/token",
			SourcePath: source,
			Encrypted:  true,
		}},
	}}, nil)
	model.width = 180
	model.height = 50
	model.recalcLayout()
	expandAllForTest(model)
	model.cursor = 1
	model.refreshDetailContent()

	lineIndex := -1
	for index, line := range model.detailPlainLines {
		if strings.Contains(line, source) {
			lineIndex = index
			break
		}
	}
	if lineIndex < 0 {
		t.Fatalf("source path missing from details: %#v", model.detailPlainLines)
	}
	line := model.detailPlainLines[lineIndex]
	pathOffset := strings.Index(line, source)
	pathStartCell := ansi.StringWidth(line[:pathOffset])
	pathEndCell := pathStartCell + ansi.StringWidth(source) - 1
	y := 4 + model.listHeight + lineIndex - model.viewport.YOffset

	var copied string
	model.copyText = func(text string) {
		copied = text
	}
	model.Update(tea.MouseMsg{
		X:      2 + pathStartCell,
		Y:      y,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	model.Update(tea.MouseMsg{
		X:      2 + pathEndCell,
		Y:      y,
		Action: tea.MouseActionMotion,
		Button: tea.MouseButtonLeft,
	})
	_, cmd := model.Update(tea.MouseMsg{
		X:      2 + pathEndCell,
		Y:      y,
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
	})
	if cmd == nil {
		t.Fatal("drag release did not schedule a copy")
	}
	cmd()
	if copied != source {
		t.Fatalf("drag copied %q, want %q", copied, source)
	}
}

func TestLockedTerminalWriterWritesOSC52Clipboard(t *testing.T) {
	var output bytes.Buffer
	writer := newLockedTerminalWriter(&output)
	writer.WriteClipboard("secret-token")
	if got, want := output.String(), ansi.SetSystemClipboard("secret-token"); got != want {
		t.Fatalf("clipboard sequence = %q, want %q", got, want)
	}
}
