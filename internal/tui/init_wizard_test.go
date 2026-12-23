package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestInitWizardLocationUsesVerticalSelection(t *testing.T) {
	model := newInitWizardModel(InitOptions{}, nil)
	if model.currentStep() != initStepLocation {
		t.Fatalf("current step = %v, want location", model.currentStep())
	}
	if model.focus != 0 {
		t.Fatalf("initial focus = %d, want 0", model.focus)
	}
	view := ansi.Strip(model.View())
	for _, expected := range []string{
		"Mode",
		"Local initialization",
		"Fetch from Git repository",
		"space  Select",
		"↑↓/tab  Move",
	} {
		if !strings.Contains(view, expected) {
			t.Fatalf("location view missing %q:\n%s", expected, view)
		}
	}
	if strings.Contains(view, "←/→") {
		t.Fatalf("location view still advertises left/right selection:\n%s", view)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	model.handleKey(tea.KeyMsg{Type: tea.KeyLeft})
	if model.mode != "local" {
		t.Fatalf("left/right changed mode to %q", model.mode)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if model.focus != 1 {
		t.Fatalf("down focus = %d, want git row", model.focus)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if model.mode != "git" {
		t.Fatalf("space on git row selected mode %q", model.mode)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if model.focus != 2 || model.focusedInput() != &model.directoryInput {
		t.Fatalf("enter on mode row focus = %d, focused input = %v", model.focus, model.focusedInput())
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")})
	if model.directoryInput.Value() != " " {
		t.Fatalf("space in directory input produced %q", model.directoryInput.Value())
	}
	if model.mode != "git" {
		t.Fatalf("space in directory input changed mode to %q", model.mode)
	}
}

func TestInitWizardMachineUsesCheckbox(t *testing.T) {
	model := newInitWizardModel(InitOptions{}, nil)
	model.step = 1
	if model.currentStep() != initStepMachine {
		t.Fatalf("current step = %v, want machine", model.currentStep())
	}
	view := ansi.Strip(model.View())
	for _, expected := range []string{
		"[x] Write local machine config",
		"space  Toggle",
		"↑↓/tab  Move",
	} {
		if !strings.Contains(view, expected) {
			t.Fatalf("machine view missing %q:\n%s", expected, view)
		}
	}
	for _, forbidden := range []string{"←/→", "Do not write local machine config"} {
		if strings.Contains(view, forbidden) {
			t.Fatalf("machine view still contains %q:\n%s", forbidden, view)
		}
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	model.handleKey(tea.KeyMsg{Type: tea.KeyLeft})
	if !model.writeMachine {
		t.Fatal("left/right toggled machine config")
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if model.writeMachine {
		t.Fatal("space did not uncheck machine config")
	}
	view = ansi.Strip(model.View())
	if !strings.Contains(view, "[ ] Write local machine config") {
		t.Fatalf("unchecked checkbox not rendered:\n%s", view)
	}
	model.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if model.currentStep() != initStepSummary {
		t.Fatalf("enter on unchecked checkbox moved to %v, want summary", model.currentStep())
	}
}
