package cli

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed assets/age.sh
var defaultAgeScript []byte

//go:embed assets/bw-keychain.sh
var defaultBWKeychainScript []byte

type initOptions struct {
	directory   string
	mode        string
	url         string
	branch      string
	printConfig bool
}

func (a *App) commandInit(options initOptions) error {
	if options.printConfig {
		fmt.Fprint(a.Stdout, defaultConfigYAML)
		return nil
	}
	directory, mode, url, branch := options.directory, options.mode, options.url, options.branch
	if mode != "" {
		var err error
		mode, err = normalizeInitMode(mode)
		if err != nil {
			return err
		}
	}
	if mode == "local" && (url != "" || branch != "") {
		return fmt.Errorf("--url and --branch require --mode git")
	}
	if directory == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		directory = filepath.Join(home, ".dotfile")
	}
	root, err := a.absolute(directory)
	if err != nil {
		return err
	}
	info, statErr := os.Stat(root)
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if statErr == nil && !info.IsDir() {
		return fmt.Errorf("%s exists and is not a directory", root)
	}
	if a.useInitWizard() {
		if statErr == nil {
			dotkitRepo, err := a.isDotkitRepo(root)
			if err != nil {
				return err
			}
			if !dotkitRepo && !isGitRepo(root) {
				return fmt.Errorf("directory %s already exists", root)
			}
		}
		return a.commandInitTUI(options, root)
	}
	if statErr == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s exists and is not a directory", root)
		}
		dotkitRepo, err := a.isDotkitRepo(root)
		if err != nil {
			return err
		}
		if dotkitRepo {
			hostName, err := a.writeMachineConfig(root)
			if err != nil {
				return err
			}
			return a.finishInit(root, hostName)
		}
		if isGitRepo(root) {
			confirmed, err := a.uiRequiredConfirm(
				"Initialize existing Git repository",
				"This directory is a Git repository but not a dotkit repository. Continue initialization?",
				"Continue",
				"Cancel",
			)
			if err != nil {
				return err
			}
			if !confirmed {
				fmt.Fprintln(a.Stdout, "Canceled.")
				return nil
			}
			hostName, err := a.initializeLocal(root, true)
			if err != nil {
				return err
			}
			return a.finishInit(root, hostName)
		}
		return fmt.Errorf("directory %s already exists", root)
	}
	if mode == "" {
		mode, err = a.chooseInitMode()
		if err != nil {
			return err
		}
	}
	if mode == "local" {
		if url != "" || branch != "" {
			return fmt.Errorf("--url and --branch require --mode git")
		}
		hostName, err := a.initializeLocal(root, false)
		if err != nil {
			_ = os.RemoveAll(root)
			return err
		}
		return a.finishInit(root, hostName)
	}
	if mode == "git" {
		if strings.TrimSpace(url) == "" {
			url, err = a.uiInput("Git repository URL", "Enter a repository URL to clone and validate", "", "https://github.com/...")
			if err != nil {
				return err
			}
			if strings.TrimSpace(url) == "" {
				return fmt.Errorf("Git repository URL cannot be empty")
			}
		}
		if err := a.cloneRepository(url, branch, root); err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "Fetched %s to %s\n", url, root)
		hostName, err := a.writeMachineConfig(root)
		if err != nil {
			return err
		}
		return a.finishInit(root, hostName)
	}
	return fmt.Errorf("invalid mode %q; use local or git", mode)
}

func (a *App) chooseInitMode() (string, error) {
	return a.uiSelect(
		"Select initialization mode",
		"Create a new local dotfile repository or fetch an existing config from Git",
		[]uiOption{
			{Label: "Local initialization", Value: "local"},
			{Label: "Fetch from Git", Value: "git"},
		},
		0,
	)
}

func normalizeInitMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "local":
		return "local", nil
	case "git", "github":
		return "git", nil
	default:
		return "", fmt.Errorf("invalid mode %q; use local or git", mode)
	}
}

func (a *App) initializeLocal(root string, existingGit bool) (string, error) {
	values, hostData, err := a.collectHostConfig()
	if err != nil {
		return "", err
	}
	if err := a.ensureInitDirs(root); err != nil {
		return "", err
	}
	configPath, err := a.writeInitConfig(root)
	if err != nil {
		return "", err
	}
	ageScriptPath, err := a.writeInitAgeScript(root)
	if err != nil {
		return "", err
	}
	bwKeychainPath, err := a.writeInitBWKeychainScript(root)
	if err != nil {
		return "", err
	}
	hostFile, err := writeHostData(root, values.hostName, hostData)
	if err != nil {
		return "", err
	}
	if err := a.ensureGitignore(root); err != nil {
		return "", err
	}
	if !existingGit {
		if err := runGit(root, "init"); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(a.Stdout, "Initialized %s\n", root)
	fmt.Fprintf(
		a.Stdout,
		"Config: %s\nHost config: %s\nEncryption script: %s\nSession helper: %s\n",
		configPath,
		hostFile,
		ageScriptPath,
		bwKeychainPath,
	)
	return values.hostName, nil
}

func (a *App) writeMachineConfig(root string) (string, error) {
	confirmed, err := a.uiRequiredConfirm(
		"Write current machine config",
		"Generate and write a host declaration for this machine?",
		"Write",
		"Skip",
	)
	if err != nil {
		return "", err
	}
	if !confirmed {
		fmt.Fprintln(a.Stdout, "Machine config not written.")
		return "", nil
	}
	values, hostData, err := a.collectHostConfig()
	if err != nil {
		return "", err
	}
	hostFile, err := writeHostData(root, values.hostName, hostData)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(a.Stdout, "Wrote machine config: %s\n", hostFile)
	return values.hostName, nil
}

func (a *App) collectHostConfig() (machineInput, string, error) {
	detected := a.hostFacts()
	values, err := a.uiMachineInput(detected)
	if err != nil {
		return machineInput{}, "", err
	}
	return values, hostDataFor(values), nil
}

func hostDataFor(values machineInput) string {
	return fmt.Sprintf(defaultHostYAML,
		yamlString(values.hostName),
		yamlString(values.username),
		yamlString(values.operatingSystem),
		yamlString(values.distro),
		yamlString(values.hostname),
		yamlString(values.architecture),
	)
}

func (a *App) ensureInitDirs(root string) error {
	for _, path := range []string{
		filepath.Join(root, ".dotkit", "applications"),
		filepath.Join(root, ".dotkit", "hosts"),
		filepath.Join(root, ".dotkit", "hooks", "encryption"),
		filepath.Join(root, ".configs"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) writeInitConfig(root string) (string, error) {
	configPath := filepath.Join(root, ".dotkit", "config.yaml")
	if err := os.WriteFile(configPath, []byte(defaultConfigYAML), 0o644); err != nil {
		return "", err
	}
	return configPath, nil
}

func (a *App) writeInitAgeScript(root string) (string, error) {
	ageScriptPath := filepath.Join(root, ".dotkit", "hooks", "encryption", "age.sh")
	if err := os.WriteFile(ageScriptPath, defaultAgeScript, 0o755); err != nil {
		return "", err
	}
	if err := os.Chmod(ageScriptPath, 0o755); err != nil {
		return "", err
	}
	return ageScriptPath, nil
}

func (a *App) writeInitBWKeychainScript(root string) (string, error) {
	scriptPath := filepath.Join(root, ".dotkit", "hooks", "encryption", "bw-keychain.sh")
	if err := os.WriteFile(scriptPath, defaultBWKeychainScript, 0o755); err != nil {
		return "", err
	}
	if err := os.Chmod(scriptPath, 0o755); err != nil {
		return "", err
	}
	return scriptPath, nil
}

func writeHostData(root, hostName, hostData string) (string, error) {
	hostDir := filepath.Join(root, ".dotkit", "hosts")
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		return "", err
	}
	hostFile := filepath.Join(hostDir, sanitizeAppName(hostName)+".yaml")
	if err := os.WriteFile(hostFile, []byte(hostData), 0o644); err != nil {
		return "", err
	}
	return hostFile, nil
}

func (a *App) writeHostFile(root string, values machineInput) (string, error) {
	return writeHostData(root, values.hostName, hostDataFor(values))
}

func (a *App) cloneRepository(url, branch, root string) error {
	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, "."+filepath.Base(root)+".dotkit-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--", url, staging)
	command := exec.Command("git", args...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	dotkitRepo, err := a.isDotkitRepo(staging)
	if err != nil {
		return err
	}
	if !dotkitRepo {
		return fmt.Errorf("repository is missing .dotkit/config.yaml")
	}
	if err := os.Rename(staging, root); err != nil {
		return err
	}
	return nil
}

func runGit(root string, args ...string) error {
	command := exec.Command("git", args...)
	command.Dir = root
	command.Stdout = nil
	command.Stderr = nil
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func yamlString(value string) string {
	return fmt.Sprintf("%q", value)
}

const defaultConfigYAML = `project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  hooks_dir: .dotkit/hooks
  state_dir: .dotkit/.state

package_managers:
  strategy: priority
  platforms:
    darwin:
      - brew
      - npm
    linux:
      - pacman
      - brew
      - npm
    windows:
      - winget
      - scoop
      - npm
  managers:
    brew:
      executable: brew
      commands:
        installed: ["$executable", list, --versions, "$package"]
        install: [install, "$package", "$args"]
        uninstall: [uninstall, "$package"]
    pacman:
      executable: pacman
      commands:
        installed: ["$executable", -Q, "$package"]
        install: [sudo, pacman, -S, --needed, "$package", "$args"]
        uninstall: [sudo, pacman, -Rns, "$package"]
    winget:
      executable: winget
      commands:
        install: [install, --id, "$package", --exact, "$args"]
        uninstall: [uninstall, --id, "$package", --exact]
    scoop:
      executable: scoop
      commands:
        installed: ["$executable", info, "$package"]
        install: [install, "$package", "$args"]
        uninstall: [uninstall, "$package"]
    npm:
      executable: npm
      commands:
        installed: ["$executable", list, -g, --depth=0, "$package"]
        install: [install, -g, "$package", "$args"]
        uninstall: [uninstall, -g, "$package"]

config:
  backup_existing: true
  overwrite: true
  backup_suffix: ".dotkit.bak"
  continue_on_error: false

hooks:
  defaults:
    working_dir: ""
    timeout: 60s
    interactive: false
    continue_on_error: false

encryption:
  magic_header: age-encryption.org/v1
  run:
    - ./.dotkit/hooks/encryption/age.sh
    - "{action}"
    - "{file}"
  timeout: 60s
  session:
    env: BW_SESSION
    interactive: false
    command:
      - ./.dotkit/hooks/encryption/bw-keychain.sh
    # Native bw unlock alternative:
    # interactive: true
    # command:
    #   - bw
    #   - unlock
    #   - --raw
    timeout: 2m
`

const defaultHostYAML = `- name: %s
  when:
    user: [%s]
    os: [%s]
    distro: [%s]
    hostname: [%s]
    arch: [%s]
  applications:
    selector: {}
    include: []
    exclude: []
`
