package cli

import (
	"fmt"

	"dotkit/internal/planner"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

type dashboardItemFamily string

const (
	dashboardItemPackage dashboardItemFamily = "package"
	dashboardItemRule    dashboardItemFamily = "rule"
	dashboardItemTarget  dashboardItemFamily = "target"
	dashboardItemHook    dashboardItemFamily = "hook"
)

type dashboardItemKey struct {
	family dashboardItemFamily
	value  string
}

type dashboardItemRef struct {
	key dashboardItemKey
}

type dashboardInventory struct {
	apps               []tui.PlanApp
	itemRefs           [][]dashboardItemRef
	itemByKey          map[dashboardItemKey][]int
	checkpointAppIndex int
	checkpointIndex    int
}

func newDashboardInventory() *dashboardInventory {
	return &dashboardInventory{
		itemByKey:          make(map[dashboardItemKey][]int),
		checkpointAppIndex: -1,
		checkpointIndex:    -1,
	}
}

func packageDashboardItemKey(manager, pkg string) dashboardItemKey {
	return dashboardItemKey{
		family: dashboardItemPackage,
		value:  state.PackageKey(manager, pkg),
	}
}

func ruleDashboardItemKey(ruleID string) dashboardItemKey {
	return dashboardItemKey{family: dashboardItemRule, value: ruleID}
}

func targetDashboardItemKey(target string) dashboardItemKey {
	return dashboardItemKey{family: dashboardItemTarget, value: target}
}

func hookDashboardItemKey(hookID string) dashboardItemKey {
	return dashboardItemKey{family: dashboardItemHook, value: hookID}
}

func dashboardItemKeyForOperation(operation planner.Operation) (dashboardItemKey, bool) {
	switch operation.Kind {
	case planner.PackageObserve, planner.PackageInstall,
		planner.PackageUninstall, planner.PackageRelease:
		return packageDashboardItemKey(operation.Manager, operation.Package), true
	case planner.Deploy:
		return ruleDashboardItemKey(operation.Rule), true
	case planner.RestoreFile:
		return targetDashboardItemKey(operation.Target), true
	case planner.Hook:
		return hookDashboardItemKey(operation.ID), true
	default:
		return dashboardItemKey{}, false
	}
}

func normalizeDashboardItemRefs(
	items []tui.PlanItem,
	refs []dashboardItemRef,
) []dashboardItemRef {
	normalized := make([]dashboardItemRef, len(items))
	copy(normalized, refs)
	return normalized
}

func (inventory *dashboardInventory) appendApp(
	name string,
	items []tui.PlanItem,
	refs []dashboardItemRef,
) {
	if len(items) == 0 {
		return
	}
	inventory.apps = append(inventory.apps, tui.PlanApp{
		Name:  name,
		Items: items,
	})
	inventory.itemRefs = append(
		inventory.itemRefs,
		normalizeDashboardItemRefs(items, refs),
	)
}

func (inventory *dashboardInventory) appendOrMergeApp(
	name string,
	items []tui.PlanItem,
	refs []dashboardItemRef,
) {
	if len(items) == 0 {
		return
	}
	for appIndex := range inventory.apps {
		if appIndex == inventory.checkpointAppIndex ||
			inventory.apps[appIndex].Name != name {
			continue
		}
		inventory.apps[appIndex].Items = append(inventory.apps[appIndex].Items, items...)
		inventory.itemRefs[appIndex] = append(
			inventory.itemRefs[appIndex],
			normalizeDashboardItemRefs(items, refs)...,
		)
		return
	}
	inventory.appendApp(name, items, refs)
}

func (inventory *dashboardInventory) rebuildItemIndex() {
	inventory.itemByKey = make(map[dashboardItemKey][]int)
	index := 0
	for appIndex := range inventory.apps {
		if appIndex == inventory.checkpointAppIndex {
			inventory.checkpointIndex = index
		}
		refs := inventory.itemRefs[appIndex]
		for itemOffset := range inventory.apps[appIndex].Items {
			if itemOffset < len(refs) && refs[itemOffset].key.family != "" {
				key := refs[itemOffset].key
				inventory.itemByKey[key] = append(
					inventory.itemByKey[key],
					index,
				)
			}
			index++
		}
	}
}

func (inventory *dashboardInventory) operationItems(
	operation planner.Operation,
) ([]int, bool) {
	key, ok := dashboardItemKeyForOperation(operation)
	if !ok {
		return nil, false
	}
	indices := append([]int(nil), inventory.itemByKey[key]...)
	if len(indices) == 0 {
		return nil, false
	}
	return indices, operation.Kind != planner.PackageObserve
}

func (inventory *dashboardInventory) operationItem(operation planner.Operation) int {
	indices, _ := inventory.operationItems(operation)
	if len(indices) > 0 {
		return indices[0]
	}
	return -1
}

func checkpointDashboardItem(checkpoint *state.Checkpoint) tui.PlanItem {
	return tui.PlanItem{
		Kind:   tui.ItemConfig,
		Target: checkpoint.Target,
		Mode:   "Recover checkpoint",
		Note:   fmt.Sprintf("Recover unfinished encryption operation: %s", checkpoint.Operation),
		Labels: tui.ItemLabels{
			Ready:   "Restored",
			Pending: "Pending",
			Running: "Restoring",
			Failed:  "Restore failed",
		},
	}
}
