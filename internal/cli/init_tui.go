package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/tui"
)

func (a *App) commandInitTUI(options initOptions, initialRoot string) error {
	resolvedHost := ""
	wizardOptions := tui.InitOptions{
		Directory: initialRoot,
		Mode:      options.mode,
		URL:       options.url,
		Branch:    options.branch,
		Detected:  a.detectedTuiMachine(),
		Inspect:   a.inspectInitDirectory,
		Input:     a.Stdin,
		Output:    a.Stdout,
	}
	executor := func(
		ctx context.Context,
		result tui.InitResult,
		progress func(tui.InitStepUpdate),
	) error {
		root := strings.TrimSpace(result.Directory)
		if root == "" {
			root = initialRoot
		}
		resolvedHost = ""
		if result.ExistingDotkit {
			if result.WriteMachine {
				values := machineInputFromTUI(result.Machine)
				if err := runInitStep(progress, "Write local host config", func() error {
					_, err := a.writeHostFile(root, values)
					return err
				}); err != nil {
					return err
				}
				resolvedHost = values.hostName
			}
			return runInitStep(progress, "Write global workdir", func() error {
				host, err := a.finishInitWith(root, resolvedHost, true, io.Discard)
				if err == nil {
					resolvedHost = host
				}
				return err
			})
		}
		if result.Mode == "git" && !result.ExistingGit {
			if err := runInitStep(progress, "Clone Git repository", func() error {
				return a.cloneRepository(result.URL, result.Branch, root)
			}); err != nil {
				return err
			}
			if result.WriteMachine {
				values := machineInputFromTUI(result.Machine)
				if err := runInitStep(progress, "Write local host config", func() error {
					_, err := a.writeHostFile(root, values)
					return err
				}); err != nil {
					return err
				}
				resolvedHost = values.hostName
			}
			return runInitStep(progress, "Write global workdir", func() error {
				host, err := a.finishInitWith(root, resolvedHost, true, io.Discard)
				if err == nil {
					resolvedHost = host
				}
				return err
			})
		}

		steps := []struct {
			label string
			run   func() error
		}{
			{label: "Create repository directory", run: func() error { return a.ensureInitDirs(root) }},
			{label: "Write .dotkit/config.yaml", run: func() error {
				_, err := a.writeInitConfig(root)
				return err
			}},
			{label: "Write age.sh encryption script", run: func() error {
				_, err := a.writeInitAgeScript(root)
				return err
			}},
			{label: "Write bw-keychain.sh unlock helper", run: func() error {
				_, err := a.writeInitBWKeychainScript(root)
				return err
			}},
		}
		if result.WriteMachine {
			values := machineInputFromTUI(result.Machine)
			steps = append(steps, struct {
				label string
				run   func() error
			}{
				label: "Write local host config",
				run: func() error {
					_, err := a.writeHostFile(root, values)
					return err
				},
			})
			resolvedHost = values.hostName
		}
		steps = append(steps, struct {
			label string
			run   func() error
		}{
			label: "Update .gitignore",
			run:   func() error { return a.ensureGitignore(root) },
		})
		if !result.ExistingGit {
			steps = append(steps, struct {
				label string
				run   func() error
			}{
				label: "Initialize Git repository",
				run:   func() error { return runGit(root, "init") },
			})
		}
		steps = append(steps, struct {
			label string
			run   func() error
		}{
			label: "Write global workdir",
			run: func() error {
				host, err := a.finishInitWith(root, resolvedHost, true, io.Discard)
				if err == nil {
					resolvedHost = host
				}
				return err
			},
		})
		for _, step := range steps {
			if err := runInitStep(progress, step.label, step.run); err != nil {
				return err
			}
		}
		return nil
	}

	result, err := a.runInitWizard(a.context(), wizardOptions, executor)
	if errors.Is(err, tui.ErrCanceled) {
		fmt.Fprintln(a.Stdout, "Canceled.")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "Initialized %s\n", result.Directory)
	path, err := config.GlobalConfigPath()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "Wrote %s to global workdir: %s\n", result.Directory, path)
	if resolvedHost != "" {
		fmt.Fprintf(a.Stdout, "Local host: %s\n", resolvedHost)
	}
	return nil
}

func runInitStep(progress func(tui.InitStepUpdate), label string, fn func() error) error {
	progress(tui.InitStepUpdate{Label: label, Status: tui.InitStepRunning})
	if err := fn(); err != nil {
		progress(tui.InitStepUpdate{Label: label, Status: tui.InitStepFailed, Detail: err.Error()})
		return err
	}
	progress(tui.InitStepUpdate{Label: label, Status: tui.InitStepDone})
	return nil
}

func (a *App) inspectInitDirectory(path string) (tui.DirectoryInfo, error) {
	absolute, err := a.absolute(path)
	if err != nil {
		return tui.DirectoryInfo{}, err
	}
	info, err := os.Stat(absolute)
	if os.IsNotExist(err) {
		return tui.DirectoryInfo{Path: absolute, State: tui.DirectoryMissing}, nil
	}
	if err != nil {
		return tui.DirectoryInfo{}, err
	}
	if !info.IsDir() {
		return tui.DirectoryInfo{
			Path:    absolute,
			State:   tui.DirectoryInvalid,
			Message: fmt.Sprintf("%s exists and is not a directory", absolute),
		}, nil
	}
	dotkitRepo, err := a.isDotkitRepo(absolute)
	if err != nil {
		return tui.DirectoryInfo{
			Path:    absolute,
			State:   tui.DirectoryInvalid,
			Message: err.Error(),
		}, nil
	}
	if dotkitRepo {
		return tui.DirectoryInfo{Path: absolute, State: tui.DirectoryDotkit}, nil
	}
	if isGitRepo(absolute) {
		return tui.DirectoryInfo{Path: absolute, State: tui.DirectoryGit}, nil
	}
	return tui.DirectoryInfo{Path: absolute, State: tui.DirectoryPlain}, nil
}

func (a *App) detectedTuiMachine() tui.MachineInput {
	facts := a.hostFacts()
	username := strings.TrimSpace(facts["user"])
	hostname := strings.TrimSpace(facts["hostname"])
	hostName := ""
	if username != "" || hostname != "" {
		hostName = sanitizeAppName(strings.Trim(username+"-"+hostname, "-"))
	}
	return tui.MachineInput{
		Username:        username,
		OperatingSystem: strings.TrimSpace(facts["os"]),
		Distro:          strings.TrimSpace(facts["distro"]),
		Hostname:        hostname,
		Architecture:    strings.TrimSpace(facts["arch"]),
		HostName:        hostName,
	}
}

func machineInputFromTUI(values tui.MachineInput) machineInput {
	hostName := strings.TrimSpace(values.HostName)
	if hostName == "" {
		hostName = sanitizeAppName(strings.Trim(values.Username+"-"+values.Hostname, "-"))
	}
	return machineInput{
		username:        strings.TrimSpace(values.Username),
		operatingSystem: strings.TrimSpace(values.OperatingSystem),
		distro:          strings.TrimSpace(values.Distro),
		hostname:        strings.TrimSpace(values.Hostname),
		architecture:    strings.TrimSpace(values.Architecture),
		hostName:        hostName,
	}
}
