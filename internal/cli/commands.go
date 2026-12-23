package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var dotkitCommandGroups = []*cobra.Group{
	{ID: "setup", Title: "初始化:"},
	{ID: "config", Title: "配置:"},
	{ID: "crypto", Title: "加解密:"},
	{ID: "apply", Title: "应用与撤销:"},
	{ID: "other", Title: "其他:"},
}

var dotkitCommandOrder = []string{
	"init",
	"add",
	"edit",
	"encrypt",
	"decrypt",
	"apply",
	"unapply",
	"help",
	"completion",
}

func (a *App) newRootCommand() *cobra.Command {
	cobra.EnableCommandSorting = false
	root := &cobra.Command{
		Use:           "dotkit",
		Short:         "声明式 dotfile、软件包与 Hook 管理工具",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetIn(a.Stdin)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.SetUsageTemplate(usageTemplate)
	root.AddGroup(dotkitCommandGroups...)
	root.AddCommand(
		a.newInitCommand(),
		a.newApplyCommand(),
		a.newUnapplyCommand(),
		a.newAddCommand(),
		a.newEditCommand(),
		a.newEncryptCommand("encrypt"),
		a.newEncryptCommand("decrypt"),
	)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, command := range root.Commands() {
		switch command.Name() {
		case "init":
			command.GroupID = "setup"
		case "add", "edit":
			command.GroupID = "config"
		case "encrypt", "decrypt":
			command.GroupID = "crypto"
		case "apply", "unapply":
			command.GroupID = "apply"
		default:
			command.GroupID = "other"
		}
		switch command.Name() {
		case "help":
			command.Short = "查看命令帮助"
			command.Long = ""
		case "completion":
			command.Short = "生成 Shell 自动补全脚本"
			command.Long = "生成 dotkit 在指定 Shell 中的自动补全脚本。"
			for _, shell := range command.Commands() {
				shell.Long = ""
				switch shell.Name() {
				case "bash":
					shell.Short = "生成 Bash 补全脚本"
				case "zsh":
					shell.Short = "生成 Zsh 补全脚本"
				case "fish":
					shell.Short = "生成 Fish 补全脚本"
				case "powershell":
					shell.Short = "生成 PowerShell 补全脚本"
				}
			}
		}
	}
	localizeHelpFlags(root)
	return root
}

func localizeHelpFlags(command *cobra.Command) {
	command.InitDefaultHelpFlag()
	if flag := command.Flags().Lookup("help"); flag != nil {
		flag.Usage = "查看帮助"
	}
	for _, child := range command.Commands() {
		localizeHelpFlags(child)
	}
}

const usageTemplate = `用法:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if .HasAvailableSubCommands}}

{{dotkitCommandGroups .}}{{end}}{{if .HasAvailableLocalFlags}}

参数:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

全局参数:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

使用 "{{.CommandPath}} [command] --help" 查看命令帮助。{{end}}
`

func init() {
	cobra.AddTemplateFunc("dotkitCommandGroups", dotkitCommandGroupsText)
}

func dotkitCommandGroupsText(command *cobra.Command) string {
	if !command.HasAvailableSubCommands() {
		return ""
	}
	available := func(sub *cobra.Command) bool {
		return sub.IsAvailableCommand() || sub.Name() == "help"
	}
	groups := command.Groups()
	if len(groups) == 0 {
		var lines []string
		for _, sub := range command.Commands() {
			if !available(sub) {
				continue
			}
			lines = append(lines, fmt.Sprintf("  %-*s %s", sub.NamePadding(), sub.Name(), sub.Short))
		}
		return strings.Join(lines, "\n")
	}

	byName := map[string]*cobra.Command{}
	for _, sub := range command.Commands() {
		if available(sub) {
			byName[sub.Name()] = sub
		}
	}
	ordered := make([]*cobra.Command, 0, len(byName))
	seen := map[string]bool{}
	for _, name := range dotkitCommandOrder {
		if sub, ok := byName[name]; ok {
			ordered = append(ordered, sub)
			seen[name] = true
		}
	}
	for _, sub := range command.Commands() {
		if available(sub) && !seen[sub.Name()] {
			ordered = append(ordered, sub)
		}
	}

	groupByID := map[string]*cobra.Group{}
	for _, group := range command.Groups() {
		groupByID[group.ID] = group
	}
	orderedGroups := make([]*cobra.Group, 0, len(groups))
	for _, group := range dotkitCommandGroups {
		if groupByID[group.ID] != nil {
			orderedGroups = append(orderedGroups, groupByID[group.ID])
		}
	}
	for _, group := range groups {
		if !containsGroup(orderedGroups, group.ID) {
			orderedGroups = append(orderedGroups, group)
		}
	}

	var blocks []string
	for _, group := range orderedGroups {
		var lines []string
		for _, sub := range ordered {
			if sub.GroupID != group.ID {
				continue
			}
			lines = append(lines, fmt.Sprintf("  %-*s %s", sub.NamePadding(), sub.Name(), sub.Short))
		}
		if len(lines) == 0 {
			continue
		}
		blocks = append(blocks, group.Title+"\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n")
}

func containsGroup(groups []*cobra.Group, id string) bool {
	for _, group := range groups {
		if group.ID == id {
			return true
		}
	}
	return false
}

func (a *App) newInitCommand() *cobra.Command {
	options := initOptions{}
	command := &cobra.Command{
		Use:   "init",
		Short: "选择本地或 Git 模式初始化 dotfile 仓库",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandInit(options)
		},
	}
	command.Flags().StringVar(&options.directory, "dir", "", "dotfile 仓库目录（默认 ~/.dotfile）")
	command.Flags().StringVar(&options.mode, "mode", "", "初始化模式：local 或 git")
	command.Flags().StringVar(&options.url, "url", "", "Git 仓库地址（配合 --mode git）")
	command.Flags().StringVar(&options.branch, "branch", "", "Git 分支（配合 --mode git）")
	command.Flags().BoolVar(&options.printConfig, "print-config", false, "打印初始化默认配置并退出")
	return command
}

func (a *App) newApplyCommand() *cobra.Command {
	options := applyFlags{}
	command := &cobra.Command{
		Use:   "apply",
		Short: "生成并执行部署计划",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandApply(options)
		},
	}
	command.Flags().StringVarP(&options.host, "host", "f", "", "主机声明文件")
	command.Flags().StringVar(&options.root, "root", "", "dotfile 仓库根目录")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "只展示计划，不修改文件")
	command.Flags().BoolVar(&options.yes, "yes", false, "跳过确认")
	command.Flags().BoolVar(&options.skipPackages, "skip-packages", false, "跳过包检查与安装，只处理配置")
	command.Flags().BoolVar(&options.skipConfig, "skip-config", false, "只处理软件包，不部署配置")
	return command
}

func (a *App) newUnapplyCommand() *cobra.Command {
	options := unapplyOptions{}
	command := &cobra.Command{
		Use:   "unapply",
		Short: "撤销 apply：恢复 dotfile 并卸载软件包",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandUnapply(options)
		},
	}
	command.Flags().StringVarP(&options.host, "host", "f", "", "主机声明文件")
	command.Flags().StringVar(&options.root, "root", "", "dotfile 仓库根目录")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "只展示计划，不修改文件")
	command.Flags().BoolVar(&options.yes, "yes", false, "跳过确认")
	command.Flags().BoolVar(&options.force, "force", false, "备份后移除被修改或共享的目标")
	command.Flags().BoolVar(&options.skipPackages, "skip-packages", false, "只恢复配置，跳过软件包卸载")
	command.Flags().BoolVar(&options.skipConfig, "skip-config", false, "只处理软件包，不恢复配置")
	return command
}

func (a *App) newAddCommand() *cobra.Command {
	options := addOptions{}
	command := &cobra.Command{
		Use:   "add SOURCE",
		Short: "登记 dotfile 到仓库",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandAdd(options, args[0])
		},
	}
	command.Flags().StringVar(&options.name, "name", "", "应用名称（默认从 SOURCE 推断）")
	command.Flags().StringVar(&options.mode, "mode", "symlink", "部署模式：symlink、copy 或 template")
	command.Flags().StringVar(&options.permissions, "permissions", "", "八进制权限，例如 0755")
	command.Flags().StringVar(&options.target, "target", "", "覆盖部署目标路径")
	command.Flags().StringVar(&options.root, "root", "", "dotfile 仓库根目录")
	command.Flags().StringVar(&options.onConflict, "on-conflict", "", "冲突策略：overwrite、rename 或 prompt")
	command.Flags().BoolVar(&options.replace, "replace", false, "登记后只部署这个 dotfile")
	return command
}

func (a *App) newEditCommand() *cobra.Command {
	var root string
	command := &cobra.Command{
		Use:   "edit PATH",
		Short: "编辑已登记的 dotfile",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandEdit(root, args[0])
		},
	}
	command.Flags().StringVar(&root, "root", "", "dotfile 仓库根目录")
	return command
}

func (a *App) newEncryptCommand(action string) *cobra.Command {
	options := encryptionOptions{}
	short := "原地加密文件并自动更新加密规则"
	if action == "decrypt" {
		short = "原地解密已配置的加密文件"
	}
	command := &cobra.Command{
		Use:   action + " [PATH...]",
		Short: short,
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandEncryptDecrypt(action, options, args)
		},
	}
	command.Flags().StringVar(&options.root, "root", "", "dotfile 仓库根目录")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "只展示将处理的文件")
	return command
}
