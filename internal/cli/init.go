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
		return fmt.Errorf("%s 已存在且不是目录", root)
	}
	if a.useInitWizard() {
		if statErr == nil {
			dotkitRepo, err := a.isDotkitRepo(root)
			if err != nil {
				return err
			}
			if !dotkitRepo && !isGitRepo(root) {
				return fmt.Errorf("目录 %s 已存在", root)
			}
		}
		return a.commandInitTUI(options, root)
	}
	if statErr == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s 已存在且不是目录", root)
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
				"初始化现有 Git 仓库",
				"该目录是 Git 仓库但不是 dotkit 仓库，是否继续初始化？",
				"继续初始化",
				"取消",
			)
			if err != nil {
				return err
			}
			if !confirmed {
				fmt.Fprintln(a.Stdout, "已取消。")
				return nil
			}
			hostName, err := a.initializeLocal(root, true)
			if err != nil {
				return err
			}
			return a.finishInit(root, hostName)
		}
		return fmt.Errorf("目录 %s 已存在", root)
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
			url, err = a.uiInput("Git 仓库地址", "输入需要克隆并校验的仓库 URL", "", "https://github.com/...")
			if err != nil {
				return err
			}
			if strings.TrimSpace(url) == "" {
				return fmt.Errorf("Git 仓库地址不能为空")
			}
		}
		if err := a.cloneRepository(url, branch, root); err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "已拉取 %s 到 %s\n", url, root)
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
		"选择初始化模式",
		"本地创建新的 dotfile 仓库，或从 Git 仓库拉取现有配置",
		[]uiOption{
			{Label: "本地初始化", Value: "local"},
			{Label: "从 Git 仓库拉取", Value: "git"},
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
	fmt.Fprintf(a.Stdout, "已初始化 %s\n", root)
	fmt.Fprintf(
		a.Stdout,
		"配置文件：%s\n主机配置：%s\n加密脚本：%s\n",
		configPath,
		hostFile,
		ageScriptPath,
	)
	return values.hostName, nil
}

func (a *App) writeMachineConfig(root string) (string, error) {
	confirmed, err := a.uiRequiredConfirm(
		"写入当前机器配置",
		"是否为当前机器生成并写入主机声明？",
		"写入",
		"跳过",
	)
	if err != nil {
		return "", err
	}
	if !confirmed {
		fmt.Fprintln(a.Stdout, "未写入机器配置。")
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
	fmt.Fprintf(a.Stdout, "已写入机器配置：%s\n", hostFile)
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
		return fmt.Errorf("仓库中缺少 .dotkit/config.yaml")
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
  default_mod: symlink
  backup_existing: true
  overwrite: true
  backup_suffix: ".dotkit.bak"
  continue_on_error: false

hooks:
  defaults:
    working_dir: ""
    timeout: 60s
    interactive: true
    continue_on_error: false

encryption:
  magic_header: age-encryption.org/v1
  run:
    - ./.dotkit/hooks/encryption/age.sh
    - "{action}"
    - "{file}"
  timeout: 60s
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
