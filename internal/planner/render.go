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
		fmt.Fprintln(writer, palette.emptyPlanStyle.Render("✓ No operations to run."))
		return
	}

	parts := []string{palette.header.Render("dotkit plan")}
	if len(p.Hosts) > 0 {
		if host := strings.TrimSpace(strings.Join(p.Hosts, ", ")); host != "" {
			parts = append(parts, palette.host.Render(host))
		}
	}
	operationCount := fmt.Sprintf("%d operations", len(p.Operations))
	if len(p.Operations) == 1 {
		operationCount = "1 operation"
	}
	parts = append(parts, palette.meta.Render(operationCount))
	fmt.Fprintln(writer, strings.Join(parts, palette.branch.Render(" · ")))

	renderPlanTree(writer, buildPlanTree(p.Operations, palette), "", palette)
}

func buildPlanTree(operations []Operation, palette planPalette) []*planTreeNode {
	var nodes []*planTreeNode
	for _, group := range GroupOperations(operations) {
		appNode := &planTreeNode{label: palette.app.Render(group.App)}
		for _, section := range group.Sections {
			_, groupStyle := operationGroup(section.Operations[0], palette)
			groupNode := &planTreeNode{
				label: groupStyle.Render(fmt.Sprintf("%s (%d)", section.Name, len(section.Operations))),
			}
			for _, operation := range section.Operations {
				groupNode.children = append(groupNode.children, &planTreeNode{
					label: palette.id.Render("["+operation.ID+"]") + " " + palette.description.Render(operation.Description),
				})
			}
			appNode.children = append(appNode.children, groupNode)
		}
		nodes = append(nodes, appNode)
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

func operationGroup(operation Operation, palette planPalette) (string, lipgloss.Style) {
	switch operation.Kind {
	case PackageInstall, PackageObserve:
		return OperationGroupName(operation), palette.packageGroup
	case PackageUninstall, PackageRelease:
		return OperationGroupName(operation), palette.cleanupGroup
	case Hook:
		return OperationGroupName(operation), palette.hookGroup
	case Deploy:
		return OperationGroupName(operation), palette.deployGroup
	case RestoreFile:
		return OperationGroupName(operation), palette.restoreGroup
	default:
		return OperationGroupName(operation), palette.fallbackGroup
	}
}
