package planner

import "strings"

// Group is an ordered application group from a plan. Sections keep the
// operation type order exactly as it appears in the plan.
type Group struct {
	App      string
	Sections []Section
}

// Section is an ordered run of operations of the same type within an app.
type Section struct {
	Name       string
	Operations []Operation
}

// GroupOperations groups operations by application and then by operation type
// while preserving plan order. It never sorts applications or operations.
func GroupOperations(operations []Operation) []Group {
	groups := make([]Group, 0)
	for index := 0; index < len(operations); {
		app := OperationApp(operations[index])
		group := Group{App: app}
		appEnd := index
		for appEnd < len(operations) && OperationApp(operations[appEnd]) == app {
			name := OperationGroupName(operations[appEnd])
			sectionEnd := appEnd
			for sectionEnd < len(operations) &&
				OperationApp(operations[sectionEnd]) == app &&
				OperationGroupName(operations[sectionEnd]) == name {
				sectionEnd++
			}
			group.Sections = append(group.Sections, Section{
				Name:       name,
				Operations: operations[appEnd:sectionEnd],
			})
			appEnd = sectionEnd
		}
		groups = append(groups, group)
		index = appEnd
	}
	return groups
}

// OperationApp returns the display name of the application owning an
// operation.
func OperationApp(operation Operation) string {
	if strings.TrimSpace(operation.App) == "" {
		return "Host"
	}
	return operation.App
}

// OperationGroupName returns the operation type label used by plan rendering.
func OperationGroupName(operation Operation) string {
	switch operation.Kind {
	case PackageInstall:
		return "Package install"
	case PackageObserve:
		return "Package check"
	case PackageUninstall:
		return "Package uninstall"
	case PackageRelease:
		return "Package release"
	case Deploy:
		return "Config deploy"
	case RestoreFile:
		return "Config restore"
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
