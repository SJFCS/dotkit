package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type DirectoryState int

const (
	DirectoryMissing DirectoryState = iota
	DirectoryDotkit
	DirectoryGit
	DirectoryPlain
	DirectoryInvalid
)

type DirectoryInfo struct {
	Path    string
	State   DirectoryState
	Message string
}

type MachineInput struct {
	Username        string
	OperatingSystem string
	Distro          string
	Hostname        string
	Architecture    string
	HostName        string
}

type InitOptions struct {
	Directory string
	Mode      string
	URL       string
	Branch    string
	Detected  MachineInput
	Inspect   func(path string) (DirectoryInfo, error)
	Input     io.Reader
	Output    io.Writer
}

type InitResult struct {
	Directory      string
	Mode           string
	URL            string
	Branch         string
	WriteMachine   bool
	Machine        MachineInput
	ExistingDotkit bool
	ExistingGit    bool
}

type InitStepStatus int

const (
	InitStepRunning InitStepStatus = iota
	InitStepDone
	InitStepFailed
	InitStepSkipped
)

type InitStepUpdate struct {
	Label  string
	Status InitStepStatus
	Detail string
}

type InitExecutor func(ctx context.Context, result InitResult, progress func(InitStepUpdate)) error

type initStepKind int

const (
	initStepLocation initStepKind = iota
	initStepGit
	initStepMachine
	initStepSummary
)

type initWizardPhase int

const (
	initPhaseEditing initWizardPhase = iota
	initPhaseRunning
	initPhaseSuccess
	initPhaseFailed
)

type initProgressStep struct {
	Label  string
	Status InitStepStatus
	Detail string
}

type initProgressMsg struct {
	update InitStepUpdate
}

type initFinishedMsg struct {
	err error
}

type initWizardModel struct {
	theme    Theme
	options  InitOptions
	executor InitExecutor
	send     func(tea.Msg)

	parentCtx context.Context
	execCtx   context.Context
	cancel    context.CancelFunc
	execDone  chan struct{}

	phase       initWizardPhase
	step        int
	stepOrder   []initStepKind
	stepNames   []string
	focus       int
	errText     string
	canceling   bool
	interrupted bool

	directory      string
	mode           string
	modeLocked     bool
	url            string
	branch         string
	writeMachine   bool
	machine        MachineInput
	hostNameEdited bool

	existingDotkit bool
	existingGit    bool

	directoryInput textinput.Model
	urlInput       textinput.Model
	branchInput    textinput.Model
	usernameInput  textinput.Model
	osInput        textinput.Model
	distroInput    textinput.Model
	hostnameInput  textinput.Model
	archInput      textinput.Model
	hostNameInput  textinput.Model

	spinner  spinner.Model
	progress []initProgressStep
	result   InitResult
	execErr  error

	width  int
	height int
}

func RunInitWizard(
	ctx context.Context,
	options InitOptions,
	executor InitExecutor,
) (InitResult, error) {
	if options.Input == nil {
		options.Input = os.Stdin
	}
	if options.Output == nil {
		options.Output = os.Stdout
	}
	model := newInitWizardModel(options, executor)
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
		if errors.Is(err, tea.ErrProgramKilled) {
			return InitResult{}, context.Canceled
		}
		return InitResult{}, err
	}
	finished, ok := final.(*initWizardModel)
	if !ok {
		return InitResult{}, errors.New("unexpected init wizard state")
	}
	if finished.phase == initPhaseRunning {
		if finished.cancel != nil {
			finished.cancel()
		}
		if finished.execDone != nil {
			<-finished.execDone
		}
		return finished.result, context.Canceled
	}
	if finished.interrupted {
		return finished.result, context.Canceled
	}
	switch finished.phase {
	case initPhaseSuccess:
		return finished.result, nil
	case initPhaseFailed:
		if finished.execErr != nil {
			return finished.result, finished.execErr
		}
		return finished.result, errors.New("initialization failed")
	default:
		if ctx.Err() != nil {
			return InitResult{}, context.Canceled
		}
		return InitResult{}, ErrCanceled
	}
}

func newInitWizardModel(options InitOptions, executor InitExecutor) *initWizardModel {
	theme := DefaultTheme()
	mode := "local"
	if strings.EqualFold(strings.TrimSpace(options.Mode), "git") {
		mode = "git"
	}
	model := &initWizardModel{
		theme:        theme,
		options:      options,
		executor:     executor,
		phase:        initPhaseEditing,
		directory:    strings.TrimSpace(options.Directory),
		mode:         mode,
		modeLocked:   strings.TrimSpace(options.Mode) != "",
		url:          strings.TrimSpace(options.URL),
		branch:       strings.TrimSpace(options.Branch),
		writeMachine: true,
		machine:      options.Detected,
		width:        100,
		height:       30,
	}
	if strings.TrimSpace(model.machine.HostName) == "" {
		model.machine.HostName = deriveHostName(model.machine.Username, model.machine.Hostname)
	}
	model.spinner = spinner.New(
		spinner.WithSpinner(spinner.MiniDot),
		spinner.WithStyle(theme.Accent),
	)
	model.directoryInput = model.newInput("~/.dotfile", model.directory)
	model.urlInput = model.newInput("https://github.com/...", model.url)
	model.branchInput = model.newInput("default branch", model.branch)
	model.usernameInput = model.newInput("username", model.machine.Username)
	model.osInput = model.newInput("darwin / linux / windows", model.machine.OperatingSystem)
	model.distroInput = model.newInput("distribution", model.machine.Distro)
	model.hostnameInput = model.newInput("hostname", model.machine.Hostname)
	model.archInput = model.newInput("arm64 / amd64", model.machine.Architecture)
	model.hostNameInput = model.newInput("host config name", model.machine.HostName)

	if options.Inspect != nil && strings.TrimSpace(model.directory) != "" {
		if info, err := options.Inspect(model.directory); err == nil {
			model.applyInspection(info)
		}
	}
	model.rebuildSteps()
	model.updateInputWidths()
	model.syncInputFocus()
	return model
}

func (m *initWizardModel) newInput(placeholder, value string) textinput.Model {
	input := textinput.New()
	input.Prompt = "› "
	input.Placeholder = placeholder
	input.PromptStyle = lipgloss.NewStyle().Foreground(m.theme.Palette.Accent).Bold(true)
	input.TextStyle = m.theme.Text
	input.PlaceholderStyle = m.theme.Muted
	input.Cursor.Style = lipgloss.NewStyle().Foreground(m.theme.Palette.Accent)
	input.SetValue(value)
	return input
}

func (m *initWizardModel) Init() tea.Cmd {
	return nil
}

func (m *initWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.updateInputWidths()
		return m, nil
	case spinner.TickMsg:
		if m.phase != initPhaseRunning {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case tea.KeyMsg:
		return m.handleKey(msg)
	case initProgressMsg:
		m.applyProgress(msg.update)
		return m, nil
	case initFinishedMsg:
		return m.handleFinished(msg)
	}
	return m, nil
}

func (m *initWizardModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if m.phase == initPhaseRunning {
			if !m.canceling {
				m.canceling = true
				m.interrupted = true
				if m.cancel != nil {
					m.cancel()
				}
			}
			return m, nil
		}
		m.interrupted = true
		return m, tea.Quit
	}
	switch m.phase {
	case initPhaseRunning:
		return m, nil
	case initPhaseSuccess:
		if key == "enter" || key == "q" || key == "esc" {
			return m, tea.Quit
		}
		return m, nil
	case initPhaseFailed:
		switch key {
		case "enter":
			m.phase = initPhaseEditing
			m.execErr = nil
			m.errText = ""
			m.progress = nil
			m.step = 0
			m.focus = 0
			m.rebuildSteps()
			m.syncInputFocus()
			return m, nil
		case "q", "esc":
			return m, tea.Quit
		}
		return m, nil
	}

	current := m.currentStep()
	if key == "esc" {
		if m.step > 0 {
			m.step--
			m.focus = 0
			m.errText = ""
			m.rebuildSteps()
			m.syncInputFocus()
			return m, nil
		}
		return m, tea.Quit
	}
	if current == initStepSummary {
		switch key {
		case "enter":
			return m.startFromSummary()
		case "q":
			return m, tea.Quit
		}
		return m, nil
	}
	switch key {
	case "tab":
		m.moveFocus(1)
		return m, nil
	case "shift+tab":
		m.moveFocus(-1)
		return m, nil
	case "down":
		m.moveFocus(1)
		return m, nil
	case "up":
		m.moveFocus(-1)
		return m, nil
	case "enter":
		return m.handleEnter()
	}

	switch current {
	case initStepLocation:
		if m.locationHasMode() && (m.focus == 0 || m.focus == 1) && key == " " {
			switch m.focus {
			case 0:
				m.setMode("local")
			case 1:
				m.setMode("git")
			}
			return m, nil
		}
	case initStepMachine:
		if m.focus == 0 && key == " " {
			m.writeMachine = !m.writeMachine
			m.errText = ""
			return m, nil
		}
	}

	if input := m.focusedInput(); input != nil {
		beforeUser := m.usernameInput.Value()
		beforeHost := m.hostnameInput.Value()
		beforeHostName := m.hostNameInput.Value()
		updated, cmd := input.Update(msg)
		*input = updated
		if input == &m.hostNameInput {
			if m.hostNameInput.Value() != beforeHostName {
				m.hostNameEdited = true
			}
		} else if input == &m.usernameInput || input == &m.hostnameInput {
			if m.usernameInput.Value() != beforeUser || m.hostnameInput.Value() != beforeHost {
				if !m.hostNameEdited {
					m.hostNameInput.SetValue(deriveHostName(m.usernameInput.Value(), m.hostnameInput.Value()))
				}
			}
		}
		m.errText = ""
		return m, cmd
	}
	return m, nil
}

func (m *initWizardModel) handleEnter() (tea.Model, tea.Cmd) {
	switch m.currentStep() {
	case initStepLocation:
		if m.locationHasMode() && (m.focus == 0 || m.focus == 1) {
			if m.focus == 0 {
				m.setMode("local")
			} else {
				m.setMode("git")
			}
			m.focus = 2
			m.syncInputFocus()
			return m, nil
		}
		if err := m.commitLocation(); err != nil {
			m.errText = err.Error()
			return m, nil
		}
		m.errText = ""
		if m.step < len(m.stepOrder)-1 {
			m.step++
		}
		m.focus = 0
		m.syncInputFocus()
		return m, nil
	case initStepGit:
		if m.focus == 0 {
			if strings.TrimSpace(m.urlInput.Value()) == "" {
				m.errText = "Git repository URL cannot be empty"
				return m, nil
			}
			m.url = strings.TrimSpace(m.urlInput.Value())
			m.focus = 1
			m.syncInputFocus()
			return m, nil
		}
		m.branch = strings.TrimSpace(m.branchInput.Value())
		m.errText = ""
		m.step++
		m.focus = 0
		m.syncInputFocus()
		return m, nil
	case initStepMachine:
		last := m.stepControlCount() - 1
		if m.focus < last {
			m.focus++
			m.syncInputFocus()
			return m, nil
		}
		if err := m.commitMachine(); err != nil {
			m.errText = err.Error()
			return m, nil
		}
		m.errText = ""
		m.step++
		m.focus = 0
		m.syncInputFocus()
		return m, nil
	}
	return m, nil
}

func (m *initWizardModel) commitLocation() error {
	path := strings.TrimSpace(m.directoryInput.Value())
	if path == "" {
		return errors.New("Repository directory cannot be empty")
	}
	info, err := m.inspect(path)
	if err != nil {
		return err
	}
	m.directory = info.Path
	if m.directory == "" {
		m.directory = path
	}
	m.directoryInput.SetValue(m.directory)
	switch info.State {
	case DirectoryPlain:
		return errors.New("Directory exists but is not a dotkit repository")
	case DirectoryInvalid:
		if strings.TrimSpace(info.Message) != "" {
			return errors.New(info.Message)
		}
		return errors.New("Invalid repository directory")
	}
	m.applyInspection(info)
	m.rebuildSteps()
	return nil
}

func (m *initWizardModel) applyInspection(info DirectoryInfo) {
	m.existingDotkit = info.State == DirectoryDotkit
	m.existingGit = info.State == DirectoryGit
	if info.Path != "" {
		m.directory = info.Path
		if m.directoryInput.Value() != info.Path {
			m.directoryInput.SetValue(info.Path)
		}
	}
	if m.existingDotkit || m.existingGit {
		m.mode = "local"
	}
}

func (m *initWizardModel) inspect(path string) (DirectoryInfo, error) {
	if m.options.Inspect == nil {
		return DirectoryInfo{Path: path, State: DirectoryMissing}, nil
	}
	info, err := m.options.Inspect(path)
	if err != nil {
		return DirectoryInfo{}, err
	}
	if info.Path == "" {
		info.Path = path
	}
	return info, nil
}

func (m *initWizardModel) commitMachine() error {
	if !m.writeMachine {
		return nil
	}
	values := m.machineValues()
	switch {
	case strings.TrimSpace(values.Username) == "":
		return errors.New("Username cannot be empty")
	case strings.TrimSpace(values.OperatingSystem) == "":
		return errors.New("Operating system cannot be empty")
	case strings.TrimSpace(values.Hostname) == "":
		return errors.New("Hostname cannot be empty")
	case strings.TrimSpace(values.Architecture) == "":
		return errors.New("Architecture cannot be empty")
	case strings.TrimSpace(values.HostName) == "":
		return errors.New("Host config name cannot be empty")
	}
	m.machine = values
	return nil
}

func (m *initWizardModel) machineValues() MachineInput {
	hostName := strings.TrimSpace(m.hostNameInput.Value())
	if hostName == "" {
		hostName = deriveHostName(m.usernameInput.Value(), m.hostnameInput.Value())
	}
	return MachineInput{
		Username:        strings.TrimSpace(m.usernameInput.Value()),
		OperatingSystem: strings.TrimSpace(m.osInput.Value()),
		Distro:          strings.TrimSpace(m.distroInput.Value()),
		Hostname:        strings.TrimSpace(m.hostnameInput.Value()),
		Architecture:    strings.TrimSpace(m.archInput.Value()),
		HostName:        hostName,
	}
}

func (m *initWizardModel) startFromSummary() (tea.Model, tea.Cmd) {
	if err := m.commitMachine(); err != nil {
		m.errText = err.Error()
		return m, nil
	}
	m.result = InitResult{
		Directory:      m.directory,
		Mode:           m.mode,
		URL:            strings.TrimSpace(m.urlInput.Value()),
		Branch:         strings.TrimSpace(m.branchInput.Value()),
		WriteMachine:   m.writeMachine,
		Machine:        m.machineValues(),
		ExistingDotkit: m.existingDotkit,
		ExistingGit:    m.existingGit,
	}
	m.phase = initPhaseRunning
	m.errText = ""
	m.progress = nil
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
	result := m.result
	cmd := func() tea.Msg {
		defer close(done)
		if executor == nil {
			return initFinishedMsg{}
		}
		err := executor(ctx, result, func(update InitStepUpdate) {
			m.emit(initProgressMsg{update: update})
		})
		return initFinishedMsg{err: err}
	}
	return m, tea.Batch(cmd, m.spinner.Tick)
}

func (m *initWizardModel) handleFinished(msg initFinishedMsg) (tea.Model, tea.Cmd) {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.execDone = nil
	if m.canceling || m.interrupted || errors.Is(msg.err, context.Canceled) {
		m.execErr = context.Canceled
		m.phase = initPhaseFailed
		m.interrupted = true
		return m, tea.Quit
	}
	if msg.err != nil {
		m.phase = initPhaseFailed
		m.execErr = msg.err
		m.errText = msg.err.Error()
		for index := range m.progress {
			if m.progress[index].Status == InitStepRunning {
				m.progress[index].Status = InitStepFailed
				m.progress[index].Detail = msg.err.Error()
			}
		}
		return m, nil
	}
	m.phase = initPhaseSuccess
	for index := range m.progress {
		if m.progress[index].Status == InitStepRunning {
			m.progress[index].Status = InitStepDone
		}
	}
	return m, nil
}

func (m *initWizardModel) applyProgress(update InitStepUpdate) {
	if strings.TrimSpace(update.Label) == "" {
		if strings.TrimSpace(update.Detail) != "" {
			m.errText = update.Detail
		}
		return
	}
	index := -1
	for cursor := len(m.progress) - 1; cursor >= 0; cursor-- {
		if m.progress[cursor].Label == update.Label {
			index = cursor
			break
		}
	}
	if index == -1 {
		m.progress = append(m.progress, initProgressStep{
			Label:  update.Label,
			Status: update.Status,
			Detail: update.Detail,
		})
	} else {
		m.progress[index].Status = update.Status
		if strings.TrimSpace(update.Detail) != "" {
			m.progress[index].Detail = update.Detail
		}
	}
	if update.Status == InitStepFailed && strings.TrimSpace(update.Detail) != "" {
		m.errText = update.Detail
	}
}

func (m *initWizardModel) emit(msg tea.Msg) {
	if m.send != nil {
		m.send(msg)
	}
}

func (m *initWizardModel) currentStep() initStepKind {
	if m.step < 0 || m.step >= len(m.stepOrder) {
		return initStepSummary
	}
	return m.stepOrder[m.step]
}

func (m *initWizardModel) locationHasMode() bool {
	return !m.modeLocked && !m.existingDotkit && !m.existingGit
}

func (m *initWizardModel) stepControlCount() int {
	switch m.currentStep() {
	case initStepLocation:
		if m.locationHasMode() {
			return 3
		}
		return 1
	case initStepGit:
		return 2
	case initStepMachine:
		if m.writeMachine {
			return 7
		}
		return 1
	default:
		return 0
	}
}

func (m *initWizardModel) machineFieldInputs() []*textinput.Model {
	return []*textinput.Model{
		&m.usernameInput,
		&m.osInput,
		&m.distroInput,
		&m.hostnameInput,
		&m.archInput,
		&m.hostNameInput,
	}
}

func (m *initWizardModel) allInputs() []*textinput.Model {
	inputs := []*textinput.Model{
		&m.directoryInput,
		&m.urlInput,
		&m.branchInput,
		&m.usernameInput,
		&m.osInput,
		&m.distroInput,
		&m.hostnameInput,
		&m.archInput,
		&m.hostNameInput,
	}
	return inputs
}

func (m *initWizardModel) focusedInput() *textinput.Model {
	switch m.currentStep() {
	case initStepLocation:
		if m.locationHasMode() {
			if m.focus != 2 {
				return nil
			}
		}
		return &m.directoryInput
	case initStepGit:
		if m.focus == 0 {
			return &m.urlInput
		}
		return &m.branchInput
	case initStepMachine:
		if m.focus == 0 || !m.writeMachine {
			return nil
		}
		inputs := m.machineFieldInputs()
		fieldIndex := m.focus - 1
		if fieldIndex < 0 || fieldIndex >= len(inputs) {
			return nil
		}
		return inputs[fieldIndex]
	}
	return nil
}

func (m *initWizardModel) syncInputFocus() {
	width := m.inputWidth()
	if width < 12 {
		width = 12
	}
	for _, input := range m.allInputs() {
		input.Width = width
		input.Blur()
	}
	if focused := m.focusedInput(); focused != nil {
		focused.Focus()
	}
}

func (m *initWizardModel) inputWidth() int {
	width := m.width
	if width <= 0 {
		width = 100
	}
	return clamp(width-26, 16, 60)
}

func (m *initWizardModel) updateInputWidths() {
	width := m.inputWidth()
	for _, input := range m.allInputs() {
		input.Width = width
	}
}

func (m *initWizardModel) moveFocus(delta int) {
	count := m.stepControlCount()
	if count <= 0 {
		return
	}
	next := m.focus + delta
	if next < 0 {
		next = count - 1
	}
	if next >= count {
		next = 0
	}
	m.focus = next
	m.errText = ""
	m.syncInputFocus()
}

func (m *initWizardModel) setMode(mode string) {
	if m.modeLocked {
		return
	}
	m.mode = mode
	m.errText = ""
	m.rebuildSteps()
}

func (m *initWizardModel) rebuildSteps() {
	order := []initStepKind{initStepLocation}
	names := []string{"Repo"}
	if !m.existingDotkit && !m.existingGit && m.mode == "git" {
		order = append(order, initStepGit)
		names = append(names, "Git")
	}
	order = append(order, initStepMachine, initStepSummary)
	names = append(names, "Machine", "Confirm")
	m.stepOrder = order
	m.stepNames = names
	if m.step >= len(order) {
		m.step = len(order) - 1
	}
	if m.focus >= m.stepControlCount() {
		m.focus = 0
	}
}

func (m *initWizardModel) phaseBadge() string {
	switch m.phase {
	case initPhaseRunning:
		if m.canceling {
			return "Canceling"
		}
		return "Initializing"
	case initPhaseSuccess:
		return "Done"
	case initPhaseFailed:
		return "Failed"
	default:
		return "Wizard"
	}
}

func (m *initWizardModel) View() string {
	width := m.width
	if width <= 0 {
		width = 100
	}
	height := m.height
	if height <= 0 {
		height = 30
	}
	currentStep := m.step
	if m.phase != initPhaseEditing {
		if m.phase == initPhaseSuccess {
			currentStep = len(m.stepNames)
		} else {
			currentStep = len(m.stepNames) - 1
		}
	}
	header := m.theme.RenderTitleBar("dotkit", "init", m.phaseBadge(), width)
	stepLine := m.theme.StepIndicator(m.stepNames, currentStep, width)
	stepLines := strings.Count(stepLine, "\n") + 1
	footer := m.theme.RenderFooter(width, m.footerHints()...)
	cardHeight := height - 1 - stepLines - 1 - 1
	if cardHeight < 6 {
		cardHeight = 6
	}
	card := m.renderCard(width, cardHeight)
	view := header + "\n" + stepLine + "\n" + card + "\n" + footer
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m *initWizardModel) renderCard(width, height int) string {
	innerWidth := max(10, width-4)
	innerHeight := max(1, height-3)
	switch m.phase {
	case initPhaseEditing:
		title, border := m.editingTitle()
		body := m.renderEditingBody(innerWidth, innerHeight)
		return m.theme.CardBox(title, body, width, height, border)
	case initPhaseSuccess:
		return m.theme.CardBox(
			"Initialization complete",
			m.renderProgressBody(innerWidth, innerHeight),
			width,
			height,
			m.theme.Palette.Success,
		)
	case initPhaseFailed:
		return m.theme.CardBox(
			"Initialization failed",
			m.renderProgressBody(innerWidth, innerHeight),
			width,
			height,
			m.theme.Palette.Error,
		)
	default:
		title := "Initialization progress"
		if m.canceling {
			title = "Canceling"
		}
		return m.theme.CardBox(
			title,
			m.renderProgressBody(innerWidth, innerHeight),
			width,
			height,
			m.theme.Palette.BorderFocus,
		)
	}
}

func (m *initWizardModel) editingTitle() (string, lipgloss.AdaptiveColor) {
	switch m.currentStep() {
	case initStepLocation:
		return "Repository location", m.theme.Palette.BorderFocus
	case initStepGit:
		return "Git repository", m.theme.Palette.BorderFocus
	case initStepMachine:
		return "Machine config", m.theme.Palette.BorderFocus
	default:
		return "Confirm initialization", m.theme.Palette.BorderFocus
	}
}

func (m *initWizardModel) renderEditingBody(innerWidth, innerHeight int) []string {
	lines := make([]string, 0, innerHeight)
	appendBlank := func() {
		if len(lines) > 0 && lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
	}
	appendWrapped := func(text string, style lipgloss.Style) {
		for _, line := range wrapPlain(text, innerWidth) {
			lines = append(lines, style.Render(ansi.Truncate(line, innerWidth, "…")))
		}
	}
	appendField := func(label string, input *textinput.Model, focused bool) {
		labelStyle := m.theme.FieldLabel
		if focused {
			labelStyle = m.theme.FieldActiveLabel
		}
		if innerWidth >= 38 {
			labelWidth := 14
			labelText := labelStyle.Width(labelWidth).Render(label)
			row := labelText + input.View()
			lines = append(lines, ansi.Truncate(row, innerWidth, "…"))
		} else {
			lines = append(lines, labelStyle.Render(label))
			lines = append(lines, "  "+input.View())
		}
	}
	appendError := func() {
		if strings.TrimSpace(m.errText) == "" {
			return
		}
		appendBlank()
		for _, line := range wrapPlain("✗ "+m.errText, innerWidth) {
			lines = append(lines, m.theme.Error.Render(ansi.Truncate(line, innerWidth, "…")))
		}
	}

	switch m.currentStep() {
	case initStepLocation:
		appendWrapped("Select local initialization or fetch from Git, then confirm the repository directory.", m.theme.Muted)
		appendBlank()
		switch {
		case m.existingDotkit:
			lines = append(lines, m.theme.Success.Render("✓ Existing dotkit repository detected"))
		case m.existingGit:
			lines = append(lines, m.theme.Warning.Render("! Existing Git repository detected; continuing will write dotkit config"))
		default:
			modeLocalFocused := m.locationHasMode() && m.focus == 0
			modeGitFocused := m.locationHasMode() && m.focus == 1
			lines = append(lines, m.theme.FieldLabel.Render("Mode"))
			lines = append(lines, m.renderChoice("Local initialization", m.mode != "git", modeLocalFocused, innerWidth))
			lines = append(lines, m.renderChoice("Fetch from Git repository", m.mode == "git", modeGitFocused, innerWidth))
		}
		appendBlank()
		appendField("Repository directory", &m.directoryInput, m.focusedInput() == &m.directoryInput)
		appendError()
	case initStepGit:
		appendWrapped("Enter the Git repository URL to clone and an optional branch.", m.theme.Muted)
		appendBlank()
		appendField("Git repository URL", &m.urlInput, m.focus == 0)
		appendField("Branch (optional)", &m.branchInput, m.focus == 1)
		appendError()
	case initStepMachine:
		appendWrapped("Detected machine details can be edited; choose whether to write a host declaration.", m.theme.Muted)
		appendBlank()
		toggleFocused := m.focus == 0
		lines = append(lines, m.renderCheckbox("Write local machine config", m.writeMachine, toggleFocused, innerWidth))
		if m.writeMachine {
			appendBlank()
			labels := []string{"Username", "Operating system", "Distribution", "Hostname", "Architecture", "Host config name"}
			for index, input := range m.machineFieldInputs() {
				appendField(labels[index], input, m.focus == index+1)
			}
		}
		appendError()
	case initStepSummary:
		m.appendSummary(&lines, appendWrapped, innerWidth)
	}
	if len(lines) > innerHeight {
		lines = lines[:innerHeight]
	}
	return lines
}

func (m *initWizardModel) renderChoice(label string, selected, focused bool, innerWidth int) string {
	bullet := "○ "
	if selected {
		bullet = "● "
	}
	text := "  " + bullet + label
	if focused {
		text = "❯ " + bullet + label
	}
	return m.renderSelectable(text, selected, focused, innerWidth)
}

func (m *initWizardModel) renderCheckbox(label string, checked, focused bool, innerWidth int) string {
	mark := "[ ]"
	if checked {
		mark = "[x]"
	}
	text := "  " + mark + " " + label
	if focused {
		text = "❯ " + mark + " " + label
	}
	return m.renderSelectable(text, checked, focused, innerWidth)
}

func (m *initWizardModel) renderSelectable(text string, selected, focused bool, innerWidth int) string {
	if focused {
		if selected {
			return m.theme.SelectedText.Width(innerWidth).Render(ansi.Truncate(text, innerWidth, "…"))
		}
		return m.theme.Heading.Render(ansi.Truncate(text, innerWidth, "…"))
	}
	if selected {
		return m.theme.Accent.Render(ansi.Truncate(text, innerWidth, "…"))
	}
	return m.theme.Muted.Render(ansi.Truncate(text, innerWidth, "…"))
}

func (m *initWizardModel) appendSummary(
	lines *[]string,
	appendWrapped func(string, lipgloss.Style),
	innerWidth int,
) {
	modeText := "Local initialization"
	switch {
	case m.existingDotkit:
		modeText = "Existing dotkit repository"
	case m.existingGit:
		modeText = "Existing Git repository (will initialize as dotkit)"
	case m.mode == "git":
		modeText = "Fetch from Git repository"
	}
	rows := [][2]string{
		{"Mode", modeText},
		{"Repository directory", m.directory},
	}
	if m.mode == "git" && !m.existingDotkit && !m.existingGit {
		rows = append(rows, [2]string{"Git URL", strings.TrimSpace(m.urlInput.Value())})
		branch := strings.TrimSpace(m.branchInput.Value())
		if branch == "" {
			branch = "default branch"
		}
		rows = append(rows, [2]string{"Branch", branch})
	}
	if m.writeMachine {
		values := m.machineValues()
		rows = append(rows,
			[2]string{"Machine config", values.HostName},
			[2]string{"User", values.Username + " · " + values.OperatingSystem + " · " + values.Hostname + " · " + values.Architecture},
		)
	} else {
		rows = append(rows, [2]string{"Machine config", "Not written"})
	}
	labelWidth := min(14, max(8, innerWidth/4))
	for _, row := range rows {
		label := m.theme.Muted.Width(labelWidth).Render(row[0])
		valueWidth := max(4, innerWidth-labelWidth)
		value := ansi.Truncate(row[1], valueWidth, "…")
		*lines = append(*lines, label+m.theme.Text.Render(value))
	}
	if m.existingGit {
		*lines = append(*lines, "")
		appendWrapped("! This directory is a Git repository but not a dotkit repository; continuing will write .dotkit config.", m.theme.Warning)
	}
	*lines = append(*lines, "")
	*lines = append(*lines, m.theme.Muted.Render("Press Enter to start initialization once the details are correct."))
}

func (m *initWizardModel) renderProgressBody(innerWidth, innerHeight int) []string {
	lines := make([]string, 0, innerHeight)
	appendWrapped := func(text string, style lipgloss.Style) {
		for _, line := range wrapPlain(text, innerWidth) {
			lines = append(lines, style.Render(ansi.Truncate(line, innerWidth, "…")))
		}
	}
	switch m.phase {
	case initPhaseFailed:
		errText := "Initialization failed"
		if m.execErr != nil {
			errText = m.execErr.Error()
		} else if strings.TrimSpace(m.errText) != "" {
			errText = m.errText
		}
		appendWrapped("✗ "+errText, m.theme.Error)
		lines = append(lines, "")
	case initPhaseSuccess:
		appendWrapped("✓ Repository initialized: "+m.result.Directory, m.theme.Success)
		if m.result.WriteMachine && strings.TrimSpace(m.result.Machine.HostName) != "" {
			appendWrapped("Local host config: "+m.result.Machine.HostName, m.theme.Muted)
		}
		lines = append(lines, "")
	case initPhaseRunning:
		line := m.spinner.View() + " " + m.theme.Accent.Render("Running initialization steps...")
		lines = append(lines, ansi.Truncate(line, innerWidth, "…"))
		lines = append(lines, "")
	}
	stepLines := make([]string, 0, len(m.progress))
	for _, step := range m.progress {
		icon := m.theme.Muted.Render("○")
		style := m.theme.Text
		switch step.Status {
		case InitStepRunning:
			icon = m.spinner.View()
			style = m.theme.Accent
		case InitStepDone:
			icon = m.theme.Success.Render("✓")
		case InitStepFailed:
			icon = m.theme.Error.Render("✗")
			style = m.theme.Error
		case InitStepSkipped:
			icon = m.theme.Muted.Render("–")
			style = m.theme.Muted
		}
		text := icon + " " + style.Render(step.Label)
		if strings.TrimSpace(step.Detail) != "" && step.Status != InitStepDone {
			text += " " + m.theme.Muted.Render("— "+step.Detail)
		}
		stepLines = append(stepLines, ansi.Truncate(text, innerWidth, "…"))
	}
	if len(stepLines) == 0 && m.phase == initPhaseRunning {
		stepLines = append(stepLines, m.theme.Muted.Render("Preparing..."))
	}
	remaining := max(1, innerHeight-len(lines))
	if len(stepLines) > remaining {
		stepLines = stepLines[len(stepLines)-remaining:]
	}
	lines = append(lines, stepLines...)
	if len(lines) > innerHeight {
		lines = lines[:innerHeight]
	}
	return lines
}

func (m *initWizardModel) footerHints() []KeyHint {
	switch m.phase {
	case initPhaseRunning:
		return []KeyHint{{Key: "ctrl+c", Label: "Cancel"}}
	case initPhaseSuccess:
		return []KeyHint{{Key: "enter", Label: "Done"}}
	case initPhaseFailed:
		return []KeyHint{
			{Key: "enter", Label: "Back to edit"},
			{Key: "esc/q", Label: "Exit"},
		}
	}
	if m.currentStep() == initStepSummary {
		return []KeyHint{
			{Key: "enter", Label: "Start initialization"},
			{Key: "esc", Label: "Back"},
			{Key: "ctrl+c", Label: "Exit"},
		}
	}
	hints := make([]KeyHint, 0, 4)
	if m.stepControlCount() > 1 {
		hints = append(hints, KeyHint{Key: "↑↓/tab", Label: "Move"})
	}
	switch m.currentStep() {
	case initStepLocation:
		if m.locationHasMode() {
			hints = append(hints, KeyHint{Key: "space", Label: "Select"})
		}
	case initStepMachine:
		hints = append(hints, KeyHint{Key: "space", Label: "Toggle"})
	}
	hints = append(hints, KeyHint{Key: "enter", Label: "Next"})
	if m.step > 0 {
		hints = append(hints, KeyHint{Key: "esc", Label: "Back"})
	} else {
		hints = append(hints, KeyHint{Key: "esc", Label: "Cancel"})
	}
	hints = append(hints, KeyHint{Key: "ctrl+c", Label: "Exit"})
	return hints
}

func deriveHostName(username, hostname string) string {
	value := strings.TrimSpace(username) + "-" + strings.TrimSpace(hostname)
	value = strings.Trim(value, "-")
	if value == "" {
		return ""
	}
	var builder strings.Builder
	for _, r := range value {
		switch {
		case unicode.IsSpace(r) || r == '/' || r == '\\':
			builder.WriteByte('-')
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
