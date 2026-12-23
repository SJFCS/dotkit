package tui

import (
	"context"
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDashboardGroupsStartCollapsedAndKeepOperationOrder(t *testing.T) {
	tasks := []Task{
		{ID: "z1", App: "zebra", Group: "配置部署", Description: "部署 z1", Kind: "deploy"},
		{ID: "z2", App: "zebra", Group: "配置部署", Description: "部署 z2", Kind: "deploy"},
		{ID: "z3", App: "zebra", Group: "软件包安装", Description: "安装 z3", Kind: "package_install"},
		{ID: "a1", App: "alpha", Group: "Hook · post_deploy", Description: "执行 a1", Kind: "hook"},
	}
	model := newDashboardModel(DashboardOptions{}, tasks, nil)

	rows := model.buildRows()
	if got, want := rowLabels(rows, tasks), []string{"app:zebra", "app:alpha"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("collapsed rows = %v, want %v", got, want)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	rows = model.buildRows()
	if got, want := rowLabels(rows, tasks), []string{"app:zebra", "section:配置部署", "section:软件包安装", "app:alpha"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded app rows = %v, want %v", got, want)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	rows = model.buildRows()
	if got, want := rowLabels(rows, tasks), []string{
		"app:zebra",
		"section:配置部署",
		"task:z1",
		"task:z2",
		"section:软件包安装",
		"app:alpha",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded section rows = %v, want %v", got, want)
	}

	model.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	model.handleKey(tea.KeyMsg{Type: tea.KeyLeft})
	if got, want := model.cursor, 1; got != want {
		t.Fatalf("collapsing from task moved cursor to %d, want section row %d", got, want)
	}
	if model.expandedSections[0] {
		t.Fatal("section remained expanded after collapsing")
	}
}

func TestDashboardSpaceExpandsWithoutStartingReview(t *testing.T) {
	started := false
	model := newDashboardModel(DashboardOptions{}, []Task{
		{ID: "one", App: "app", Group: "配置部署", Description: "部署", Kind: "deploy"},
	}, func(ctx context.Context, api DashboardExecAPI) error {
		started = true
		return nil
	})

	model.handleKey(tea.KeyMsg{Type: tea.KeySpace})

	if model.phase != dashboardReview {
		t.Fatalf("phase = %v, want review", model.phase)
	}
	if started {
		t.Fatal("space started execution")
	}
}

func TestDashboardRunningTaskExpandsAndReceivesFocus(t *testing.T) {
	model := newDashboardModel(DashboardOptions{}, []Task{
		{ID: "one", App: "first", Group: "配置部署", Description: "部署一", Kind: "deploy"},
		{ID: "two", App: "second", Group: "配置部署", Description: "部署二", Kind: "deploy"},
	}, nil)

	model.Update(taskStateMsg{task: 1, state: TaskRunning})

	if got := model.selectedTask(); got != 1 {
		t.Fatalf("selected task = %d, want 1", got)
	}
	rows := model.buildRows()
	if len(rows) != 4 || rows[3].kind != rowTask || rows[3].taskIndex != 1 {
		t.Fatalf("running task is not visible in tree: %+v", rows)
	}
}

func rowLabels(rows []dashboardRow, tasks []Task) []string {
	result := make([]string, 0, len(rows))
	for _, row := range rows {
		switch row.kind {
		case rowApp:
			result = append(result, "app:"+row.app)
		case rowSection:
			result = append(result, "section:"+row.section)
		case rowTask:
			result = append(result, "task:"+tasks[row.taskIndex].ID)
		}
	}
	return result
}
