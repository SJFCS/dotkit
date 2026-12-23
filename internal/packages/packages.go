package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"dotkit/internal/config"
)

type InstalledState int

const (
	Unknown InstalledState = iota
	NotInstalled
	Installed
)

type ManagerAPI interface {
	LookPath(file string) (string, error)
}

type ExecAPI struct{}

func (ExecAPI) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

type Selection struct {
	Manager      string
	Definition   config.PackageManager
	Declarations []config.PackageDecl
}

func SelectForApp(
	cfg *config.Config,
	app *config.Application,
	platform string,
	api ManagerAPI,
) (*Selection, error) {
	if cfg.PackageManagers.Strategy != "priority" {
		return nil, fmt.Errorf("unsupported package strategy %q", cfg.PackageManagers.Strategy)
	}
	if len(app.Packages) == 0 {
		return nil, nil
	}
	declarationsByManager := map[string][]config.PackageDecl{}
	for _, declaration := range app.Packages {
		declarationsByManager[declaration.Manager] = append(declarationsByManager[declaration.Manager], declaration)
	}
	for _, managerName := range cfg.PackageManagers.Platforms[platform] {
		declarations := declarationsByManager[managerName]
		if len(declarations) == 0 {
			continue
		}
		definition, ok := cfg.PackageManagers.Managers[managerName]
		if !ok {
			return nil, fmt.Errorf("package manager %q is not defined", managerName)
		}
		if _, err := api.LookPath(definition.Executable); err != nil {
			continue
		}
		return &Selection{
			Manager:      managerName,
			Definition:   definition,
			Declarations: declarations,
		}, nil
	}
	return nil, fmt.Errorf("application %q declares packages, but no configured manager is available on %s", app.Name, platform)
}

func InstalledCheckCommand(selection *Selection, declaration config.PackageDecl) ([]string, bool) {
	template := declaration.Installed
	if len(template) == 0 {
		template = selection.Definition.Commands["installed"]
	}
	if len(template) == 0 {
		return nil, false
	}
	return expandArgv(template, selection.Definition.Executable, declaration.Package, declaration.Args, false), true
}

func CheckInstalled(ctx context.Context, selection *Selection, declaration config.PackageDecl) (InstalledState, error) {
	argv, ok := InstalledCheckCommand(selection, declaration)
	if !ok {
		return Unknown, nil
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	err := command.Run()
	if err == nil {
		return Installed, nil
	}
	if ctx.Err() != nil {
		return Unknown, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 0:
			return Installed, nil
		case 1:
			return NotInstalled, nil
		default:
			return Unknown, fmt.Errorf("installed check for %s exited with code %d", declaration.Package, exitErr.ExitCode())
		}
	}
	return Unknown, fmt.Errorf("run installed check for %s: %w", declaration.Package, err)
}

func Command(selection *Selection, action string, declaration config.PackageDecl) ([]string, error) {
	template, ok := selection.Definition.Commands[action]
	if !ok || len(template) == 0 {
		return nil, fmt.Errorf("package manager %q has no %q command", selection.Manager, action)
	}
	return expandArgv(template, selection.Definition.Executable, declaration.Package, declaration.Args, action != "installed"), nil
}

func Run(ctx context.Context, argv []string) error {
	return RunWithIO(ctx, argv, nil, nil)
}

func RunWithIO(ctx context.Context, argv []string, stdout, stderr io.Writer) error {
	if len(argv) == 0 {
		return errors.New("empty package command")
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("run %s: %w", strings.Join(argv, " "), err)
	}
	return nil
}

func expandArgv(
	template []string,
	executable, pkg string,
	args []string,
	managerCommand bool,
) []string {
	result := make([]string, 0, len(template)+len(args)+1)
	for _, token := range template {
		if token == "$args" {
			result = append(result, args...)
			continue
		}
		expanded := strings.ReplaceAll(token, "$executable", executable)
		expanded = strings.ReplaceAll(expanded, "$package", pkg)
		if len(args) > 0 && strings.Contains(expanded, "$args") {
			expanded = strings.ReplaceAll(expanded, "$args", strings.Join(args, " "))
		}
		result = append(result, expanded)
	}
	if managerCommand && len(result) > 0 && result[0] != executable && !strings.Contains(template[0], "$executable") {
		if !strings.Contains(template[0], " ") && isActionToken(result[0]) {
			result = append([]string{executable}, result...)
		}
	}
	return result
}

func isActionToken(token string) bool {
	switch token {
	case "install", "uninstall", "update", "upgrade", "source":
		return true
	default:
		return false
	}
}
