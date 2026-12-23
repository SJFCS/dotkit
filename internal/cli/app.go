package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"dotkit/internal/config"
	"dotkit/internal/facts"
	"dotkit/internal/packages"
	"dotkit/internal/selector"
	"dotkit/internal/tui"
)

type dashboardFunc func(
	ctx context.Context,
	options tui.DashboardOptions,
	apps []tui.PlanApp,
	executor tui.DashboardExecutor,
) (tui.DashboardResult, error)

type initWizardFunc func(
	ctx context.Context,
	options tui.InitOptions,
	executor tui.InitExecutor,
) (tui.InitResult, error)

type App struct {
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	WorkDir    string
	Platform   string
	Facts      map[string]string
	PackageAPI packages.ManagerAPI
	prompter   promptUI
	dashboard  dashboardFunc
	initWizard initWizardFunc
	ctx        context.Context
}

func (a *App) Run(args []string) int {
	if a.Stdin == nil {
		a.Stdin = os.Stdin
	}
	if a.Stdout == nil {
		a.Stdout = os.Stdout
	}
	if a.Stderr == nil {
		a.Stderr = os.Stderr
	}
	if a.PackageAPI == nil {
		a.PackageAPI = packages.ExecAPI{}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.ctx = ctx
	command := a.newRootCommand()
	command.SetContext(ctx)
	command.SetArgs(args)
	if err := command.Execute(); err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(a.Stderr, "dotkit: operation canceled; completed steps were saved. Re-run to continue")
			return 130
		}
		fmt.Fprintf(a.Stderr, "dotkit: %v\n", err)
		return 1
	}
	return 0
}

func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) workingDir() (string, error) {
	if a.WorkDir != "" {
		return filepath.Abs(a.WorkDir)
	}
	return os.Getwd()
}

func (a *App) absolute(path string) (string, error) {
	cwd, err := a.workingDir()
	if err != nil {
		return "", err
	}
	path = config.ExpandHome(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Clean(filepath.Join(cwd, path)), nil
}

func (a *App) platform() string {
	if a.Platform != "" {
		return a.Platform
	}
	return selector.CurrentPlatform()
}

func (a *App) hostFacts() map[string]string {
	if a.Facts != nil {
		return a.Facts
	}
	return facts.Collect()
}

func (a *App) loadConfig(rootFlag string) (*config.Config, error) {
	var root string
	var err error
	if rootFlag != "" {
		root, err = a.absolute(rootFlag)
		if err != nil {
			return nil, err
		}
	} else {
		global, loadErr := config.LoadGlobal()
		if loadErr != nil {
			return nil, loadErr
		}
		root = global.Workdir
	}
	return config.Load(root)
}

func (a *App) finishInit(root, knownHost string) error {
	_, err := a.finishInitWith(root, knownHost, false, a.Stdout)
	return err
}

func (a *App) finishInitWith(
	root, knownHost string,
	allowNoHost bool,
	out io.Writer,
) (string, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return "", err
	}
	host, err := a.resolveLocalHost(cfg, knownHost)
	if err != nil {
		if !allowNoHost {
			return "", err
		}
		if err := config.SaveGlobal(config.Global{Workdir: root}); err != nil {
			return "", err
		}
		path, err := config.GlobalConfigPath()
		if err != nil {
			return "", err
		}
		if out != nil {
			fmt.Fprintf(out, "Wrote %s to global workdir: %s\n", root, path)
		}
		return "", nil
	}
	if err := config.SaveGlobal(config.Global{Workdir: root, Host: host.Name}); err != nil {
		return "", err
	}
	path, err := config.GlobalConfigPath()
	if err != nil {
		return "", err
	}
	if out != nil {
		fmt.Fprintf(out, "Wrote %s to global workdir: %s\n", root, path)
		fmt.Fprintf(out, "Local host: %s\n", host.Name)
	}
	return host.Name, nil
}

func (a *App) useDashboard() bool {
	return a.dashboard != nil || (a.prompter == nil && a.tuiAvailable())
}

func (a *App) runDashboard(
	ctx context.Context,
	options tui.DashboardOptions,
	apps []tui.PlanApp,
	executor tui.DashboardExecutor,
) (tui.DashboardResult, error) {
	if a.dashboard != nil {
		return a.dashboard(ctx, options, apps, executor)
	}
	return tui.RunDashboard(ctx, options, apps, executor)
}

func (a *App) useInitWizard() bool {
	return a.initWizard != nil || (a.prompter == nil && a.tuiAvailable())
}

func (a *App) runInitWizard(
	ctx context.Context,
	options tui.InitOptions,
	executor tui.InitExecutor,
) (tui.InitResult, error) {
	if a.initWizard != nil {
		return a.initWizard(ctx, options, executor)
	}
	return tui.RunInitWizard(ctx, options, executor)
}

func (a *App) isDotkitRepo(root string) (bool, error) {
	configPath := filepath.Join(root, ".dotkit", "config.yaml")
	if _, err := os.Stat(configPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if _, err := config.Load(root); err != nil {
		return false, fmt.Errorf("%s exists but is not a valid dotkit config: %w", configPath, err)
	}
	return true, nil
}

func isGitRepo(root string) bool {
	info, err := os.Stat(filepath.Join(root, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

func (a *App) ensureGitignore(root string) error {
	path := filepath.Join(root, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := string(data)
	for _, entry := range []string{".dotkit/.state/"} {
		found := false
		for _, line := range strings.Split(content, "\n") {
			if strings.TrimSpace(line) == entry {
				found = true
				break
			}
		}
		if !found {
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += entry + "\n"
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	return nil
}

type hostSelection struct {
	Hosts        []*config.Host
	Applications []*config.Application
	Owner        string
	Label        string
}

func (a *App) selectApplications(cfg *config.Config, hostPaths ...string) (*hostSelection, error) {
	allApps, err := config.LoadApplications(cfg)
	if err != nil {
		return nil, err
	}
	var hosts []*config.Host
	explicitHosts := make([]string, 0, len(hostPaths))
	for _, hostPath := range hostPaths {
		if hostPath != "" {
			explicitHosts = append(explicitHosts, hostPath)
		}
	}
	if len(explicitHosts) > 0 {
		seenPaths := map[string]bool{}
		for _, hostPath := range explicitHosts {
			path, err := a.absolute(hostPath)
			if err != nil {
				return nil, err
			}
			if seenPaths[path] {
				continue
			}
			seenPaths[path] = true
			loaded, err := config.LoadHostFile(path)
			if err != nil {
				return nil, err
			}
			hosts = append(hosts, loaded...)
		}
	} else {
		allHosts, err := config.LoadHosts(cfg)
		if err != nil {
			return nil, err
		}
		currentFacts := a.hostFacts()
		for _, host := range allHosts {
			matched, err := selector.MatchHost(host, currentFacts)
			if err != nil {
				return nil, err
			}
			if matched {
				hosts = append(hosts, host)
			}
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("no host matches the current machine; pass -f HOST.yaml")
	}
	selected := map[string]*config.Application{}
	identities := make([]string, 0, len(hosts))
	labels := make([]string, 0, len(hosts))
	for _, host := range hosts {
		apps, err := selector.Select(allApps, host)
		if err != nil {
			return nil, err
		}
		for _, app := range apps {
			selected[app.Name] = app
		}
		name := host.Name
		if name == "" {
			name = filepath.Base(host.File)
		}
		identities = append(identities, filepath.Clean(host.File)+"#"+name)
		labels = append(labels, name)
	}
	sort.Strings(identities)
	owner := identities[0]
	if len(identities) > 1 {
		sum := sha256.Sum256([]byte(strings.Join(identities, "\x00")))
		owner = "hostset:" + hex.EncodeToString(sum[:6])
	}
	apps := make([]*config.Application, 0, len(selected))
	for _, app := range selected {
		apps = append(apps, app)
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	return &hostSelection{
		Hosts:        hosts,
		Applications: apps,
		Owner:        owner,
		Label:        strings.Join(labels, ", "),
	}, nil
}
