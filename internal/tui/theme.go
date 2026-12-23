package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type Palette struct {
	Accent      lipgloss.AdaptiveColor
	AccentSoft  lipgloss.AdaptiveColor
	Info        lipgloss.AdaptiveColor
	Success     lipgloss.AdaptiveColor
	Warning     lipgloss.AdaptiveColor
	Error       lipgloss.AdaptiveColor
	Muted       lipgloss.AdaptiveColor
	Border      lipgloss.AdaptiveColor
	BorderFocus lipgloss.AdaptiveColor
	Text        lipgloss.AdaptiveColor
	TextBright  lipgloss.AdaptiveColor
	Surface     lipgloss.AdaptiveColor
	SurfaceAlt  lipgloss.AdaptiveColor
	TitleBarFg  lipgloss.AdaptiveColor
	TitleBarBg  lipgloss.AdaptiveColor
}

func DefaultPalette() Palette {
	return Palette{
		Accent:      lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#A79BFF"},
		AccentSoft:  lipgloss.AdaptiveColor{Light: "#EEEAFE", Dark: "#2E2A4F"},
		Info:        lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#60A5FA"},
		Success:     lipgloss.AdaptiveColor{Light: "#18794E", Dark: "#7CE0A7"},
		Warning:     lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#FFD166"},
		Error:       lipgloss.AdaptiveColor{Light: "#C4314B", Dark: "#FF8C9A"},
		Muted:       lipgloss.AdaptiveColor{Light: "#667085", Dark: "#98A2B3"},
		Border:      lipgloss.AdaptiveColor{Light: "#CBD2E0", Dark: "#3E4660"},
		BorderFocus: lipgloss.AdaptiveColor{Light: "#7C6CF6", Dark: "#B9AEFF"},
		Text:        lipgloss.AdaptiveColor{Light: "#1F2430", Dark: "#E7E9F2"},
		TextBright:  lipgloss.AdaptiveColor{Light: "#161A24", Dark: "#FFFFFF"},
		Surface:     lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#1B1F2D"},
		SurfaceAlt:  lipgloss.AdaptiveColor{Light: "#EEF1F7", Dark: "#272C3D"},
		TitleBarFg:  lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#121420"},
		TitleBarBg:  lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#A79BFF"},
	}
}

type Theme struct {
	Palette Palette

	TitleBar         lipgloss.Style
	TitleBarBadge    lipgloss.Style
	Heading          lipgloss.Style
	Subtitle         lipgloss.Style
	Text             lipgloss.Style
	Muted            lipgloss.Style
	Accent           lipgloss.Style
	Info             lipgloss.Style
	Success          lipgloss.Style
	Warning          lipgloss.Style
	Error            lipgloss.Style
	Pending          lipgloss.Style
	Skipped          lipgloss.Style
	Selected         lipgloss.Style
	SelectedText     lipgloss.Style
	CardTitle        lipgloss.Style
	FieldLabel       lipgloss.Style
	FieldActiveLabel lipgloss.Style
	Key              lipgloss.Style
	KeyHint          lipgloss.Style
	Divider          lipgloss.Style
	Banner           lipgloss.Style
	SuccessBanner    lipgloss.Style
	ErrorBanner      lipgloss.Style
	WarningBanner    lipgloss.Style
}

func DefaultTheme() Theme {
	p := DefaultPalette()
	return Theme{
		Palette:          p,
		TitleBar:         lipgloss.NewStyle().Bold(true).Foreground(p.TitleBarFg).Background(p.TitleBarBg),
		TitleBarBadge:    lipgloss.NewStyle().Bold(true).Foreground(p.TitleBarBg).Background(p.TitleBarFg),
		Heading:          lipgloss.NewStyle().Bold(true).Foreground(p.TextBright),
		Subtitle:         lipgloss.NewStyle().Foreground(p.Muted),
		Text:             lipgloss.NewStyle().Foreground(p.Text),
		Muted:            lipgloss.NewStyle().Foreground(p.Muted),
		Accent:           lipgloss.NewStyle().Bold(true).Foreground(p.Accent),
		Info:             lipgloss.NewStyle().Bold(true).Foreground(p.Info),
		Success:          lipgloss.NewStyle().Bold(true).Foreground(p.Success),
		Warning:          lipgloss.NewStyle().Bold(true).Foreground(p.Warning),
		Error:            lipgloss.NewStyle().Bold(true).Foreground(p.Error),
		Pending:          lipgloss.NewStyle().Foreground(p.Border),
		Skipped:          lipgloss.NewStyle().Foreground(p.Muted),
		Selected:         lipgloss.NewStyle().Background(p.AccentSoft).Bold(true),
		SelectedText:     lipgloss.NewStyle().Foreground(p.TextBright).Background(p.AccentSoft).Bold(true),
		CardTitle:        lipgloss.NewStyle().Bold(true).Foreground(p.TextBright),
		FieldLabel:       lipgloss.NewStyle().Bold(true).Foreground(p.Muted),
		FieldActiveLabel: lipgloss.NewStyle().Bold(true).Foreground(p.Accent),
		Key:              lipgloss.NewStyle().Bold(true).Foreground(p.TextBright).Background(p.SurfaceAlt),
		KeyHint:          lipgloss.NewStyle().Foreground(p.Muted),
		Divider:          lipgloss.NewStyle().Foreground(p.Border),
		Banner:           lipgloss.NewStyle().Foreground(p.Accent).Background(p.AccentSoft),
		SuccessBanner:    lipgloss.NewStyle().Bold(true).Foreground(p.Success).Background(p.AccentSoft),
		ErrorBanner:      lipgloss.NewStyle().Bold(true).Foreground(p.Error).Background(p.AccentSoft),
		WarningBanner:    lipgloss.NewStyle().Bold(true).Foreground(p.Warning).Background(p.AccentSoft),
	}
}

type KeyHint struct {
	Key   string
	Label string
}

func (t Theme) RenderTitleBar(title, subtitle, right string, width int) string {
	if width < 16 {
		width = 16
	}
	left := " ◆ " + title
	if subtitle != "" {
		left += "  " + subtitle
	}
	rightText := ""
	if right != "" {
		rightText = " " + right + " "
	}
	if ansi.StringWidth(left)+ansi.StringWidth(rightText) > width {
		left = ansi.Truncate(left, max(1, width-ansi.StringWidth(rightText)), "…")
	}
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(rightText)
	if gap < 0 {
		gap = 0
	}
	line := left + strings.Repeat(" ", gap) + rightText
	if rightText != "" {
		return t.TitleBar.Width(width-stringWidth(rightText)).Render(left+strings.Repeat(" ", gap)) +
			t.TitleBarBadge.Render(rightText)
	}
	return t.TitleBar.Width(width).Render(line)
}

func (t Theme) StepIndicator(steps []string, current, width int) string {
	chips := make([]string, 0, len(steps))
	for index, step := range steps {
		switch {
		case index < current:
			chips = append(chips, t.Success.Render("✓ "+step))
		case index == current:
			chips = append(chips, t.SelectedText.Render(fmt.Sprintf(" %d %s ", index+1, step)))
		default:
			chips = append(chips, t.Muted.Render(fmt.Sprintf("○ %d %s", index+1, step)))
		}
	}
	line := strings.Join(chips, t.Divider.Render(" › "))
	if width > 0 {
		return lipgloss.NewStyle().Width(width).Render(line)
	}
	return line
}

func (t Theme) RenderFooter(width int, hints ...KeyHint) string {
	parts := make([]string, 0, len(hints))
	for _, hint := range hints {
		parts = append(parts, t.Key.Render(" "+hint.Key+" ")+" "+t.KeyHint.Render(hint.Label))
	}
	for len(parts) > 1 && width > 0 && ansi.StringWidth(strings.Join(parts, "  ")) > width {
		parts = parts[1:]
	}
	line := strings.Join(parts, "  ")
	if width > 0 {
		line = ansi.Truncate(line, width, "…")
	}
	return line
}

func (t Theme) ProgressBar(completed, total, width int, failed bool) string {
	if completed < 0 {
		completed = 0
	}
	if total > 0 && completed > total {
		completed = total
	}
	label := fmt.Sprintf(" %d/%d", completed, total)
	barWidth := clamp(width/3, 8, 28)
	if width > 0 {
		barWidth = min(barWidth, max(4, width-ansi.StringWidth(label)))
	}
	filled := 0
	if total > 0 {
		filled = completed * barWidth / total
	}
	empty := barWidth - filled
	fillStyle := t.Success
	if failed {
		fillStyle = t.Error
	}
	return fillStyle.Render(strings.Repeat("█", filled)) +
		t.Pending.Render(strings.Repeat("░", empty)) +
		t.Muted.Render(label)
}

func (t Theme) CardBox(title string, body []string, width, height int, border lipgloss.AdaptiveColor) string {
	if width < 10 {
		width = 10
	}
	if height < 3 {
		height = 3
	}
	innerWidth := max(1, width-4)
	innerHeight := max(1, height-2)
	content := make([]string, 0, innerHeight)
	if title != "" {
		content = append(content, t.CardTitle.Render(ansi.Truncate(title, innerWidth, "…")))
	}
	for _, line := range body {
		if len(content) >= innerHeight {
			break
		}
		content = append(content, ansi.Truncate(line, innerWidth, "…"))
	}
	style := lipgloss.NewStyle().
		Width(width-2).
		Height(innerHeight).
		Padding(0, 1).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border)
	return style.Render(strings.Join(content, "\n"))
}

func (t Theme) StatusBadge(label string, color lipgloss.AdaptiveColor) string {
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(color).
		Background(t.Palette.SurfaceAlt).
		Render(" " + label + " ")
}

func (t Theme) HuhTheme() *huh.Theme {
	base := huh.ThemeBase()
	focused := &base.Focused
	blurred := &base.Blurred

	focused.Base = focused.Base.BorderStyle(lipgloss.ThickBorder()).
		BorderForeground(t.Palette.Accent)
	focused.Title = focused.Title.Foreground(t.Palette.Accent).Bold(true)
	focused.NoteTitle = focused.NoteTitle.Foreground(t.Palette.Accent).Bold(true)
	focused.Description = focused.Description.Foreground(t.Palette.Muted)
	focused.ErrorIndicator = focused.ErrorIndicator.Foreground(t.Palette.Error)
	focused.ErrorMessage = focused.ErrorMessage.Foreground(t.Palette.Error)
	focused.SelectSelector = focused.SelectSelector.Foreground(t.Palette.Accent)
	focused.NextIndicator = focused.NextIndicator.Foreground(t.Palette.Accent)
	focused.PrevIndicator = focused.PrevIndicator.Foreground(t.Palette.Accent)
	focused.Option = focused.Option.Foreground(t.Palette.Text)
	focused.SelectedOption = focused.SelectedOption.Foreground(t.Palette.Success)
	focused.SelectedPrefix = focused.SelectedPrefix.Foreground(t.Palette.Success)
	focused.UnselectedOption = focused.UnselectedOption.Foreground(t.Palette.Text)
	focused.UnselectedPrefix = focused.UnselectedPrefix.Foreground(t.Palette.Muted)
	focused.FocusedButton = focused.FocusedButton.
		Foreground(t.Palette.TitleBarFg).
		Background(t.Palette.TitleBarBg).
		Bold(true)
	focused.BlurredButton = focused.BlurredButton.
		Foreground(t.Palette.Text).
		Background(t.Palette.SurfaceAlt)
	focused.TextInput.Cursor = focused.TextInput.Cursor.Foreground(t.Palette.Success)
	focused.TextInput.Prompt = focused.TextInput.Prompt.Foreground(t.Palette.Accent)
	focused.TextInput.Placeholder = focused.TextInput.Placeholder.Foreground(t.Palette.Muted)
	focused.TextInput.Text = focused.TextInput.Text.Foreground(t.Palette.Text)

	*blurred = *focused
	blurred.Base = focused.Base.BorderStyle(lipgloss.HiddenBorder())
	blurred.NextIndicator = lipgloss.NewStyle()
	blurred.PrevIndicator = lipgloss.NewStyle()
	return base
}

func clamp(value, low, high int) int {
	if high < low {
		high = low
	}
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func stringWidth(value string) int {
	return ansi.StringWidth(value)
}
