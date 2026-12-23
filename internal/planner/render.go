package planner

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type planPalette struct {
	header         lipgloss.Style
	host           lipgloss.Style
	meta           lipgloss.Style
	app            lipgloss.Style
	branch         lipgloss.Style
	id             lipgloss.Style
	description    lipgloss.Style
	packageGroup   lipgloss.Style
	cleanupGroup   lipgloss.Style
	hookGroup      lipgloss.Style
	deployGroup    lipgloss.Style
	restoreGroup   lipgloss.Style
	fallbackGroup  lipgloss.Style
	emptyPlanStyle lipgloss.Style
}

type planTreeNode struct {
	label    string
	children []*planTreeNode
}

func newPlanPalette(writer io.Writer) planPalette {
	renderer := lipgloss.NewRenderer(writer)
	return planPalette{
		header:         renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("45")),
		host:           renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("111")),
		meta:           renderer.NewStyle().Foreground(lipgloss.Color("245")),
		app:            renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("177")),
		branch:         renderer.NewStyle().Foreground(lipgloss.Color("240")),
		id:             renderer.NewStyle().Foreground(lipgloss.Color("109")),
		description:    renderer.NewStyle(),
		packageGroup:   renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("214")),
		cleanupGroup:   renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("203")),
		hookGroup:      renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("170")),
		deployGroup:    renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("78")),
		restoreGroup:   renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("81")),
		fallbackGroup:  renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("250")),
		emptyPlanStyle: renderer.NewStyle().Bold(true).Foreground(lipgloss.Color("78")),
	}
}

func (p *Plan) Print(writer io.Writer) {
	palette := newPlanPalette(writer)
	if len(p.Operations) == 0 {
		fmt.Fprintln(writer, palette.emptyPlanStyle.Render("✓ 没有需要执行的操作。"))
		return
	}

	parts := []string{palette.header.Render("dotkit 执行计划")}
	if len(p.Hosts) > 0 {
		if host := strings.TrimSpace(strings.Join(p.Hosts, ", ")); host != "" {
			parts = append(parts, palette.host.Render(host))
		}
	}
	parts = append(parts, palette.meta.Render(fmt.Sprintf("%d 项操作", len(p.Operations))))
	fmt.Fprintln(writer, strings.Join(parts, palette.branch.Render(" · ")))

	renderPlanTree(writer, buildPlanTree(p.Operations, palette), "", palette)
}

func buildPlanTree(operations []Operation, palette planPalette) []*planTreeNode {
	var nodes []*planTreeNode
	for index := 0; index < len(operations); {
		app := operationApp(operations[index])
		appNode := &planTreeNode{label: palette.app.Render(app)}
		appEnd := index
		for appEnd < len(operations) && operationApp(operations[appEnd]) == app {
			groupName, groupStyle := operationGroup(operations[appEnd], palette)
			groupEnd := appEnd
			for groupEnd < len(operations) &&
				operationApp(operations[groupEnd]) == app &&
				operationGroupName(operations[groupEnd]) == groupName {
				groupEnd++
			}
			groupNode := &planTreeNode{
				label: groupStyle.Render(fmt.Sprintf("%s (%d)", groupName, groupEnd-appEnd)),
			}
			for _, operation := range operations[appEnd:groupEnd] {
				groupNode.children = append(groupNode.children, &planTreeNode{
					label: palette.id.Render("["+operation.ID+"]") + " " + palette.description.Render(operation.Description),
				})
			}
			appNode.children = append(appNode.children, groupNode)
			appEnd = groupEnd
		}
		nodes = append(nodes, appNode)
		index = appEnd
	}
	return nodes
}

func renderPlanTree(writer io.Writer, nodes []*planTreeNode, prefix string, palette planPalette) {
	for index, node := range nodes {
		last := index == len(nodes)-1
		connector := "├── "
		childPrefix := prefix + "│   "
		if last {
			connector = "└── "
			childPrefix = prefix + "    "
		}
		fmt.Fprintf(writer, "%s%s\n", palette.branch.Render(prefix+connector), node.label)
		renderPlanTree(writer, node.children, childPrefix, palette)
	}
}

func operationApp(operation Operation) string {
	if strings.TrimSpace(operation.App) == "" {
		return "主机级"
	}
	return operation.App
}

func operationGroup(operation Operation, palette planPalette) (string, lipgloss.Style) {
	switch operation.Kind {
	case PackageInstall, PackageObserve:
		return operationGroupName(operation), palette.packageGroup
	case PackageUninstall, PackageRelease:
		return operationGroupName(operation), palette.cleanupGroup
	case Hook:
		return operationGroupName(operation), palette.hookGroup
	case Deploy:
		return operationGroupName(operation), palette.deployGroup
	case RestoreFile:
		return operationGroupName(operation), palette.restoreGroup
	default:
		return operationGroupName(operation), palette.fallbackGroup
	}
}

func operationGroupName(operation Operation) string {
	switch operation.Kind {
	case PackageInstall:
		return "软件包安装"
	case PackageObserve:
		return "软件包登记"
	case PackageUninstall:
		return "软件包卸载"
	case PackageRelease:
		return "包引用清理"
	case Deploy:
		return "配置部署"
	case RestoreFile:
		return "配置恢复"
	case Hook:
		phase := strings.TrimSpace(operation.HookPhase)
		if phase == "" {
			phase = "hook"
		}
		return "Hook · " + phase
	default:
		return string(operation.Kind)
	}
}
