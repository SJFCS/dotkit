package tui

import (
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const dashboardDoubleClickWindow = 400 * time.Millisecond

type dashboardTextPoint struct {
	line int
	cell int
}

type dashboardTextRange struct {
	start dashboardTextPoint
	end   dashboardTextPoint
}

type dashboardMouseDrag struct {
	anchor   dashboardTextPoint
	dragging bool
}

type dashboardMouseClick struct {
	valid bool
	x     int
	y     int
	at    time.Time
}

type dashboardTextCluster struct {
	text  string
	start int
	end   int
}

func (m *dashboardModel) handleDashboardMouse(event tea.MouseEvent) tea.Cmd {
	switch event.Action {
	case tea.MouseActionPress:
		if event.Button != tea.MouseButtonLeft {
			return nil
		}
		return m.handleDashboardMousePress(event)
	case tea.MouseActionMotion:
		return m.handleDashboardMouseMotion(event)
	case tea.MouseActionRelease:
		return m.handleDashboardMouseRelease()
	default:
		return nil
	}
}

func (m *dashboardModel) handleDashboardMousePress(event tea.MouseEvent) tea.Cmd {
	point, inText := m.detailTextPointAt(event.X, event.Y, false)
	if !inText {
		m.lastClick = dashboardMouseClick{}
		m.mouseDrag = nil
		m.selection = nil
		m.activatePaneAt(event.Y)
		return nil
	}

	now := m.now()
	doubleClick := m.lastClick.valid &&
		now.Sub(m.lastClick.at) <= dashboardDoubleClickWindow &&
		event.X == m.lastClick.x &&
		event.Y == m.lastClick.y
	if doubleClick {
		m.lastClick = dashboardMouseClick{}
		m.mouseDrag = nil
		m.selection = nil
		m.activatePaneAt(event.Y)
		if start, end, ok := dashboardWordAt(m.detailPlainLines[point.line], point.cell); ok {
			m.selection = &dashboardTextRange{
				start: dashboardTextPoint{line: point.line, cell: start},
				end:   dashboardTextPoint{line: point.line, cell: end},
			}
			return m.copySelectionCmd()
		}
		return nil
	}

	m.lastClick = dashboardMouseClick{valid: true, x: event.X, y: event.Y, at: now}
	m.mouseDrag = &dashboardMouseDrag{anchor: point}
	m.selection = nil
	m.activatePaneAt(event.Y)
	return nil
}

func (m *dashboardModel) handleDashboardMouseMotion(event tea.MouseEvent) tea.Cmd {
	if m.mouseDrag == nil {
		return nil
	}
	point, ok := m.detailTextPointAt(event.X, event.Y, true)
	if !ok {
		return nil
	}
	if !m.mouseDrag.dragging && point == m.mouseDrag.anchor {
		return nil
	}
	m.mouseDrag.dragging = true
	m.selection = dashboardRangeBetween(m.detailPlainLines, m.mouseDrag.anchor, point)
	return nil
}

func (m *dashboardModel) handleDashboardMouseRelease() tea.Cmd {
	drag := m.mouseDrag
	m.mouseDrag = nil
	if drag == nil || !drag.dragging || m.selection == nil {
		return nil
	}
	return m.copySelectionCmd()
}

func (m *dashboardModel) detailTextPointAt(x, y int, clampToText bool) (dashboardTextPoint, bool) {
	if len(m.detailPlainLines) == 0 || m.detailBody <= 0 {
		return dashboardTextPoint{}, false
	}
	const left = 2
	top := 4 + m.listHeight
	row := y - top
	yOffset := clamp(m.viewport.YOffset, 0, len(m.detailPlainLines)-1)
	visible := min(m.detailBody, len(m.detailPlainLines)-yOffset)
	if visible <= 0 {
		return dashboardTextPoint{}, false
	}

	if !clampToText {
		if row < 0 || row >= visible {
			return dashboardTextPoint{}, false
		}
		line := yOffset + row
		width := ansi.StringWidth(m.detailPlainLines[line])
		cell := x - left
		if cell < 0 || cell >= width {
			return dashboardTextPoint{}, false
		}
		return dashboardTextPoint{line: line, cell: cell}, true
	}

	row = clamp(row, 0, visible-1)
	line := yOffset + row
	width := ansi.StringWidth(m.detailPlainLines[line])
	cell := clamp(x-left, 0, width)
	return dashboardTextPoint{line: line, cell: cell}, true
}

func (m *dashboardModel) selectionCellsOnLine(lineIndex, maxCells int) (int, int, bool) {
	if m.selection == nil || lineIndex < m.selection.start.line || lineIndex > m.selection.end.line {
		return 0, 0, false
	}
	width := maxCells
	if lineIndex >= 0 && lineIndex < len(m.detailPlainLines) {
		width = min(width, ansi.StringWidth(m.detailPlainLines[lineIndex]))
	}
	start := 0
	if lineIndex == m.selection.start.line {
		start = m.selection.start.cell
	}
	end := width
	if lineIndex == m.selection.end.line {
		end = m.selection.end.cell
	}
	start = clamp(start, 0, width)
	end = clamp(end, 0, width)
	if start >= end {
		return 0, 0, false
	}
	return start, end, true
}

func (m *dashboardModel) selectionText() string {
	if m.selection == nil {
		return ""
	}
	start := m.selection.start
	end := m.selection.end
	if start.line < 0 || end.line >= len(m.detailPlainLines) || end.line < start.line {
		return ""
	}
	if start.line == end.line {
		return dashboardSliceCells(m.detailPlainLines[start.line], start.cell, end.cell)
	}
	parts := []string{
		dashboardSliceCells(
			m.detailPlainLines[start.line],
			start.cell,
			ansi.StringWidth(m.detailPlainLines[start.line]),
		),
	}
	for line := start.line + 1; line < end.line && line < len(m.detailPlainLines); line++ {
		parts = append(parts, m.detailPlainLines[line])
	}
	if end.cell > 0 || end.line > start.line {
		parts = append(parts, dashboardSliceCells(m.detailPlainLines[end.line], 0, end.cell))
	}
	return strings.Join(parts, "\n")
}

func (m *dashboardModel) copySelectionCmd() tea.Cmd {
	text := m.selectionText()
	if text == "" || m.copyText == nil {
		return nil
	}
	copyText := m.copyText
	return func() tea.Msg {
		copyText(text)
		return nil
	}
}

func (m *dashboardModel) now() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

func dashboardRangeBetween(lines []string, anchor, current dashboardTextPoint) *dashboardTextRange {
	if anchor.line < 0 || current.line < 0 ||
		anchor.line >= len(lines) || current.line >= len(lines) {
		return nil
	}
	start, end := anchor, current
	if dashboardPointLess(end, start) {
		start, end = end, start
	}
	start.cell = dashboardCellStart(lines[start.line], start.cell)
	end.cell = dashboardCellEnd(lines[end.line], end.cell)
	if start.line == end.line && start.cell >= end.cell {
		return nil
	}
	return &dashboardTextRange{start: start, end: end}
}

func dashboardPointLess(a, b dashboardTextPoint) bool {
	return a.line < b.line || (a.line == b.line && a.cell < b.cell)
}

func dashboardWordAt(text string, cell int) (int, int, bool) {
	clusters := dashboardTextClusters(text)
	index := -1
	for clusterIndex, cluster := range clusters {
		if cell >= cluster.start && cell < cluster.end {
			index = clusterIndex
			break
		}
	}
	if index < 0 || dashboardWhitespace(clusters[index].text) {
		return 0, 0, false
	}
	start := index
	for start > 0 && !dashboardWhitespace(clusters[start-1].text) {
		start--
	}
	end := index
	for end+1 < len(clusters) && !dashboardWhitespace(clusters[end+1].text) {
		end++
	}
	return clusters[start].start, clusters[end].end, true
}

func dashboardCellStart(text string, cell int) int {
	for _, cluster := range dashboardTextClusters(text) {
		if cell < cluster.end {
			return cluster.start
		}
	}
	return ansi.StringWidth(text)
}

func dashboardCellEnd(text string, cell int) int {
	for _, cluster := range dashboardTextClusters(text) {
		if cell < cluster.end {
			return cluster.end
		}
	}
	return ansi.StringWidth(text)
}

func dashboardSliceCells(text string, start, end int) string {
	var builder strings.Builder
	for _, cluster := range dashboardTextClusters(text) {
		if cluster.end <= start || cluster.start >= end {
			continue
		}
		builder.WriteString(cluster.text)
	}
	return builder.String()
}

func dashboardTextClusters(text string) []dashboardTextCluster {
	var clusters []dashboardTextCluster
	cell := 0
	for len(text) > 0 {
		sequence, width, read, _ := ansi.DecodeSequence(text, ansi.NormalState, nil)
		if read <= 0 {
			read = 1
		}
		clusters = append(clusters, dashboardTextCluster{
			text:  sequence,
			start: cell,
			end:   cell + width,
		})
		cell += width
		text = text[read:]
	}
	return clusters
}

func dashboardWhitespace(text string) bool {
	for _, r := range text {
		return unicode.IsSpace(r)
	}
	return true
}

func dashboardHighlightCells(line string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end <= start {
		return line
	}
	var builder strings.Builder
	state := byte(ansi.NormalState)
	cell := 0
	highlighted := false
	for len(line) > 0 {
		sequence, width, read, nextState := ansi.DecodeSequence(line, state, nil)
		if read <= 0 {
			break
		}
		if !highlighted && width > 0 && cell >= start {
			builder.WriteString("\x1b[7m")
			highlighted = true
		}
		if highlighted && width > 0 && cell >= end {
			builder.WriteString("\x1b[27m")
			highlighted = false
		}
		builder.WriteString(sequence)
		if highlighted && width == 0 && dashboardSGR(sequence) {
			builder.WriteString("\x1b[7m")
		}
		cell += width
		line = line[read:]
		state = nextState
	}
	if highlighted {
		builder.WriteString("\x1b[27m")
	}
	return builder.String()
}

func dashboardSGR(sequence string) bool {
	return len(sequence) >= 3 &&
		sequence[0] == '\x1b' &&
		sequence[1] == '[' &&
		sequence[len(sequence)-1] == 'm'
}

func dashboardLinesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
