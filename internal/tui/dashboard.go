package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var ErrCanceled = errors.New("operation canceled")

type TaskState int

const (
	TaskPending TaskState = iota
	TaskRunning
	TaskSuccess
	TaskFailed
	TaskSkipped
	TaskWarning
)

func (s TaskState) Label() string {
	switch s {
	case TaskRunning:
		return "运行中"
	case TaskSuccess:
		return "完成"
	case TaskFailed:
		return "失败"
	case TaskSkipped:
		return "已跳过"
	case TaskWarning:
		return "警告"
	default:
		return "待执行"
	}
}

type Task struct {
	ID          string
	App         string
	Group       string
	Description string
	Kind        string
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
	Writer(task int) io.Writer
	Flush(task int)
	Log(task int, format string, args ...any)
	SetState(task int, state TaskState)
	RunInteractive(ctx context.Context, task int, cmd *exec.Cmd) error
}

type DashboardExecutor func(ctx context.Context, api DashboardExecAPI) error

type dashboardPhase int

const (
	dashboardReview dashboardPhase = iota
	dashboardRunning
	dashboardDone
	dashboardPreview
)

type taskStateMsg struct {
	task  int
	state TaskState
}

type logLineMsg struct {
	task int
	line string
}

type execFinishedMsg struct {
	err error
}

type runInteractiveMsg struct {
	task int
	cmd  *exec.Cmd
	done chan error
}

type interactiveFinishedMsg struct {
	task int
	err  error
}

type dashboardModel struct {
	theme   Theme
	options DashboardOptions
	tasks   []Task
	states  []TaskState
	logs    []*LogBuffer
	writers []*LineWriter

	cursor           int
	expandedApps     map[int]bool
	expandedSections map[int]bool
	phase            dashboardPhase
	result           DashboardResult
	err              error

	parentCtx context.Context
	execCtx   context.Context
	cancel    context.CancelFunc
	executor  DashboardExecutor
	api       *dashboardAPI
	send      func(tea.Msg)
	execDone  chan struct{}

	spinner  spinner.Model
	viewport viewport.Model

	width  int
	height int

	wide         bool
	taskWidth    int
	taskHeight   int
	logWidth     int
	logHeight    int
	taskBody     int
	logBody      int
	logViewportH int

	logFollow         bool
	canceling         bool
	interrupted       bool
	interactiveActive bool
}

type dashboardAPI struct {
	model *dashboardModel
}

func (a *dashboardAPI) Writer(task int) io.Writer {
	return a.model.writer(task)
}

func (a *dashboardAPI) Flush(task int) {
	a.model.flushWriter(task)
}

func (a *dashboardAPI) Log(task int, format string, args ...any) {
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		a.model.emit(logLineMsg{task: task, line: line})
	}
}

func (a *dashboardAPI) SetState(task int, state TaskState) {
	a.model.emit(taskStateMsg{task: task, state: state})
}

func (a *dashboardAPI) RunInteractive(ctx context.Context, task int, cmd *exec.Cmd) error {
	done := make(chan error, 1)
	a.model.emit(runInteractiveMsg{task: task, cmd: cmd, done: done})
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
	tasks []Task,
	executor DashboardExecutor,
) (DashboardResult, error) {
	if options.Input == nil {
		options.Input = os.Stdin
	}
	if options.Output == nil {
		options.Output = os.Stdout
	}
	model := newDashboardModel(options, tasks, executor)
	model.parentCtx = ctx
	program := tea.NewProgram(
		model,
		tea.WithAltScreen(),
		tea.WithInput(options.Input),
		tea.WithOutput(options.Output),
	)
	model.send = program.Send
	final, err := program.Run()
	if err != nil {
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
	tasks []Task,
	executor DashboardExecutor,
) *dashboardModel {
	theme := DefaultTheme()
	phase := dashboardReview
	if options.Preview {
		phase = dashboardPreview
	} else if options.AutoStart {
		phase = dashboardRunning
	}
	model := &dashboardModel{
		theme:            theme,
		options:          options,
		tasks:            append([]Task(nil), tasks...),
		states:           make([]TaskState, len(tasks)),
		logs:             make([]*LogBuffer, len(tasks)),
		writers:          make([]*LineWriter, len(tasks)),
		expandedApps:     make(map[int]bool),
		expandedSections: make(map[int]bool),
		phase:            phase,
		executor:         executor,
		width:            100,
		height:           30,
		logFollow:        true,
	}
	model.api = &dashboardAPI{model: model}
	for index := range model.logs {
		model.logs[index] = NewLogBuffer(MaxTaskLogLines)
	}
	model.spinner = spinner.New(
		spinner.WithSpinner(spinner.MiniDot),
		spinner.WithStyle(theme.Accent),
	)
	model.viewport = viewport.New(40, 10)
	model.viewport.MouseWheelEnabled = false
	if phase == dashboardPreview {
		model.result = DashboardResult{Status: DashboardPreview}
	}
	model.recalcLayout()
	return model
}

func (m *dashboardModel) Init() tea.Cmd {
	if m.phase == dashboardRunning {
		return tea.Batch(m.startExecution(), m.spinner.Tick)
	}
	return nil
}

func (m *dashboardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalcLayout()
		return m, nil
	case spinner.TickMsg:
		if m.phase != dashboardRunning {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case tea.KeyMsg:
		return m.handleKey(msg)
	case taskStateMsg:
		if msg.task < 0 || msg.task >= len(m.states) {
			return m, nil
		}
		m.states[msg.task] = msg.state
		if msg.state == TaskRunning && !m.canceling {
			m.selectTask(msg.task)
		}
		if msg.state == TaskFailed {
			m.selectTask(msg.task)
		}
		return m, nil
	case logLineMsg:
		if msg.task < 0 || msg.task >= len(m.logs) {
			return m, nil
		}
		m.logs[msg.task].Add(msg.line)
		if m.selectedTask() == msg.task {
			m.refreshLogContent()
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
		m.interactiveActive = true
		return m, tea.ExecProcess(msg.cmd, func(err error) tea.Msg {
			select {
			case msg.done <- err:
			default:
			}
			return interactiveFinishedMsg{task: msg.task, err: err}
		})
	case interactiveFinishedMsg:
		m.interactiveActive = false
		return m, nil
	}
	return m, nil
}

func (m *dashboardModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "up", "k":
		m.moveSelection(-1)
		return m, nil
	case "down", "j":
		m.moveSelection(1)
		return m, nil
	case " ", "right", "l":
		m.expandSelection()
		return m, nil
	case "left", "h":
		m.collapseSelection()
		return m, nil
	case "pgup":
		m.viewport.ViewUp()
		m.logFollow = false
		return m, nil
	case "pgdown":
		m.viewport.ViewDown()
		m.logFollow = m.viewport.AtBottom()
		return m, nil
	}
	switch m.phase {
	case dashboardPreview:
		switch key {
		case "ctrl+c":
			m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
			return m, tea.Quit
		case "esc", "q", "enter":
			m.result = DashboardResult{Status: DashboardPreview}
			return m, tea.Quit
		}
	case dashboardReview:
		switch key {
		case "ctrl+c":
			m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
			return m, tea.Quit
		case "esc", "q":
			m.result = DashboardResult{Status: DashboardCanceled}
			return m, tea.Quit
		case "enter":
			m.phase = dashboardRunning
			m.logFollow = true
			m.recalcLayout()
			return m, tea.Batch(m.startExecution(), m.spinner.Tick)
		}
	case dashboardRunning:
		switch key {
		case "ctrl+c":
			if !m.canceling {
				m.canceling = true
				m.interrupted = true
				m.refreshLogContent()
				if m.cancel != nil {
					m.cancel()
				}
			}
			return m, nil
		}
	case dashboardDone:
		switch key {
		case "enter", "q", "esc", "ctrl+c":
			return m, tea.Quit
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
	m.logFollow = true
	m.refreshLogContent()
}

func (m *dashboardModel) expandSelection() {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	m.cursor = clamp(m.cursor, 0, len(rows)-1)
	row := rows[m.cursor]
	switch row.kind {
	case rowApp:
		m.expandedApps[row.groupStart] = true
	case rowSection:
		m.expandedSections[row.groupStart] = true
	default:
		return
	}
	m.refreshLogContent()
}

func (m *dashboardModel) collapseSelection() {
	rows := m.buildRows()
	if len(rows) == 0 {
		return
	}
	m.cursor = clamp(m.cursor, 0, len(rows)-1)
	row := rows[m.cursor]
	switch row.kind {
	case rowApp:
		m.expandedApps[row.groupStart] = false
	case rowSection:
		if row.expanded {
			m.expandedSections[row.groupStart] = false
			return
		}
		appStart, _ := m.taskGroupStarts(row.groupStart)
		m.focusGroup(rowApp, appStart)
	case rowTask:
		_, sectionStart := m.taskGroupStarts(row.taskIndex)
		m.expandedSections[sectionStart] = false
		m.focusGroup(rowSection, sectionStart)
	}
	m.refreshLogContent()
}

func (m *dashboardModel) focusGroup(kind dashboardRowKind, groupStart int) {
	rows := m.buildRows()
	for index, row := range rows {
		if row.kind == kind && row.groupStart == groupStart {
			m.cursor = index
			return
		}
	}
	m.cursor = clamp(m.cursor, 0, max(0, len(rows)-1))
}

func (m *dashboardModel) selectTask(taskIndex int) {
	if taskIndex < 0 || taskIndex >= len(m.tasks) {
		return
	}
	appStart, sectionStart := m.taskGroupStarts(taskIndex)
	m.expandedApps[appStart] = true
	m.expandedSections[sectionStart] = true
	for index, row := range m.buildRows() {
		if row.kind == rowTask && row.taskIndex == taskIndex {
			m.cursor = index
			break
		}
	}
	m.logFollow = true
	m.refreshLogContent()
}

func (m *dashboardModel) selectedTask() int {
	rows := m.buildRows()
	if len(rows) == 0 {
		return -1
	}
	index := clamp(m.cursor, 0, len(rows)-1)
	if rows[index].kind != rowTask {
		return -1
	}
	return rows[index].taskIndex
}

func (m *dashboardModel) taskGroupStarts(taskIndex int) (int, int) {
	app := displayApp(m.tasks[taskIndex])
	group := displayGroup(m.tasks[taskIndex])
	appStart := taskIndex
	for appStart > 0 && displayApp(m.tasks[appStart-1]) == app {
		appStart--
	}
	sectionStart := taskIndex
	for sectionStart > appStart &&
		displayApp(m.tasks[sectionStart-1]) == app &&
		displayGroup(m.tasks[sectionStart-1]) == group {
		sectionStart--
	}
	return appStart, sectionStart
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
		case TaskRunning:
			if interrupted {
				m.states[index] = TaskSkipped
				m.logs[index].Add("已取消")
			} else {
				m.states[index] = TaskFailed
				failedIndex = index
			}
		case TaskPending:
			m.states[index] = TaskSkipped
		}
	}
	if failedIndex == -1 {
		for index, state := range m.states {
			if state == TaskFailed {
				failedIndex = index
				break
			}
		}
	}
	if err != nil && !interrupted {
		if failedIndex >= 0 {
			m.logs[failedIndex].Add("错误：" + err.Error())
		} else if len(m.logs) > 0 {
			failedIndex = 0
			m.logs[0].Add("错误：" + err.Error())
		}
	}
	if failedIndex >= 0 {
		m.selectTask(failedIndex)
	}

	switch {
	case interrupted:
		m.result = DashboardResult{Status: DashboardInterrupted, Err: context.Canceled}
	case err != nil:
		m.result = DashboardResult{Status: DashboardFailed, Err: err}
	default:
		m.result = DashboardResult{Status: DashboardSuccess}
	}
	m.refreshLogContent()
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

func (m *dashboardModel) emit(msg tea.Msg) {
	if m.send != nil {
		m.send(msg)
	}
}

func (m *dashboardModel) writer(task int) io.Writer {
	if task < 0 || task >= len(m.writers) {
		return io.Discard
	}
	if m.writers[task] == nil {
		index := task
		m.writers[task] = NewLineWriter(func(line string) {
			m.emit(logLineMsg{task: index, line: line})
		})
	}
	return m.writers[task]
}

func (m *dashboardModel) flushWriter(task int) {
	if task >= 0 && task < len(m.writers) && m.writers[task] != nil {
		m.writers[task].Flush()
	}
}

func (m *dashboardModel) recalcLayout() {
	if m.width <= 0 {
		m.width = 100
	}
	if m.height <= 0 {
		m.height = 30
	}
	contentHeight := m.height - 4
	if contentHeight < 5 {
		contentHeight = 5
	}
	m.wide = false
	if m.width >= 96 && contentHeight >= 12 {
		left := clamp(m.width*42/100, 34, 60)
		right := m.width - left
		if right >= 34 {
			m.wide = true
			m.taskWidth = left
			m.logWidth = right
			m.taskHeight = contentHeight
			m.logHeight = contentHeight
		}
	}
	if !m.wide {
		m.taskWidth = m.width
		m.logWidth = m.width
		taskHeight := clamp(contentHeight*2/5, 5, contentHeight-6)
		if taskHeight < 5 {
			taskHeight = min(5, contentHeight)
		}
		logHeight := contentHeight - taskHeight - 1
		if logHeight < 5 {
			logHeight = min(5, contentHeight)
			taskHeight = max(3, contentHeight-logHeight-1)
		}
		m.taskHeight = taskHeight
		m.logHeight = logHeight
	}
	m.taskBody = max(1, m.taskHeight-3)
	m.logBody = max(1, m.logHeight-3)
	m.logViewportH = max(1, m.logBody-3)
	m.viewport.Width = max(8, m.logWidth-4)
	m.viewport.Height = m.logViewportH
	m.refreshLogContent()
}

func (m *dashboardModel) refreshLogContent() {
	if m.phase == dashboardPreview {
		m.viewport.SetContent(m.theme.Muted.Render("预览模式：不会修改任何文件。\n按 Esc 或 q 退出。"))
		m.viewport.GotoTop()
		return
	}
	if m.phase == dashboardReview {
		m.viewport.SetContent(m.theme.Muted.Render("等待确认。\n按 Enter 执行此计划，按 Esc 或 q 取消。"))
		m.viewport.GotoTop()
		return
	}
	taskIndex := m.selectedTask()
	if taskIndex < 0 {
		if m.err != nil {
			m.viewport.SetContent(m.theme.Error.Render("错误：" + m.err.Error()))
		} else {
			m.viewport.SetContent("")
		}
		return
	}
	logs := m.logs[taskIndex]
	content := ""
	if logs != nil && len(logs.Lines()) > 0 {
		content = logs.String()
	} else if m.canceling {
		content = m.theme.Warning.Render("正在取消并清理…")
	} else {
		switch m.states[taskIndex] {
		case TaskPending:
			content = m.theme.Muted.Render("等待执行…")
		case TaskRunning:
			content = m.theme.Accent.Render("正在运行…")
		case TaskSkipped:
			content = m.theme.Muted.Render("已跳过")
		case TaskWarning:
			content = m.theme.Warning.Render("任务已完成，但有警告")
		default:
			content = m.theme.Muted.Render("（无输出）")
		}
	}
	m.viewport.SetContent(content)
	if m.logFollow {
		m.viewport.GotoBottom()
	}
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

	taskCard := m.theme.CardBox(
		fmt.Sprintf("任务 (%d)", len(m.tasks)),
		m.renderTaskList(max(1, m.taskWidth-4)),
		m.taskWidth,
		m.taskHeight,
		m.taskBorderColor(),
	)
	logCard := m.theme.CardBox(
		m.logCardTitle(),
		m.renderLogBody(max(1, m.logWidth-4)),
		m.logWidth,
		m.logHeight,
		m.logBorderColor(),
	)

	var body string
	if m.wide {
		body = lipgloss.JoinHorizontal(lipgloss.Top, taskCard, logCard)
	} else {
		body = taskCard + "\n\n" + logCard
	}
	footer := m.theme.RenderFooter(width, m.footerHints()...)
	view := header + "\n" + meta + "\n" + body + "\n" + footer
	if height > 0 {
		lines := strings.Split(view, "\n")
		if len(lines) > height {
			lines = lines[:height]
		}
		view = strings.Join(lines, "\n")
	}
	return view
}

func (m *dashboardModel) phaseBadge() string {
	switch m.phase {
	case dashboardPreview:
		return "预览"
	case dashboardReview:
		return "审查"
	case dashboardRunning:
		if m.canceling {
			return "取消中"
		}
		return "执行中"
	default:
		switch m.result.Status {
		case DashboardSuccess:
			return "完成"
		case DashboardFailed:
			return "失败"
		default:
			return "已取消"
		}
	}
}

func (m *dashboardModel) counts() (success, failed, skipped, warning, completed int) {
	for _, state := range m.states {
		switch state {
		case TaskSuccess:
			success++
			completed++
		case TaskFailed:
			failed++
			completed++
		case TaskSkipped:
			skipped++
			completed++
		case TaskWarning:
			warning++
			completed++
		}
	}
	return
}

func (m *dashboardModel) renderMetaLine(width int) string {
	success, failed, skipped, warning, completed := m.counts()
	hostLabel := strings.TrimSpace(strings.Join(m.options.Hosts, ", "))
	if hostLabel != "" {
		hostLabel += " · "
	}
	var text string
	var style = m.theme.Text
	switch m.phase {
	case dashboardReview:
		text = fmt.Sprintf("%s%d 项操作 · 等待确认", hostLabel, len(m.tasks))
	case dashboardPreview:
		text = fmt.Sprintf("%s%d 项操作 · 预览模式，不会修改文件", hostLabel, len(m.tasks))
	case dashboardRunning:
		if m.canceling {
			style = m.theme.Warning
			text = hostLabel + "正在取消并清理"
		} else {
			text = fmt.Sprintf("%s执行中", hostLabel)
		}
	case dashboardDone:
		switch m.result.Status {
		case DashboardSuccess:
			style = m.theme.Success
			text = hostLabel + "✓ 执行完成"
			if success > 0 {
				text += fmt.Sprintf(" · 成功 %d", success)
			}
			if warning > 0 {
				text += fmt.Sprintf(" · 警告 %d", warning)
			}
			if skipped > 0 {
				text += fmt.Sprintf(" · 跳过 %d", skipped)
			}
		case DashboardFailed:
			style = m.theme.Error
			text = hostLabel + "✗ 执行失败"
			if success > 0 {
				text += fmt.Sprintf(" · 成功 %d", success)
			}
			if failed > 0 {
				text += fmt.Sprintf(" · 失败 %d", failed)
			}
			if skipped > 0 {
				text += fmt.Sprintf(" · 跳过 %d", skipped)
			}
			if warning > 0 {
				text += fmt.Sprintf(" · 警告 %d", warning)
			}
			if m.err != nil {
				text += " · " + m.err.Error()
			}
		default:
			style = m.theme.Warning
			text = hostLabel + "已取消"
			if skipped > 0 {
				text += fmt.Sprintf(" · 跳过 %d", skipped)
			}
		}
	}

	total := len(m.tasks)
	showBar := (m.phase == dashboardRunning || m.phase == dashboardDone) && total > 0 && width >= 72
	if showBar {
		bar := m.theme.ProgressBar(completed, total, 24, failed > 0)
		barWidth := ansi.StringWidth(bar)
		text = ansi.Truncate(text, max(1, width-barWidth-2), "…")
		gap := max(1, width-ansi.StringWidth(text)-barWidth)
		return style.Render(text) + strings.Repeat(" ", gap) + bar
	}
	return style.Render(ansi.Truncate(text, width, "…"))
}

func (m *dashboardModel) taskBorderColor() lipgloss.AdaptiveColor {
	if m.phase == dashboardRunning && !m.canceling {
		return m.theme.Palette.BorderFocus
	}
	if m.phase == dashboardDone && m.result.Status == DashboardFailed {
		return m.theme.Palette.Error
	}
	return m.theme.Palette.Border
}

func (m *dashboardModel) logBorderColor() lipgloss.AdaptiveColor {
	taskIndex := m.selectedTask()
	if taskIndex < 0 {
		return m.theme.Palette.Border
	}
	switch m.states[taskIndex] {
	case TaskRunning:
		return m.theme.Palette.BorderFocus
	case TaskSuccess:
		return m.theme.Palette.Success
	case TaskFailed:
		return m.theme.Palette.Error
	case TaskWarning:
		return m.theme.Palette.Warning
	default:
		return m.theme.Palette.Border
	}
}

func (m *dashboardModel) logCardTitle() string {
	taskIndex := m.selectedTask()
	if taskIndex < 0 {
		return "任务日志"
	}
	label := m.states[taskIndex].Label()
	if m.canceling {
		label = "取消中"
	}
	return "任务日志 · " + label
}

func (m *dashboardModel) footerHints() []KeyHint {
	nav := []KeyHint{
		{Key: "↑/↓", Label: "选择"},
		{Key: "space", Label: "展开/收起"},
	}
	switch m.phase {
	case dashboardPreview:
		return append(nav,
			KeyHint{Key: "PgUp/PgDn", Label: "日志"},
			KeyHint{Key: "esc/q", Label: "退出"},
		)
	case dashboardReview:
		return append(nav,
			KeyHint{Key: "enter", Label: "执行"},
			KeyHint{Key: "esc/q", Label: "取消"},
		)
	case dashboardRunning:
		return append(nav,
			KeyHint{Key: "PgUp/PgDn", Label: "日志"},
			KeyHint{Key: "ctrl+c", Label: "取消"},
		)
	default:
		return append(nav,
			KeyHint{Key: "PgUp/PgDn", Label: "日志"},
			KeyHint{Key: "enter/q", Label: "退出"},
		)
	}
}

type dashboardRowKind int

const (
	rowApp dashboardRowKind = iota
	rowSection
	rowTask
)

type dashboardRow struct {
	kind       dashboardRowKind
	app        string
	section    string
	count      int
	kindName   string
	taskIndex  int
	groupStart int
	expanded   bool
}

func (m *dashboardModel) buildRows() []dashboardRow {
	rows := make([]dashboardRow, 0, len(m.tasks)+4)
	for index := 0; index < len(m.tasks); {
		app := displayApp(m.tasks[index])
		appEnd := index
		for appEnd < len(m.tasks) && displayApp(m.tasks[appEnd]) == app {
			appEnd++
		}
		appExpanded := m.expandedApps[index]
		rows = append(rows, dashboardRow{
			kind:       rowApp,
			app:        app,
			count:      appEnd - index,
			taskIndex:  -1,
			groupStart: index,
			expanded:   appExpanded,
		})
		if !appExpanded {
			index = appEnd
			continue
		}
		for sectionStart := index; sectionStart < appEnd; {
			section := displayGroup(m.tasks[sectionStart])
			sectionEnd := sectionStart
			for sectionEnd < appEnd && displayGroup(m.tasks[sectionEnd]) == section {
				sectionEnd++
			}
			sectionExpanded := m.expandedSections[sectionStart]
			rows = append(rows, dashboardRow{
				kind:       rowSection,
				app:        app,
				section:    section,
				count:      sectionEnd - sectionStart,
				kindName:   m.tasks[sectionStart].Kind,
				taskIndex:  -1,
				groupStart: sectionStart,
				expanded:   sectionExpanded,
			})
			if sectionExpanded {
				for taskIndex := sectionStart; taskIndex < sectionEnd; taskIndex++ {
					rows = append(rows, dashboardRow{
						kind:      rowTask,
						app:       app,
						section:   section,
						taskIndex: taskIndex,
					})
				}
			}
			sectionStart = sectionEnd
		}
		index = appEnd
	}
	return rows
}

func (m *dashboardModel) renderTaskList(innerWidth int) []string {
	if len(m.tasks) == 0 {
		return []string{m.theme.Muted.Render("没有任务")}
	}
	rows := m.buildRows()
	if len(rows) == 0 {
		return []string{m.theme.Muted.Render("没有任务")}
	}
	selectedRow := clamp(m.cursor, 0, len(rows)-1)
	height := m.taskBody
	start := 0
	if len(rows) > height {
		start = clamp(selectedRow-height/2, 0, len(rows)-height)
	}
	end := min(len(rows), start+height)
	lines := make([]string, 0, end-start)
	for index := start; index < end; index++ {
		row := rows[index]
		selected := index == selectedRow
		switch row.kind {
		case rowApp:
			glyph := "▸"
			if row.expanded {
				glyph = "▾"
			}
			label := fmt.Sprintf("%s %s (%d)", glyph, row.app, row.count)
			lines = append(lines, m.renderDashboardRow(label, m.theme.Accent, innerWidth, selected))
		case rowSection:
			style := m.kindStyle(row.kindName)
			glyph := "▸"
			if row.expanded {
				glyph = "▾"
			}
			label := fmt.Sprintf("  %s %s (%d)", glyph, row.section, row.count)
			lines = append(lines, m.renderDashboardRow(label, style, innerWidth, selected))
		case rowTask:
			lines = append(lines, m.renderTaskRow(row.taskIndex, innerWidth, selected))
		}
	}
	return lines
}

func (m *dashboardModel) renderDashboardRow(label string, style lipgloss.Style, innerWidth int, selected bool) string {
	text := ansi.Truncate(label, innerWidth, "…")
	if selected {
		return m.theme.SelectedText.Width(innerWidth).Render(text)
	}
	return style.Render(text)
}

func (m *dashboardModel) renderTaskRow(taskIndex, innerWidth int, selected bool) string {
	if taskIndex < 0 || taskIndex >= len(m.tasks) {
		return ""
	}
	task := m.tasks[taskIndex]
	state := m.states[taskIndex]
	marker := "    "
	if selected {
		marker = "  ❯ "
	}
	text := fmt.Sprintf("%s%s %s %s", marker, m.stateSymbol(state), task.ID, task.Description)
	text = ansi.Truncate(text, innerWidth, "…")
	style := m.taskStateStyle(state)
	if selected {
		style = style.Background(m.theme.Palette.AccentSoft).Bold(true)
		return style.Width(innerWidth).Render(text)
	}
	return style.Render(text)
}

func (m *dashboardModel) stateSymbol(state TaskState) string {
	switch state {
	case TaskRunning:
		return m.spinner.View()
	case TaskSuccess:
		return m.theme.Success.Render("✓")
	case TaskFailed:
		return m.theme.Error.Render("✗")
	case TaskSkipped:
		return m.theme.Skipped.Render("–")
	case TaskWarning:
		return m.theme.Warning.Render("!")
	default:
		return m.theme.Muted.Render("○")
	}
}

func (m *dashboardModel) taskStateStyle(state TaskState) lipgloss.Style {
	switch state {
	case TaskRunning:
		return m.theme.Accent
	case TaskSuccess:
		return m.theme.Text
	case TaskFailed:
		return m.theme.Error
	case TaskSkipped:
		return m.theme.Skipped
	case TaskWarning:
		return m.theme.Warning
	default:
		return m.theme.Text
	}
}

func (m *dashboardModel) kindStyle(kind string) lipgloss.Style {
	switch kind {
	case "deploy":
		return lipgloss.NewStyle().Bold(true).Foreground(m.theme.Palette.Success)
	case "package_install", "package_observe":
		return lipgloss.NewStyle().Bold(true).Foreground(m.theme.Palette.Warning)
	case "package_uninstall", "package_release":
		return lipgloss.NewStyle().Bold(true).Foreground(m.theme.Palette.Error)
	case "hook":
		return lipgloss.NewStyle().Bold(true).Foreground(m.theme.Palette.Accent)
	case "restore_file":
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#67E8F9"})
	case "checkpoint":
		return m.theme.Accent
	default:
		return m.theme.Muted
	}
}

func (m *dashboardModel) renderLogBody(innerWidth int) []string {
	lines := make([]string, 0, m.logBody)
	taskIndex := m.selectedTask()
	if taskIndex < 0 {
		if m.err != nil {
			for _, line := range wrapPlain("错误："+m.err.Error(), innerWidth) {
				if len(lines) >= m.logBody {
					break
				}
				lines = append(lines, m.theme.Error.Render(ansi.Truncate(line, innerWidth, "…")))
			}
		} else if len(m.tasks) > 0 {
			lines = append(lines, m.theme.Heading.Render("分组已折叠"))
			lines = append(lines, m.theme.Muted.Render(ansi.Truncate(
				"按 → 或空格展开，再选择任务查看日志。",
				innerWidth,
				"…",
			)))
		}
		return lines
	}
	task := m.tasks[taskIndex]
	lines = append(lines, m.theme.Heading.Render(ansi.Truncate(task.Description, innerWidth, "…")))
	meta := fmt.Sprintf("%s · %s · [%s]", displayApp(task), displayGroup(task), task.ID)
	lines = append(lines, m.theme.Muted.Render(ansi.Truncate(meta, innerWidth, "…")))
	lines = append(lines, m.theme.Divider.Render(strings.Repeat("─", max(1, innerWidth))))

	viewportLines := strings.Split(m.viewport.View(), "\n")
	for _, line := range viewportLines {
		if len(lines) >= m.logBody {
			break
		}
		lines = append(lines, ansi.Truncate(line, innerWidth, "…"))
	}
	if m.err != nil && m.phase == dashboardDone && m.result.Status == DashboardFailed {
		// The error is already appended to the failed task log above.
	}
	return lines
}

func displayApp(task Task) string {
	if strings.TrimSpace(task.App) == "" {
		return "主机级"
	}
	return task.App
}

func displayGroup(task Task) string {
	if strings.TrimSpace(task.Group) == "" {
		return "操作"
	}
	return task.Group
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
		for _, word := range words[1:] {
			if ansi.StringWidth(line)+1+ansi.StringWidth(word) > width {
				result = append(result, line)
				line = word
				continue
			}
			line += " " + word
		}
		result = append(result, line)
	}
	return result
}
