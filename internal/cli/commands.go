package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var dotkitCommandGroups = []*cobra.Group{
	{ID: "setup", Title: "Initialization:"},
	{ID: "config", Title: "Configuration:"},
	{ID: "crypto", Title: "Encryption:"},
	{ID: "apply", Title: "Apply & Unapply:"},
	{ID: "other", Title: "Other:"},
}

var dotkitCommandOrder = []string{
	"init",
	"add",
	"edit",
	"list-file",
	"vim-wrapper",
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
		Short:         "Declarative dotfile, package, and hook manager",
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
		a.newListFileCommand(),
		a.newVimWrapperCommand(),
		a.newEncryptCommand("encrypt"),
		a.newEncryptCommand("decrypt"),
	)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, command := range root.Commands() {
		switch command.Name() {
		case "init":
			command.GroupID = "setup"
		case "add", "edit", "list-file", "vim-wrapper":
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
			command.Short = "Show command help"
			command.Long = ""
		case "completion":
			command.Short = "Generate shell completion scripts"
			command.Long = "Generate a completion script for the selected shell."
			for _, shell := range command.Commands() {
				shell.Long = ""
				switch shell.Name() {
				case "bash":
					shell.Short = "Generate a Bash completion script"
				case "zsh":
					shell.Short = "Generate a Zsh completion script"
				case "fish":
					shell.Short = "Generate a Fish completion script"
				case "powershell":
					shell.Short = "Generate a PowerShell completion script"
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
		flag.Usage = "Show help"
	}
	for _, child := range command.Commands() {
		localizeHelpFlags(child)
	}
}

const usageTemplate = `Usage:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if .HasAvailableSubCommands}}

{{dotkitCommandGroups .}}{{end}}{{if .HasAvailableLocalFlags}}

Flags:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

Global Flags:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} [command] --help" for more information about a command.{{end}}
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
		Short: "Initialize a dotfile repository in local or Git mode",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandInit(options)
		},
	}
	command.Flags().StringVar(&options.directory, "dir", "", "dotfile repository directory (default ~/.dotfile)")
	command.Flags().StringVar(&options.mode, "mode", "", "initialization mode: local or git")
	command.Flags().StringVar(&options.url, "url", "", "Git repository URL (with --mode git)")
	command.Flags().StringVar(&options.branch, "branch", "", "Git branch (with --mode git)")
	command.Flags().BoolVar(&options.printConfig, "print-config", false, "print the default initialization config and exit")
	return command
}

func (a *App) newApplyCommand() *cobra.Command {
	options := applyFlags{}
	command := &cobra.Command{
		Use:   "apply",
		Short: "Build and execute a deployment plan",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandApply(options)
		},
	}
	command.Flags().StringVarP(&options.host, "host", "f", "", "host declaration file")
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "show the plan without modifying files")
	command.Flags().BoolVar(&options.yes, "yes", false, "skip confirmation")
	command.Flags().BoolVar(&options.skipPackages, "skip-packages", false, "skip package checks and installation")
	command.Flags().BoolVar(&options.skipConfig, "skip-config", false, "skip config deployment")
	return command
}

func (a *App) newUnapplyCommand() *cobra.Command {
	options := unapplyOptions{}
	command := &cobra.Command{
		Use:   "unapply",
		Short: "Revert apply: restore dotfiles and uninstall packages",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandUnapply(options)
		},
	}
	command.Flags().StringVarP(&options.host, "host", "f", "", "host declaration file")
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "show the plan without modifying files")
	command.Flags().BoolVar(&options.yes, "yes", false, "skip confirmation")
	command.Flags().BoolVar(&options.force, "force", false, "back up and remove modified or shared targets")
	command.Flags().BoolVar(&options.skipPackages, "skip-packages", false, "restore configs only and keep package state")
	command.Flags().BoolVar(&options.skipConfig, "skip-config", false, "skip config restore and only handle packages")
	return command
}

func (a *App) newAddCommand() *cobra.Command {
	options := addOptions{}
	command := &cobra.Command{
		Use:   "add SOURCE",
		Short: "Register a dotfile in the repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandAdd(options, args[0])
		},
	}
	command.Flags().StringVar(&options.name, "name", "", "app name (inferred from SOURCE by default)")
	command.Flags().StringVar(&options.permissions, "permissions", "", "octal permissions, for example 0755")
	command.Flags().StringVar(&options.target, "target", "", "override the deployment target path")
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	command.Flags().StringVar(&options.onConflict, "on-conflict", "", "conflict strategy: overwrite, rename, or prompt")
	command.Flags().BoolVar(&options.replace, "replace", false, "deploy only this dotfile after registration")
	return command
}

func (a *App) newEditCommand() *cobra.Command {
	var root string
	command := &cobra.Command{
		Use:   "edit PATH",
		Short: "Edit a registered dotfile",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandEdit(root, args[0])
		},
	}
	command.Flags().StringVar(&root, "root", "", "dotfile repository root")
	return command
}

func (a *App) newListFileCommand() *cobra.Command {
	options := listFileOptions{}
	command := &cobra.Command{
		Use:   "list-file",
		Short: "List managed target files",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandListFile(options)
		},
	}
	command.Flags().StringArrayVarP(&options.hosts, "host", "f", nil, "host declaration file (repeatable)")
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	return command
}

func (a *App) newVimWrapperCommand() *cobra.Command {
	options := vimWrapperOptions{}
	command := &cobra.Command{
		Use:   "vim-wrapper",
		Short: "Select host files and print a Zsh Vim wrapper",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.commandVimWrapper(options)
		},
	}
	command.Flags().StringArrayVarP(&options.hosts, "host", "f", nil, "host declaration file (repeatable; skips selection)")
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	command.Flags().BoolVar(&options.all, "all", false, "use all host files without prompting")
	return command
}

func (a *App) newEncryptCommand(action string) *cobra.Command {
	options := encryptionOptions{}
	short := "Encrypt files in place and update encryption rules"
	if action == "decrypt" {
		short = "Decrypt configured encrypted files in place"
	}
	command := &cobra.Command{
		Use:   action + " [PATH...]",
		Short: short,
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			return a.commandEncryptDecrypt(action, options, args)
		},
	}
	command.Flags().StringVar(&options.root, "root", "", "dotfile repository root")
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "show the files that would be processed")
	return command
}
