package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var ErrCanceled = errors.New("operation canceled")

const (
	dashboardScrollTrack = "│"
	dashboardScrollThumb = "█"
	dashboardCheckJobs   = 4
)

type ItemKind int

const (
	ItemPackage ItemKind = iota
	ItemConfig
	ItemHook
)

func (k ItemKind) String() string {
	switch k {
	case ItemPackage:
		return "Package"
	case ItemHook:
		return "Hook"
	default:
		return "Config"
	}
}

type CheckState int

const (
	CheckPending CheckState = iota
	CheckReady
	CheckUnknown
)

type CheckResult struct {
	State CheckState
	Err   error
}

type ItemCheck func(context.Context) CheckResult

type ItemState int

const (
	ItemChecking ItemState = iota
	ItemReady
	ItemPending
	ItemUnknown
	ItemCheckFailed
	ItemRunning
	ItemFailed
)

type ItemLabels struct {
	Ready   string
	Pending string
	Running string
	Failed  string
}

type PlanItem struct {
	Kind           ItemKind
	Name           string
	Manager        string
	Template       bool
	Encrypted      bool
	EncryptedFiles []string
	Source         string
	SourcePath     string
	Target         string
	Excludes       []string
	Permissions    string
	Args           []string
	Command        string
	Note           string
	Labels         ItemLabels
	Check          ItemCheck
	InitiallyReady bool
}

type PlanApp struct {
	Name  string
	Items []PlanItem
}

type DashboardOptions struct {
	Title     string
	Hosts     []string
	Preview   bool
	AutoStart bool
	Input     io.Reader
	Output    io.Writer
}

type DashboardResultStatus int

const (
	DashboardUnknown DashboardResultStatus = iota
	DashboardSuccess
	DashboardFailed
	DashboardCanceled
	DashboardInterrupted
	DashboardPreview
)

type DashboardResult struct {
	Status DashboardResultStatus
	Err    error
}

type DashboardExecAPI interface {
	Writer(item int) io.Writer
	Flush(item int)
	Log(item int, format string, args ...any)
	SetState(item int, state ItemState)
	RunInteractive(ctx context.Context, item int, cmd *exec.Cmd) error
}

type DashboardExecutor func(ctx context.Context, api DashboardExecAPI) error

type dashboardPhase int

const (
	dashboardReview dashboardPhase = iota
	dashboardRunning
	dashboardDone
	dashboardPreview
)

type dashboardPane int

const (
	paneList dashboardPane = iota
	paneDetails
)

type itemCheckDoneMsg struct {
	item   int
	result CheckResult
}

type itemStateMsg struct {
	item  int
	state ItemState
}

type logLineMsg struct {
	item int
	line string
}

type execFinishedMsg struct {
	err error
}

type runInteractiveMsg struct {
	item int
	cmd  *exec.Cmd
	done chan error
}

type interactiveFinishedMsg struct {
	item int
	err  error
}

type previewReadyMsg struct{}

type dashboardAppRange struct {
	app   int
	start int
	end   int
}

type dashboardModel struct {
	theme   Theme
	options DashboardOptions
	apps    []PlanApp
	items   []PlanItem
	ranges  []dashboardAppRange
	states  []ItemState
	errors  []string
	logs    []*LogBuffer
	writers []*LineWriter

	globalLog    *LogBuffer
	globalWriter *LineWriter

	cursor       int
	expandedApps map[int]bool
	activePane   dashboardPane
	phase        dashboardPhase
	result       DashboardResult
	err          error

	detailPlainLines []string
	selection        *dashboardTextRange
	mouseDrag        *dashboardMouseDrag
	lastClick        dashboardMouseClick
	clock            func() time.Time
	copyText         func(string)

	parentCtx        context.Context
	checkCtx         context.Context
	cancelCheck      context.CancelFunc
	checkQueue       []int
	checkPending     int
	checkRunning     int
	checksDone       bool
	checksStopped    bool
	autoStartPending bool

	execCtx  context.Context
	cancel   context.CancelFunc
	executor DashboardExecutor
	api      *dashboardAPI
	send     func(tea.Msg)
	execDone chan struct{}

	spinner  spinner.Model
	viewport viewport.Model

	width  int
	height int

	listHeight   int
	detailHeight int
	listBody     int
	detailBody   int

	follow         bool
	canceling      bool
	interrupted    bool
	interactiveRun bool
	mouseEnabled   bool
}

type dashboardAPI struct {
	model *dashboardModel
}

func (a *dashboardAPI) Writer(item int) io.Writer {
	return a.model.writer(item)
}

func (a *dashboardAPI) Flush(item int) {
	a.model.flushWriter(item)
}

func (a *dashboardAPI) Log(item int, format string, args ...any) {
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		a.model.emit(logLineMsg{item: item, line: line})
	}
}

func (a *dashboardAPI) SetState(item int, state ItemState) {
	a.model.emit(itemStateMsg{item: item, state: state})
}

func (a *dashboardAPI) RunInteractive(ctx context.Context, item int, cmd *exec.Cmd) error {
	done := make(chan error, 1)
	a.model.emit(runInteractiveMsg{item: item, cmd: cmd, done: done})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func RunDashboard(
	ctx context.Context,
	options DashboardOptions,
	apps []PlanApp,
	executor DashboardExecutor,
) (DashboardResult, error) {
	if options.Input == nil {
		options.Input = os.Stdin
	}
	if options.Output == nil {
		options.Output = os.Stdout
	}
	output := newLockedTerminalWriter(options.Output)
	model := newDashboardModel(options, apps, executor)
	model.copyText = output.WriteClipboard
	model.parentCtx = ctx
	programOptions := []tea.ProgramOption{
		tea.WithInput(options.Input),
		tea.WithOutput(output),
		tea.WithMouseCellMotion(),
	}
	if !options.Preview {
		programOptions = append(programOptions, tea.WithAltScreen())
	}
	program := tea.NewProgram(model, programOptions...)
	model.send = program.Send
	final, err := program.Run()
	if err != nil {
		model.cancelChecks()
		if model.phase == dashboardRunning {
			model.cancelExecution()
			model.waitExecution()
		}
		if errors.Is(err, tea.ErrProgramKilled) || ctx.Err() != nil {
			return DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}, context.Canceled
		}
		return DashboardResult{Status: DashboardFailed, Err: err}, err
	}
	finished, ok := final.(*dashboardModel)
	if !ok {
		return DashboardResult{Status: DashboardFailed, Err: errors.New("unexpected dashboard state")}, errors.New("unexpected dashboard state")
	}
	finished.cancelChecks()
	if finished.phase == dashboardRunning {
		finished.cancelExecution()
		finished.waitExecution()
		if finished.result.Status == DashboardUnknown || finished.result.Status == DashboardSuccess {
			finished.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
		}
	}
	result := finished.result
	if result.Status == DashboardUnknown {
		if ctx.Err() != nil {
			result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
		} else {
			result = DashboardResult{Status: DashboardCanceled}
		}
	}
	switch result.Status {
	case DashboardFailed:
		if result.Err == nil {
			result.Err = errors.New("operation failed")
		}
		return result, result.Err
	case DashboardInterrupted:
		return result, context.Canceled
	default:
		return result, nil
	}
}

func newDashboardModel(
	options DashboardOptions,
	apps []PlanApp,
	executor DashboardExecutor,
) *dashboardModel {
	theme := DefaultTheme()
	model := &dashboardModel{
		theme:        theme,
		options:      options,
		apps:         clonePlanApps(apps),
		expandedApps: make(map[int]bool),
		phase:        dashboardReview,
		executor:     executor,
		width:        100,
		height:       30,
		follow:       true,
		mouseEnabled: true,
		globalLog:    NewLogBuffer(MaxTaskLogLines),
	}
	model.api = &dashboardAPI{model: model}
	for appIndex, app := range model.apps {
		start := len(model.items)
		for _, item := range app.Items {
			model.items = append(model.items, item)
			if item.Check != nil {
				model.states = append(model.states, ItemChecking)
				model.checkQueue = append(model.checkQueue, len(model.items)-1)
			} else if item.InitiallyReady {
				model.states = append(model.states, ItemReady)
			} else {
				model.states = append(model.states, ItemPending)
			}
			model.errors = append(model.errors, "")
			model.logs = append(model.logs, NewLogBuffer(MaxTaskLogLines))
		}
		model.ranges = append(model.ranges, dashboardAppRange{
			app:   appIndex,
			start: start,
			end:   len(model.items),
		})
	}
	model.writers = make([]*LineWriter, len(model.items))
	model.checkPending = len(model.checkQueue)
	model.checksDone = model.checkPending == 0

	switch {
	case options.Preview:
		model.phase = dashboardPreview
		model.result = DashboardResult{Status: DashboardPreview}
	case options.AutoStart && model.checksDone:
		model.phase = dashboardRunning
	case options.AutoStart:
		model.autoStartPending = true
	}

	model.spinner = spinner.New(
		spinner.WithSpinner(spinner.MiniDot),
		spinner.WithStyle(theme.Info),
	)
	model.viewport = viewport.New(40, 10)
	model.viewport.MouseWheelEnabled = true
	model.recalcLayout()
	return model
}

func clonePlanApps(apps []PlanApp) []PlanApp {
	result := make([]PlanApp, len(apps))
	for appIndex, app := range apps {
		result[appIndex] = PlanApp{
			Name:  app.Name,
			Items: append([]PlanItem(nil), app.Items...),
		}
	}
	return result
}

func (m *dashboardModel) Init() tea.Cmd {
	if m.options.Preview && m.checksDone {
		return tea.Tick(10*time.Millisecond, func(time.Time) tea.Msg {
			return previewReadyMsg{}
		})
	}
	var commands []tea.Cmd
	if !m.checksDone {
		parent := m.parentCtx
		if parent == nil {
			parent = context.Background()
		}
		m.checkCtx, m.cancelCheck = context.WithCancel(parent)
		commands = append(commands, m.queueChecks()...)
	}
	if m.phase == dashboardRunning {
		commands = append(commands, m.startExecution())
	}
	if !m.checksDone || m.phase == dashboardRunning {
		commands = append(commands, m.spinner.Tick)
	}
	return tea.Batch(commands...)
}

func (m *dashboardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalcLayout()
		return m, nil
	case spinner.TickMsg:
		if m.checksDone && m.phase != dashboardRunning {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case tea.MouseMsg:
		event := tea.MouseEvent(msg)
		if event.IsWheel() {
			if m.activePane == paneDetails {
				var cmd tea.Cmd
				m.viewport, cmd = m.viewport.Update(msg)
				m.updateDetailFollow()
				return m, cmd
			}
			delta := m.viewport.MouseWheelDelta
			if delta <= 0 {
				delta = 3
			}
			if msg.Button == tea.MouseButtonWheelUp {
				delta = -delta
			}
			m.moveSelection(delta)
			return m, nil
		}
		return m, m.handleDashboardMouse(event)
	case tea.KeyMsg:
		return m.handleKey(msg)
	case previewReadyMsg:
		if m.options.Preview {
			m.result = DashboardResult{Status: DashboardPreview}
			return m, tea.Quit
		}
		return m, nil
	case itemCheckDoneMsg:
		return m.handleCheckDone(msg)
	case itemStateMsg:
		if msg.item < 0 || msg.item >= len(m.states) {
			return m, nil
		}
		m.states[msg.item] = msg.state
		if msg.state == ItemRunning {
			m.errors[msg.item] = ""
		}
		if msg.state == ItemFailed {
			m.selectItem(msg.item)
		}
		if msg.state == ItemRunning && !m.canceling {
			m.selectItem(msg.item)
		}
		m.refreshDetailContent()
		return m, nil
	case logLineMsg:
		if msg.item == -1 {
			m.globalLog.Add(msg.line)
		} else if msg.item >= 0 && msg.item < len(m.logs) {
			m.logs[msg.item].Add(msg.line)
		} else {
			return m, nil
		}
		if msg.item == -1 || m.selectedItem() == msg.item || m.selectedItem() < 0 {
			m.refreshDetailContent()
		}
		return m, nil
	case execFinishedMsg:
		return m.handleExecFinished(msg)
	case runInteractiveMsg:
		if m.canceling || m.phase != dashboardRunning || m.execCtx == nil || m.execCtx.Err() != nil {
			err := context.Canceled
			if m.execCtx != nil && m.execCtx.Err() != nil {
				err = m.execCtx.Err()
			}
			select {
			case msg.done <- err:
			default:
			}
			return m, nil
		}
		m.interactiveRun = true
		return m, tea.ExecProcess(msg.cmd, func(err error) tea.Msg {
			select {
			case msg.done <- err:
			default:
			}
			return interactiveFinishedMsg{item: msg.item, err: err}
		})
	case interactiveFinishedMsg:
		m.interactiveRun = false
		if m.mouseEnabled {
			return m, tea.EnableMouseCellMotion
		}
		return m, nil
	}
	return m, nil
}

func (m *dashboardModel) queueChecks() []tea.Cmd {
	var commands []tea.Cmd
	for m.checkRunning < dashboardCheckJobs && len(m.checkQueue) > 0 {
		itemIndex := m.checkQueue[0]
		m.checkQueue = m.checkQueue[1:]
		item := m.items[itemIndex]
		ctx := m.checkCtx
		if ctx == nil {
			ctx = context.Background()
		}
		commands = append(commands, func() tea.Msg {
			return itemCheckDoneMsg{
				item:   itemIndex,
				result: item.Check(ctx),
			}
		})
		m.checkRunning++
	}
	return commands
}

func (m *dashboardModel) handleCheckDone(msg itemCheckDoneMsg) (tea.Model, tea.Cmd) {
	if m.checksStopped || msg.item < 0 || msg.item >= len(m.states) {
		return m, nil
	}
	result := msg.result
	switch {
	case result.Err != nil:
		m.states[msg.item] = ItemCheckFailed
		m.errors[msg.item] = result.Err.Error()
	case result.State == CheckReady:
		m.states[msg.item] = ItemReady
	case result.State == CheckUnknown:
		m.states[msg.item] = ItemUnknown
	default:
		m.states[msg.item] = ItemPending
	}
	if m.checkRunning > 0 {
		m.checkRunning--
	}
	if m.checkPending > 0 {
		m.checkPending--
	}
	commands := m.queueChecks()
	if m.checkPending == 0 {
		m.checksDone = true
		m.recalcLayout()
		if m.options.Preview {
			m.result = DashboardResult{Status: DashboardPreview}
			return m, tea.Quit
		}
		if m.autoStartPending {
			m.autoStartPending = false
			m.phase = dashboardRunning
			m.follow = true
			m.recalcLayout()
			commands = append(commands, m.startExecution())
		}
	} else {
		m.refreshDetailContent()
	}
	return m, tea.Batch(commands...)
}

func (m *dashboardModel) activatePaneAt(y int) {
	listTop := 2
	detailTop := listTop + m.listHeight
	switch {
	case y >= listTop && y < detailTop:
		m.activePane = paneList
	case y >= detailTop && y < detailTop+m.detailHeight:
		m.activePane = paneDetails
	}
}

func (m *dashboardModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "v", "V":
		m.mouseEnabled = !m.mouseEnabled
		if m.mouseEnabled {
			return m, func() tea.Msg { return tea.EnableMouseCellMotion() }
		}
		return m, func() tea.Msg { return tea.DisableMouse() }
	case "tab":
		m.toggleActivePane()
		return m, nil
	case "up", "k":
		m.moveActivePane(-1)
		return m, nil
	case "down", "j":
		m.moveActivePane(1)
		return m, nil
	case " ":
		if m.activePane == paneDetails {
			m.pageDetails(1)
		} else {
			m.toggleSelection()
		}
		return m, nil
	case "right", "l":
		if m.activePane == paneList {
			m.expandSelection()
		}
		return m, nil
	case "left", "h":
		if m.activePane == paneList {
			m.collapseSelection()
		}
		return m, nil
	case "pgup":
		m.pageActivePane(-1)
		return m, nil
	case "pgdown":
		m.pageActivePane(1)
		return m, nil
	case "ctrl+c":
		return m.handleInterrupt()
	}

	switch m.phase {
	case dashboardPreview:
		switch key {
		case "esc", "q":
			if !m.checksDone {
				m.stopChecks()
			}
			m.result = DashboardResult{Status: DashboardPreview}
			return m, tea.Quit
		case "enter":
			if m.checksDone {
				m.result = DashboardResult{Status: DashboardPreview}
				return m, tea.Quit
			}
		}
	case dashboardReview:
		switch key {
		case "esc", "q":
			if !m.checksDone {
				m.stopChecks()
			}
			m.result = DashboardResult{Status: DashboardCanceled}
			return m, tea.Quit
		case "enter":
			if !m.checksDone {
				return m, nil
			}
			m.phase = dashboardRunning
			m.follow = true
			m.recalcLayout()
			return m, tea.Batch(m.startExecution(), m.spinner.Tick)
		}
	case dashboardDone:
		switch key {
		case "enter", "q", "esc":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *dashboardModel) handleInterrupt() (tea.Model, tea.Cmd) {
	if m.phase == dashboardDone {
		return m, tea.Quit
	}
	if !m.checksDone {
		m.stopChecks()
		m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
		return m, tea.Quit
	}
	switch m.phase {
	case dashboardPreview:
		m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
		return m, tea.Quit
	case dashboardReview:
		m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
		return m, tea.Quit
	case dashboardRunning:
		if !m.canceling {
			m.canceling = true
			m.interrupted = true
			m.refreshDetailContent()
			if m.cancel != nil {
				m.cancel()
			}
		}
	}
	return m, nil
}

func (m *dashboardModel) moveSelection(delta int) {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	next := clamp(m.cursor+delta, 0, len(rows)-1)
	if next == m.cursor {
		return
	}
	m.cursor = next
	m.follow = true
	m.refreshDetailContent()
}

func (m *dashboardModel) expandSelection() {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	m.cursor = clamp(m.cursor, 0, len(rows)-1)
	row := rows[m.cursor]
	if row.kind == rowItem {
		m.expandedApps[row.app] = true
		return
	}
	m.expandedApps[row.app] = true
	m.refreshDetailContent()
}

func (m *dashboardModel) toggleSelection() {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	m.cursor = clamp(m.cursor, 0, len(rows)-1)
	row := rows[m.cursor]
	m.expandedApps[row.app] = !m.expandedApps[row.app]
	if !m.expandedApps[row.app] {
		m.focusApp(row.app)
	}
	m.refreshDetailContent()
}

func (m *dashboardModel) collapseSelection() {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	m.cursor = clamp(m.cursor, 0, len(rows)-1)
	row := rows[m.cursor]
	m.expandedApps[row.app] = false
	m.focusApp(row.app)
	m.refreshDetailContent()
}

func (m *dashboardModel) focusApp(appIndex int) {
	rows := m.buildRows()
	for index, row := range rows {
		if row.kind == rowApp && row.app == appIndex {
			m.cursor = index
			return
		}
	}
	m.cursor = clamp(m.cursor, 0, max(0, len(rows)-1))
}

func (m *dashboardModel) selectItem(itemIndex int) {
	if itemIndex < 0 || itemIndex >= len(m.items) {
		return
	}
	appIndex := m.appForItem(itemIndex)
	if !m.expandedApps[appIndex] {
		m.focusApp(appIndex)
		m.follow = true
		m.refreshDetailContent()
		return
	}
	rows := m.buildRows()
	for index, row := range rows {
		if row.kind == rowItem && row.item == itemIndex {
			m.cursor = index
			break
		}
	}
	m.follow = true
	m.refreshDetailContent()
}

func (m *dashboardModel) selectedRow() (dashboardRow, bool) {
	rows := m.buildRows()
	if len(rows) == 0 {
		return dashboardRow{}, false
	}
	index := clamp(m.cursor, 0, len(rows)-1)
	return rows[index], true
}

func (m *dashboardModel) selectedItem() int {
	row, ok := m.selectedRow()
	if !ok || row.kind != rowItem {
		return -1
	}
	return row.item
}

func (m *dashboardModel) appForItem(itemIndex int) int {
	for _, itemRange := range m.ranges {
		if itemIndex >= itemRange.start && itemIndex < itemRange.end {
			return itemRange.app
		}
	}
	return 0
}

func (m *dashboardModel) startExecution() tea.Cmd {
	parent := m.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	m.execCtx = ctx
	m.cancel = cancel
	done := make(chan struct{})
	m.execDone = done
	executor := m.executor
	return func() tea.Msg {
		defer close(done)
		if executor == nil {
			return execFinishedMsg{}
		}
		return execFinishedMsg{err: executor(ctx, m.api)}
	}
}

func (m *dashboardModel) toggleActivePane() {
	if m.activePane == paneList {
		m.activePane = paneDetails
	} else {
		m.activePane = paneList
	}
}

func (m *dashboardModel) moveActivePane(delta int) {
	if m.activePane == paneDetails {
		m.scrollDetails(delta)
		return
	}
	m.moveSelection(delta)
}

func (m *dashboardModel) pageActivePane(direction int) {
	if m.activePane == paneDetails {
		m.pageDetails(direction)
		return
	}
	m.moveSelection(direction * max(1, m.listBody-1))
}

func (m *dashboardModel) scrollDetails(delta int) {
	if delta < 0 {
		m.viewport.LineUp(-delta)
	} else {
		m.viewport.LineDown(delta)
	}
	m.updateDetailFollow()
}

func (m *dashboardModel) pageDetails(direction int) {
	if direction < 0 {
		m.viewport.ViewUp()
	} else {
		m.viewport.ViewDown()
	}
	m.updateDetailFollow()
}

func (m *dashboardModel) updateDetailFollow() {
	if !m.usesDetailViewport() {
		m.follow = m.viewport.AtBottom()
	}
}

func (m *dashboardModel) handleExecFinished(msg execFinishedMsg) (tea.Model, tea.Cmd) {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.execDone != nil {
		m.execDone = nil
	}
	m.phase = dashboardDone
	interrupted := m.interrupted || m.canceling || errors.Is(msg.err, context.Canceled)
	err := msg.err
	if interrupted {
		err = context.Canceled
	}
	m.err = err

	failedIndex := -1
	for index, state := range m.states {
		switch state {
		case ItemRunning:
			if interrupted {
				m.states[index] = ItemUnknown
				m.logs[index].Add("Canceled")
			} else if err == nil {
				m.states[index] = ItemReady
			} else {
				m.states[index] = ItemFailed
				failedIndex = index
			}
		case ItemPending, ItemUnknown, ItemChecking, ItemCheckFailed:
			if err == nil && !interrupted {
				m.states[index] = ItemReady
				m.errors[index] = ""
			} else if state == ItemChecking {
				m.states[index] = ItemUnknown
			}
		}
	}
	if failedIndex == -1 {
		for index, state := range m.states {
			if state == ItemFailed {
				failedIndex = index
				break
			}
		}
	}
	if failedIndex == -1 && err != nil {
		for index, state := range m.states {
			if state == ItemCheckFailed {
				failedIndex = index
				break
			}
		}
	}
	if err != nil && !interrupted {
		if failedIndex >= 0 {
			m.logs[failedIndex].Add("Error: " + err.Error())
		} else {
			m.globalLog.Add("Error: " + err.Error())
		}
	}
	m.follow = true
	if failedIndex >= 0 {
		m.selectItem(failedIndex)
	}

	switch {
	case interrupted:
		m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
	case err != nil:
		m.result = DashboardResult{Status: DashboardFailed, Err: err}
	default:
		m.result = DashboardResult{Status: DashboardSuccess}
	}
	m.refreshDetailContent()
	if interrupted {
		return m, tea.Quit
	}
	return m, nil
}

func (m *dashboardModel) cancelExecution() {
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *dashboardModel) waitExecution() {
	if m.execDone != nil {
		<-m.execDone
		m.execDone = nil
	}
}

func (m *dashboardModel) stopChecks() {
	m.checksStopped = true
	m.cancelChecks()
}

func (m *dashboardModel) cancelChecks() {
	if m.cancelCheck != nil {
		m.cancelCheck()
		m.cancelCheck = nil
	}
}

func (m *dashboardModel) emit(msg tea.Msg) {
	if m.send != nil {
		m.send(msg)
	}
}

func (m *dashboardModel) writer(item int) io.Writer {
	if item == -1 {
		if m.globalWriter == nil {
			m.globalWriter = NewLineWriter(func(line string) {
				m.emit(logLineMsg{item: -1, line: line})
			})
		}
		return m.globalWriter
	}
	if item < 0 || item >= len(m.writers) {
		return io.Discard
	}
	if m.writers[item] == nil {
		index := item
		m.writers[item] = NewLineWriter(func(line string) {
			m.emit(logLineMsg{item: index, line: line})
		})
	}
	return m.writers[item]
}

func (m *dashboardModel) flushWriter(item int) {
	if item == -1 {
		if m.globalWriter != nil {
			m.globalWriter.Flush()
		}
		return
	}
	if item >= 0 && item < len(m.writers) && m.writers[item] != nil {
		m.writers[item].Flush()
	}
}

func (m *dashboardModel) recalcLayout() {
	if m.width <= 0 {
		m.width = 100
	}
	if m.height <= 0 {
		m.height = 30
	}
	contentHeight := max(8, m.height-4)
	m.listHeight = clamp(contentHeight*56/100, 5, 16)
	m.detailHeight = contentHeight - m.listHeight - 1
	if m.detailHeight < 5 {
		m.detailHeight = 5
		m.listHeight = max(5, contentHeight-m.detailHeight-1)
	}
	if m.listHeight < 5 {
		m.listHeight = max(3, contentHeight-m.detailHeight-1)
	}
	m.listBody = max(1, m.listHeight-3)
	m.detailBody = max(1, m.detailHeight-3)
	m.viewport.Width = max(8, m.width-4)
	if m.usesDetailViewport() {
		m.viewport.Width = max(8, m.viewport.Width-2)
	}
	m.viewport.Height = m.detailBody
	m.refreshDetailContent()
}

func (m *dashboardModel) refreshDetailContent() {
	innerWidth := max(8, m.viewport.Width)
	var lines []string
	if m.phase == dashboardRunning || m.phase == dashboardDone {
		lines = m.executionLines(innerWidth)
	} else {
		lines = m.detailLines(innerWidth)
	}
	plainLines := make([]string, len(lines))
	for index, line := range lines {
		plainLines[index] = ansi.Strip(line)
	}
	if !dashboardLinesEqual(m.detailPlainLines, plainLines) {
		m.selection = nil
		m.mouseDrag = nil
	}
	m.detailPlainLines = plainLines
	m.viewport.SetContent(strings.Join(lines, "\n"))
	if m.phase == dashboardRunning || m.phase == dashboardDone {
		if m.follow {
			m.viewport.GotoBottom()
		}
		return
	}
	m.viewport.GotoTop()
}

func (m *dashboardModel) View() string {
	width := m.width
	if width <= 0 {
		width = 100
	}
	height := m.height
	if height <= 0 {
		height = 30
	}
	header := m.theme.RenderTitleBar("dotkit", m.options.Title, m.phaseBadge(), width)
	meta := m.renderMetaLine(width)
	listCard := m.theme.CardBox(
		m.paneTitle("Apps", paneList),
		m.renderListBody(max(1, width-4)),
		width,
		m.listHeight,
		m.listBorderColor(),
	)
	detailCard := m.theme.CardBox(
		m.paneTitle(m.detailCardTitle(), paneDetails),
		m.renderDetailBody(max(1, width-4)),
		width,
		m.detailHeight,
		m.detailBorderColor(),
	)
	footer := m.theme.RenderFooter(width, m.footerHints()...)
	view := header + "\n" + meta + "\n" + listCard + "\n" + detailCard + "\n" + footer
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m *dashboardModel) paneTitle(title string, pane dashboardPane) string {
	glyph := "○"
	if m.activePane == pane {
		glyph = "●"
	}
	return glyph + " " + title
}

func (m *dashboardModel) phaseBadge() string {
	if !m.checksDone {
		return "Checking"
	}
	switch m.phase {
	case dashboardPreview:
		return "Preview"
	case dashboardReview:
		return "Review"
	case dashboardRunning:
		if m.canceling {
			return "Canceling"
		}
		return "Running"
	default:
		switch m.result.Status {
		case DashboardSuccess:
			return "Done"
		case DashboardFailed:
			return "Failed"
		default:
			return "Canceled"
		}
	}
}

func (m *dashboardModel) renderMetaLine(width int) string {
	hostLabel := strings.TrimSpace(strings.Join(m.options.Hosts, ", "))
	if hostLabel != "" {
		hostLabel += " · "
	}
	text := ""
	style := m.theme.Text
	if !m.checksDone {
		style = m.theme.Accent
		text = hostLabel + "Checking packages and configs..."
	} else {
		switch m.phase {
		case dashboardPreview:
			style = m.theme.Accent
			text = hostLabel + "Checks complete · preview mode; no files will be changed"
		case dashboardReview:
			text = hostLabel + "Checks complete · waiting for confirmation"
		case dashboardRunning:
			if m.canceling {
				style = m.theme.Warning
				text = hostLabel + "Canceling and cleaning up"
			} else {
				style = m.theme.Accent
				text = hostLabel + "Running"
			}
		case dashboardDone:
			switch m.result.Status {
			case DashboardSuccess:
				style = m.theme.Success
				text = hostLabel + "Completed"
			case DashboardFailed:
				style = m.theme.Error
				text = hostLabel + "Failed"
				if m.err != nil {
					text += " · " + m.err.Error()
				}
			default:
				style = m.theme.Warning
				text = hostLabel + "Canceled"
			}
		}
	}
	return style.Render(ansi.Truncate(text, width, "…"))
}

func (m *dashboardModel) listBorderColor() lipgloss.AdaptiveColor {
	if !m.checksDone || (m.phase == dashboardRunning && !m.canceling) {
		return m.theme.Palette.BorderFocus
	}
	if m.phase == dashboardDone && m.result.Status == DashboardFailed {
		return m.theme.Palette.Error
	}
	return m.theme.Palette.Border
}

func (m *dashboardModel) detailBorderColor() lipgloss.AdaptiveColor {
	itemIndex := m.selectedItem()
	if itemIndex < 0 {
		if m.phase == dashboardDone && m.result.Status == DashboardFailed {
			return m.theme.Palette.Error
		}
		return m.theme.Palette.Border
	}
	switch m.states[itemIndex] {
	case ItemRunning, ItemChecking:
		return m.theme.Palette.BorderFocus
	case ItemReady:
		return m.theme.Palette.Success
	case ItemCheckFailed, ItemFailed:
		return m.theme.Palette.Error
	case ItemPending:
		return m.theme.Palette.Warning
	default:
		return m.theme.Palette.Border
	}
}

func (m *dashboardModel) detailCardTitle() string {
	if m.phase != dashboardRunning && m.phase != dashboardDone {
		return "Details"
	}
	itemIndex := m.selectedItem()
	if itemIndex < 0 {
		return "Execution log"
	}
	item := m.items[itemIndex]
	return "Log · " + item.displayName()
}

func (m *dashboardModel) footerHints() []KeyHint {
	nav := []KeyHint{
		{Key: "↑/↓", Label: "Select"},
		{Key: "space", Label: "Expand"},
		{Key: "tab", Label: "Details"},
		{Key: "double-click", Label: "Copy"},
	}
	if m.activePane == paneDetails {
		nav = []KeyHint{
			{Key: "↑/↓", Label: "Scroll"},
			{Key: "tab", Label: "Apps"},
			{Key: "double-click", Label: "Copy"},
		}
	}
	if !m.checksDone {
		if m.options.Preview {
			return append(nav,
				KeyHint{Key: "checking", Label: "Please wait"},
				KeyHint{Key: "esc/q", Label: "Exit"},
			)
		}
		return append(nav,
			KeyHint{Key: "checking", Label: "Please wait"},
			KeyHint{Key: "ctrl+c", Label: "Cancel checks"},
		)
	}
	if m.phase == dashboardReview && m.options.AutoStart {
		return append(nav, KeyHint{Key: "preparing", Label: "Please wait"})
	}
	switch m.phase {
	case dashboardPreview:
		return append(nav,
			KeyHint{Key: "esc/q", Label: "Exit"},
		)
	case dashboardReview:
		return append(nav,
			KeyHint{Key: "enter", Label: "Run"},
			KeyHint{Key: "esc/q", Label: "Cancel"},
		)
	case dashboardRunning:
		return append(nav,
			KeyHint{Key: "ctrl+c", Label: "Cancel"},
		)
	default:
		return append(nav,
			KeyHint{Key: "enter/q", Label: "Exit"},
		)
	}
}

type dashboardRowKind int

const (
	rowApp dashboardRowKind = iota
	rowItem
)

type dashboardRow struct {
	kind   dashboardRowKind
	app    int
	item   int
	expand bool
}

func (m *dashboardModel) buildRows() []dashboardRow {
	rows := make([]dashboardRow, 0, len(m.items)+len(m.apps))
	for _, itemRange := range m.ranges {
		expanded := m.expandedApps[itemRange.app]
		rows = append(rows, dashboardRow{
			kind:   rowApp,
			app:    itemRange.app,
			item:   -1,
			expand: expanded,
		})
		if !expanded {
			continue
		}
		for itemIndex := itemRange.start; itemIndex < itemRange.end; itemIndex++ {
			rows = append(rows, dashboardRow{
				kind: rowItem,
				app:  itemRange.app,
				item: itemIndex,
			})
		}
	}
	return rows
}

func (m *dashboardModel) renderListBody(innerWidth int) []string {
	rows := m.buildRows()
	if len(rows) == 0 {
		return []string{m.theme.Muted.Render("No packages or configs declared.")}
	}
	visible := max(1, m.listBody)
	start := 0
	if len(rows) > visible {
		selected := clamp(m.cursor, 0, len(rows)-1)
		start = clamp(selected-visible/2, 0, len(rows)-visible)
	}
	end := min(len(rows), start+visible)
	lines := make([]string, 0, end-start)
	for index := start; index < end; index++ {
		row := rows[index]
		selected := index == clamp(m.cursor, 0, len(rows)-1)
		if row.kind == rowApp {
			lines = append(lines, m.renderAppRow(row.app, innerWidth, selected))
		} else {
			lines = append(lines, m.renderItemRow(row.item, innerWidth, selected))
		}
	}
	return lines
}

func (m *dashboardModel) renderAppRow(appIndex int, innerWidth int, selected bool) string {
	if appIndex < 0 || appIndex >= len(m.apps) {
		return ""
	}
	expanded := m.expandedApps[appIndex]
	glyph := "▸"
	if expanded {
		glyph = "▾"
	}
	prefix := glyph
	if m.appBusy(appIndex) {
		prefix = glyph + " " + ansi.Strip(m.spinner.View())
	}
	appName := strings.TrimSpace(m.apps[appIndex].Name)
	if appName == "" {
		appName = "App"
	}
	left := prefix + " " + appName
	summary := m.appSummary(appIndex)
	leftWidth := innerWidth - ansi.StringWidth(summary) - 1
	if leftWidth < 4 {
		leftWidth = 4
	}
	left = ansi.Truncate(left, leftWidth, "…")
	gap := max(1, innerWidth-ansi.StringWidth(left)-ansi.StringWidth(summary))
	raw := left + strings.Repeat(" ", gap) + summary
	if selected {
		return m.theme.SelectedText.Width(innerWidth).Render(padRightWidth(raw, innerWidth))
	}
	return m.theme.Accent.Render(left) +
		m.theme.Muted.Render(strings.Repeat(" ", gap)+summary)
}

func (m *dashboardModel) appBusy(appIndex int) bool {
	for _, itemRange := range m.ranges {
		if itemRange.app != appIndex {
			continue
		}
		for itemIndex := itemRange.start; itemIndex < itemRange.end; itemIndex++ {
			switch m.states[itemIndex] {
			case ItemChecking, ItemRunning:
				return true
			}
		}
	}
	return false
}

func (m *dashboardModel) appSummary(appIndex int) string {
	packages, packagesReady, packagesChecking := 0, 0, false
	configs, configsReady, configsChecking := 0, 0, false
	for _, itemRange := range m.ranges {
		if itemRange.app != appIndex {
			continue
		}
		for itemIndex := itemRange.start; itemIndex < itemRange.end; itemIndex++ {
			item := m.items[itemIndex]
			state := m.states[itemIndex]
			if item.Kind == ItemPackage {
				packages++
				if state == ItemChecking {
					packagesChecking = true
				} else if state == ItemReady {
					packagesReady++
				}
				continue
			}
			if item.Kind == ItemHook {
				continue
			}
			configs++
			if state == ItemChecking {
				configsChecking = true
			} else if state == ItemReady {
				configsReady++
			}
		}
	}
	packageValue := strconv.Itoa(packagesReady)
	if packagesChecking {
		packageValue = "…"
	}
	configValue := strconv.Itoa(configsReady)
	if configsChecking {
		configValue = "…"
	}
	return fmt.Sprintf(
		"Packages %s/%d  Configs %s/%d",
		packageValue,
		packages,
		configValue,
		configs,
	)
}

type dashboardItemColumns struct {
	indent int
	gap    int
	name   int
	meta   int
	state  int
}

func (m *dashboardModel) itemColumns(innerWidth int) dashboardItemColumns {
	columns := dashboardItemColumns{indent: 4, gap: 2, meta: 8, state: 8}
	for itemIndex, item := range m.items {
		columns.meta = max(columns.meta, ansi.StringWidth(item.metaLabel()))
		columns.state = max(columns.state, ansi.StringWidth(m.stateCell(itemIndex)))
	}
	columns.meta = min(columns.meta, 16)
	columns.state = min(columns.state, 18)
	fixed := columns.indent + columns.gap*2 + columns.meta + columns.state
	columns.name = max(4, innerWidth-fixed)
	if columns.name < 6 {
		columns.meta = max(4, columns.meta-(6-columns.name))
		columns.name = max(
			4,
			innerWidth-columns.indent-columns.gap*2-columns.meta-columns.state,
		)
	}
	return columns
}

func (m *dashboardModel) renderItemRow(itemIndex int, innerWidth int, selected bool) string {
	if itemIndex < 0 || itemIndex >= len(m.items) {
		return ""
	}
	item := m.items[itemIndex]
	columns := m.itemColumns(innerWidth)
	name := truncateDashboardPath(item.displayName(), columns.name)
	meta := ansi.Truncate(item.metaLabel(), columns.meta, "…")
	stateCell := ansi.Truncate(m.stateCell(itemIndex), columns.state, "…")

	indent := strings.Repeat(" ", columns.indent)
	nameCell := padDashboardCell(name, columns.name)
	metaCell := padDashboardCell(meta, columns.meta)
	stateCell = padDashboardCell(stateCell, columns.state)
	gap := strings.Repeat(" ", columns.gap)

	if selected {
		background := m.theme.Palette.AccentSoft
		selectedText := m.theme.Text.Background(background)
		selectedMeta := m.theme.Muted.Background(background)
		selectedState := m.itemStateStyle(m.states[itemIndex]).Background(background)
		line := selectedText.Render(indent+nameCell+gap) +
			selectedMeta.Render(metaCell+gap) +
			selectedState.Render(stateCell)
		return ansi.Truncate(line, innerWidth, "…")
	}
	line := indent +
		m.theme.Text.Render(nameCell) + gap +
		m.theme.Muted.Render(metaCell) + gap +
		m.itemStateStyle(m.states[itemIndex]).Render(stateCell)
	return ansi.Truncate(line, innerWidth, "…")
}

func (m *dashboardModel) stateCell(itemIndex int) string {
	if itemIndex < 0 || itemIndex >= len(m.items) {
		return ""
	}
	state := m.states[itemIndex]
	return m.stateGlyph(state) + " " + m.stateLabel(itemIndex, state)
}

func (m *dashboardModel) stateGlyph(state ItemState) string {
	switch state {
	case ItemChecking, ItemRunning:
		return ansi.Strip(m.spinner.View())
	case ItemReady:
		return "●"
	case ItemCheckFailed, ItemFailed:
		return "✕"
	case ItemUnknown:
		return "?"
	default:
		return "○"
	}
}

func (m *dashboardModel) stateLabel(itemIndex int, state ItemState) string {
	item := m.items[itemIndex]
	switch state {
	case ItemChecking:
		return "Checking"
	case ItemRunning:
		return item.runningLabel()
	case ItemReady:
		return item.readyLabel()
	case ItemPending:
		return item.pendingLabel()
	case ItemUnknown:
		return "Unknown"
	case ItemCheckFailed:
		return "Check failed"
	default:
		return item.failedLabel()
	}
}

func (m *dashboardModel) itemStateStyle(state ItemState) lipgloss.Style {
	switch state {
	case ItemReady:
		return m.theme.Success
	case ItemPending:
		return m.theme.Warning
	case ItemChecking, ItemRunning:
		return m.theme.Info
	case ItemCheckFailed, ItemFailed:
		return m.theme.Error
	default:
		return m.theme.Muted
	}
}

func (item PlanItem) displayName() string {
	if name := strings.TrimSpace(item.Name); name != "" {
		return name
	}
	if target := strings.TrimSpace(item.Target); target != "" {
		return compactHomePath(target)
	}
	return "—"
}

func (item PlanItem) metaLabel() string {
	if item.Kind == ItemPackage {
		if manager := strings.TrimSpace(item.Manager); manager != "" {
			return manager
		}
		return "—"
	}
	if item.Kind == ItemHook {
		return "Hook"
	}
	return item.fileTypeLabel()
}

func (item PlanItem) fileTypeLabel() string {
	switch {
	case item.Encrypted:
		return "encrypt"
	case item.Template:
		return "template"
	default:
		return "file"
	}
}

var defaultItemLabels = map[ItemKind]ItemLabels{
	ItemConfig: {
		Ready:   "Synced",
		Pending: "Pending",
		Running: "Deploying",
		Failed:  "Deploy failed",
	},
	ItemPackage: {
		Ready:   "Installed",
		Pending: "Not installed",
		Running: "Installing",
		Failed:  "Install failed",
	},
	ItemHook: {
		Ready:   "Executed",
		Pending: "Pending",
		Running: "Running",
		Failed:  "Failed",
	},
}

func (item PlanItem) resolvedLabels() ItemLabels {
	labels, ok := defaultItemLabels[item.Kind]
	if !ok {
		labels = defaultItemLabels[ItemConfig]
	}
	overrideLabel(&labels.Ready, item.Labels.Ready)
	overrideLabel(&labels.Pending, item.Labels.Pending)
	overrideLabel(&labels.Running, item.Labels.Running)
	overrideLabel(&labels.Failed, item.Labels.Failed)
	return labels
}

func overrideLabel(target *string, value string) {
	if strings.TrimSpace(value) != "" {
		*target = value
	}
}

func (item PlanItem) readyLabel() string {
	return item.resolvedLabels().Ready
}

func (item PlanItem) pendingLabel() string {
	return item.resolvedLabels().Pending
}

func (item PlanItem) runningLabel() string {
	return item.resolvedLabels().Running
}

func (item PlanItem) failedLabel() string {
	return item.resolvedLabels().Failed
}

func compactHomePath(path string) string {
	clean := strings.TrimRight(path, `/\`)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return clean
	}
	home = strings.TrimRight(home, `/\`)
	if clean == home {
		return "~"
	}
	if strings.HasPrefix(clean, home+"/") || strings.HasPrefix(clean, home+`\`) {
		return "~" + clean[len(home):]
	}
	return clean
}

func (m *dashboardModel) renderDetailBody(innerWidth int) []string {
	showScrollbar := m.usesDetailViewport() && m.viewport.TotalLineCount() > m.detailBody
	contentWidth := innerWidth
	if m.usesDetailViewport() {
		contentWidth = max(1, innerWidth-2)
	}
	viewportLines := strings.Split(m.viewport.View(), "\n")
	if len(viewportLines) > m.detailBody {
		viewportLines = viewportLines[:m.detailBody]
	}
	lines := make([]string, 0, m.detailBody)
	for offset, line := range viewportLines {
		line = ansi.Truncate(line, contentWidth, "…")
		if start, end, ok := m.selectionCellsOnLine(m.viewport.YOffset+offset, contentWidth); ok {
			line = dashboardHighlightCells(line, start, end)
		}
		lines = append(lines, line)
	}
	for len(lines) < min(1, m.detailBody) {
		lines = append(lines, "")
	}
	if showScrollbar {
		scrollbar := m.detailScrollbar()
		for len(lines) < m.detailBody {
			lines = append(lines, "")
		}
		for index := range lines {
			lines[index] = padRightWidth(lines[index], contentWidth) + " " + scrollbar[index]
		}
	}
	return lines
}

func (m *dashboardModel) usesDetailViewport() bool {
	return m.phase != dashboardRunning && m.phase != dashboardDone
}

func (m *dashboardModel) detailScrollbar() []string {
	total := m.viewport.TotalLineCount()
	visible := m.detailBody
	thumbHeight := max(1, visible*visible/total)
	thumbHeight = min(thumbHeight, visible)
	maxStart := visible - thumbHeight
	maxOffset := max(1, total-visible)
	start := (m.viewport.YOffset*maxStart + maxOffset/2) / maxOffset
	start = clamp(start, 0, maxStart)

	bar := make([]string, visible)
	for index := range bar {
		if index >= start && index < start+thumbHeight {
			bar[index] = m.theme.Accent.Render(dashboardScrollThumb)
		} else {
			bar[index] = m.theme.Muted.Render(dashboardScrollTrack)
		}
	}
	return bar
}

func (m *dashboardModel) detailLines(innerWidth int) []string {
	row, ok := m.selectedRow()
	if !ok {
		return []string{m.theme.Muted.Render("No declarations to display.")}
	}
	if row.kind == rowApp {
		return m.appDetailLines(row.app, innerWidth)
	}
	return m.itemDetailLines(row.item, innerWidth)
}

func (m *dashboardModel) appDetailLines(appIndex int, innerWidth int) []string {
	if appIndex < 0 || appIndex >= len(m.apps) {
		return nil
	}
	name := strings.TrimSpace(m.apps[appIndex].Name)
	if name == "" {
		name = "App"
	}
	lines := []string{
		m.theme.Heading.Render(ansi.Truncate(name, innerWidth, "…")),
		m.theme.Text.Render(ansi.Truncate(m.appSummary(appIndex), innerWidth, "…")),
	}
	if m.phase == dashboardPreview {
		lines = append(lines, m.theme.Muted.Render("Preview mode will not modify any files."))
	} else {
		hint := "Use ←/→ or space to toggle the selected app; select an item to view its details."
		for _, line := range wrapPlain(hint, innerWidth) {
			lines = append(lines, m.theme.Muted.Render(line))
		}
	}
	return lines
}

func (m *dashboardModel) itemDetailLines(itemIndex int, innerWidth int) []string {
	if itemIndex < 0 || itemIndex >= len(m.items) {
		return nil
	}
	item := m.items[itemIndex]
	lines := []string{
		m.theme.Heading.Render(ansi.Truncate(item.Kind.String()+" · "+item.displayName(), innerWidth, "…")),
		m.theme.Muted.Render("Status  ") + m.itemStateStyle(m.states[itemIndex]).Render(m.stateLabel(itemIndex, m.states[itemIndex])),
	}
	if item.Kind == ItemPackage {
		lines = appendDetailField(lines, "Manager", item.Manager, innerWidth, m.theme.Muted, m.theme.Text)
		if len(item.Args) > 0 {
			lines = appendDetailField(lines, "Args", strings.Join(item.Args, " "), innerWidth, m.theme.Muted, m.theme.Text)
		}
		if strings.TrimSpace(item.Note) != "" {
			lines = appendDetailField(lines, "Note", item.Note, innerWidth, m.theme.Muted, m.theme.Text)
		}
	} else if item.Kind == ItemHook {
		if strings.TrimSpace(item.Command) != "" {
			lines = appendDetailField(lines, "Command", item.Command, innerWidth, m.theme.Muted, m.theme.Text)
		}
		if strings.TrimSpace(item.Note) != "" {
			lines = appendDetailField(lines, "Note", item.Note, innerWidth, m.theme.Muted, m.theme.Text)
		}
	} else {
		template := "No"
		if item.Template {
			template = "Yes"
		}
		lines = appendDetailField(lines, "Template", template, innerWidth, m.theme.Muted, m.theme.Text)
		if item.Encrypted {
			lines = appendDetailField(lines, "Encrypted", "Yes", innerWidth, m.theme.Muted, m.theme.Text)
		} else {
			lines = appendDetailField(lines, "Encrypted", "No", innerWidth, m.theme.Muted, m.theme.Text)
		}
		if strings.TrimSpace(item.Permissions) != "" {
			lines = appendDetailField(lines, "Permissions", item.Permissions, innerWidth, m.theme.Muted, m.theme.Text)
		}
		if len(item.Excludes) > 0 {
			lines = appendDetailField(
				lines,
				"Excludes",
				strings.Join(item.Excludes, ", "),
				innerWidth,
				m.theme.Muted,
				m.theme.Text,
			)
		}
		if strings.TrimSpace(item.Note) != "" {
			lines = appendDetailField(lines, "Note", item.Note, innerWidth, m.theme.Muted, m.theme.Text)
		}
	}
	if errorText := strings.TrimSpace(m.errors[itemIndex]); errorText != "" {
		lines = appendDetailField(lines, "Error", errorText, innerWidth, m.theme.Error, m.theme.Error)
	}
	if item.Kind == ItemConfig {
		sourcePath := strings.TrimSpace(item.SourcePath)
		if sourcePath == "" {
			sourcePath = strings.TrimSpace(item.Source)
		}
		if sourcePath != "" {
			lines = appendDetailField(lines, "Source", sourcePath, innerWidth, m.theme.Muted, m.theme.Text)
		}
		if strings.TrimSpace(item.Target) != "" {
			lines = appendDetailField(lines, "Target", item.Target, innerWidth, m.theme.Muted, m.theme.Text)
		}
	}
	return lines
}

func appendDetailField(
	lines []string,
	label, value string,
	width int,
	labelStyle, valueStyle lipgloss.Style,
) []string {
	prefix := strings.TrimSpace(label) + "  "
	prefixWidth := ansi.StringWidth(prefix)
	valueWidth := max(8, width-prefixWidth)
	wrapped := wrapPlain(strings.TrimSpace(value), valueWidth)
	if len(wrapped) == 0 {
		wrapped = []string{"—"}
	}
	for index, line := range wrapped {
		if index == 0 {
			lines = append(lines, labelStyle.Render(prefix)+valueStyle.Render(line))
		} else {
			lines = append(lines, strings.Repeat(" ", prefixWidth)+valueStyle.Render(line))
		}
	}
	return lines
}

func (m *dashboardModel) executionLines(innerWidth int) []string {
	itemIndex := m.selectedItem()
	if itemIndex < 0 {
		lines := []string{m.theme.Heading.Render("Execution log")}
		if m.globalLog != nil && len(m.globalLog.Lines()) > 0 {
			for _, line := range m.globalLog.Lines() {
				for _, wrapped := range wrapPlain(line, innerWidth) {
					lines = append(lines, m.theme.Text.Render(wrapped))
				}
			}
		}
		if m.canceling {
			lines = append(lines, m.theme.Warning.Render("Canceling and cleaning up..."))
		} else if len(lines) == 1 {
			lines = append(lines, m.theme.Muted.Render("Select a package or config to view its log."))
		}
		return lines
	}
	item := m.items[itemIndex]
	lines := []string{
		m.theme.Heading.Render(ansi.Truncate(item.Kind.String()+" · "+item.displayName(), innerWidth, "…")),
		m.theme.Muted.Render("Status  ") + m.itemStateStyle(m.states[itemIndex]).Render(m.stateLabel(itemIndex, m.states[itemIndex])),
		m.theme.Divider.Render(strings.Repeat("─", max(1, innerWidth))),
	}
	buffer := m.logs[itemIndex]
	if buffer != nil && len(buffer.Lines()) > 0 {
		for _, line := range buffer.Lines() {
			for _, wrapped := range wrapPlain(line, innerWidth) {
				lines = append(lines, m.theme.Text.Render(wrapped))
			}
		}
		return lines
	}
	if m.globalLog != nil && len(m.globalLog.Lines()) > 0 {
		for _, line := range m.globalLog.Lines() {
			for _, wrapped := range wrapPlain(line, innerWidth) {
				lines = append(lines, m.theme.Text.Render(wrapped))
			}
		}
		return lines
	}
	if m.canceling {
		lines = append(lines, m.theme.Warning.Render("Canceling and cleaning up..."))
		return lines
	}
	switch m.states[itemIndex] {
	case ItemRunning:
		lines = append(lines, m.theme.Accent.Render("Running..."))
	case ItemPending, ItemUnknown:
		lines = append(lines, m.theme.Muted.Render("Waiting to run..."))
	case ItemFailed, ItemCheckFailed:
		lines = append(lines, m.theme.Error.Render("Operation failed."))
	default:
		lines = append(lines, m.theme.Muted.Render("(no output)"))
	}
	return lines
}

func padDashboardCell(text string, width int) string {
	text = ansi.Truncate(text, max(1, width), "…")
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

func padRightWidth(text string, width int) string {
	text = ansi.Truncate(text, max(1, width), "…")
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

func truncateDashboardPath(path string, width int) string {
	if width <= 0 || ansi.StringWidth(path) <= width {
		return path
	}
	if width == 1 {
		return "…"
	}
	trimmed := strings.TrimRight(path, `/\`)
	if last := strings.LastIndexAny(trimmed, `/\`); last > 0 {
		tailStart := last
		if previous := strings.LastIndexAny(trimmed[:last], `/\`); previous >= 0 {
			tailStart = previous
		}
		tail := trimmed[tailStart:]
		if ansi.StringWidth(tail)+1 < width {
			prefixWidth := width - ansi.StringWidth(tail) - 1
			return ansi.Truncate(path, prefixWidth, "") + "…" + tail
		}
	}
	return ansi.Truncate(path, width, "…")
}

func wrapPlain(text string, width int) []string {
	if width < 4 {
		width = 4
	}
	var result []string
	for _, paragraph := range strings.Split(text, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			result = append(result, "")
			continue
		}
		line := words[0]
		if ansi.StringWidth(line) > width {
			chunks := wrapToken(line, width)
			if len(chunks) > 0 {
				result = append(result, chunks[:len(chunks)-1]...)
				line = chunks[len(chunks)-1]
			}
		}
		for _, word := range words[1:] {
			if ansi.StringWidth(line)+1+ansi.StringWidth(word) > width {
				result = append(result, line)
				if ansi.StringWidth(word) > width {
					chunks := wrapToken(word, width)
					if len(chunks) > 0 {
						result = append(result, chunks[:len(chunks)-1]...)
						line = chunks[len(chunks)-1]
						continue
					}
				}
				line = word
				continue
			}
			line += " " + word
		}
		result = append(result, line)
	}
	return result
}

func wrapToken(token string, width int) []string {
	if width < 1 {
		width = 1
	}
	var chunks []string
	var builder strings.Builder
	currentWidth := 0
	for _, r := range token {
		runeWidth := ansi.StringWidth(string(r))
		if currentWidth > 0 && currentWidth+runeWidth > width {
			chunks = append(chunks, builder.String())
			builder.Reset()
			currentWidth = 0
		}
		builder.WriteRune(r)
		currentWidth += runeWidth
	}
	if builder.Len() > 0 {
		chunks = append(chunks, builder.String())
	}
	return chunks
}
