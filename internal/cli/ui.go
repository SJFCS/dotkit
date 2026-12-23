package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/term"

	"dotkit/internal/tui"
)

type uiOption struct {
	Label string
	Value string
}

type promptUI interface {
	selectOption(title, description string, options []uiOption, defaultIndex int) (string, error)
	input(title, description, initial, placeholder string) (string, error)
	confirm(title, description, affirmative, negative string) (bool, error)
	requiredConfirm(title, description, affirmative, negative string) (bool, error)
	machineInput(detected map[string]string) (machineInput, error)
}

type charmPrompt struct {
	app *App
}

func (a *App) activePrompt() promptUI {
	if a.prompter != nil {
		return a.prompter
	}
	return &charmPrompt{app: a}
}

func (a *App) uiSelect(title, description string, options []uiOption, defaultIndex int) (string, error) {
	return a.activePrompt().selectOption(title, description, options, defaultIndex)
}

func (a *App) uiInput(title, description, initial, placeholder string) (string, error) {
	return a.activePrompt().input(title, description, initial, placeholder)
}

func (a *App) uiConfirm(title, description, affirmative, negative string) (bool, error) {
	return a.activePrompt().confirm(title, description, affirmative, negative)
}

func (a *App) uiRequiredConfirm(title, description, affirmative, negative string) (bool, error) {
	return a.activePrompt().requiredConfirm(title, description, affirmative, negative)
}

func (a *App) uiMachineInput(detected map[string]string) (machineInput, error) {
	return a.activePrompt().machineInput(detected)
}

func (a *App) tuiAvailable() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	input, inputOK := a.Stdin.(*os.File)
	output, outputOK := a.Stdout.(*os.File)
	return inputOK && outputOK && term.IsTerminal(input.Fd()) && term.IsTerminal(output.Fd())
}

func (p *charmPrompt) requireTerminal() error {
	if !p.app.tuiAvailable() {
		return errors.New("not an interactive terminal; use command-line flags")
	}
	return nil
}

func (p *charmPrompt) runForm(fields ...huh.Field) error {
	form := huh.NewForm(huh.NewGroup(fields...)).
		WithTheme(tui.DefaultTheme().HuhTheme()).
		WithInput(p.app.Stdin).
		WithOutput(p.app.Stdout)
	err := form.Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return errors.New("operation canceled")
	}
	return err
}

func (p *charmPrompt) selectOption(title, description string, options []uiOption, defaultIndex int) (string, error) {
	if err := p.requireTerminal(); err != nil {
		return "", err
	}
	if len(options) == 0 {
		return "", fmt.Errorf("no options available")
	}
	if defaultIndex < 0 || defaultIndex >= len(options) {
		defaultIndex = 0
	}
	value := options[defaultIndex].Value
	huhOptions := make([]huh.Option[string], 0, len(options))
	for _, option := range options {
		huhOptions = append(huhOptions, huh.NewOption(option.Label, option.Value))
	}
	field := huh.NewSelect[string]().
		Title(title).
		Description(description).
		Options(huhOptions...).
		Value(&value)
	if err := p.runForm(field); err != nil {
		return "", err
	}
	return value, nil
}

func (p *charmPrompt) input(title, description, initial, placeholder string) (string, error) {
	if err := p.requireTerminal(); err != nil {
		return "", err
	}
	value := initial
	field := huh.NewInput().
		Title(title).
		Description(description).
		Placeholder(placeholder).
		Value(&value)
	if err := p.runForm(field); err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (p *charmPrompt) confirm(title, description, affirmative, negative string) (bool, error) {
	if err := p.requireTerminal(); err != nil {
		return false, err
	}
	value := false
	field := huh.NewConfirm().
		Title(title).
		Description(description).
		Affirmative(affirmative).
		Negative(negative).
		Value(&value)
	if err := p.runForm(field); err != nil {
		return false, err
	}
	return value, nil
}

func (p *charmPrompt) requiredConfirm(title, description, affirmative, negative string) (bool, error) {
	return p.confirm(title, description, affirmative, negative)
}

type machineInput struct {
	username        string
	operatingSystem string
	distro          string
	hostname        string
	architecture    string
	hostName        string
}

func (p *charmPrompt) machineInput(detected map[string]string) (machineInput, error) {
	if err := p.requireTerminal(); err != nil {
		return machineInput{}, err
	}
	values := machineInput{
		username:        detected["user"],
		operatingSystem: detected["os"],
		distro:          detected["distro"],
		hostname:        detected["hostname"],
		architecture:    detected["arch"],
	}
	values.hostName = sanitizeAppName(values.username + "-" + values.hostname)
	fields := []huh.Field{
		huh.NewInput().Title("Username").Value(&values.username),
		huh.NewInput().Title("Operating system").Description("darwin / linux / windows").Value(&values.operatingSystem),
		huh.NewInput().Title("Distribution").Value(&values.distro),
		huh.NewInput().Title("Hostname").Value(&values.hostname),
		huh.NewInput().Title("Architecture").Value(&values.architecture),
		huh.NewInput().Title("Host config name").Value(&values.hostName),
	}
	if err := p.runForm(fields...); err != nil {
		return machineInput{}, err
	}
	return values, nil
}
