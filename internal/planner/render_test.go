package planner

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlanPrintEmpty(t *testing.T) {
	var output bytes.Buffer
	(&Plan{}).Print(&output)

	got := output.String()
	if !strings.Contains(got, "没有需要执行的操作") {
		t.Fatalf("empty plan output = %q", got)
	}
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("non-terminal output contains ANSI escapes: %q", got)
	}
}

func TestPlanPrintGroupsOperationsAsTree(t *testing.T) {
	plan := &Plan{
		Hosts: []string{"macbook"},
		Operations: []Operation{
			{
				ID:          "hook-1",
				Kind:        Hook,
				Description: "执行 pre_install Hook：echo 1",
				App:         "ghostty",
				HookPhase:   "pre_install",
			},
			{
				ID:          "package_install-1",
				Kind:        PackageInstall,
				Description: "安装 brew:ghostty",
				App:         "ghostty",
			},
			{
				ID:          "deploy-1",
				Kind:        Deploy,
				Description: "部署 .configs/ghostty/config -> ~/.config/ghostty/config (symlink)",
				App:         "ghostty",
			},
			{
				ID:          "deploy-2",
				Kind:        Deploy,
				Description: "部署 .configs/ghostty/themes -> ~/.config/ghostty/themes (symlink)",
				App:         "ghostty",
			},
			{
				ID:          "hook-2",
				Kind:        Hook,
				Description: "执行 post_deploy Hook：echo 2",
				App:         "ghostty",
				HookPhase:   "post_deploy",
			},
			{
				ID:          "deploy-3",
				Kind:        Deploy,
				Description: "部署 .configs/kitty -> ~/.config/kitty (symlink)",
				App:         "kitty",
			},
		},
	}

	var output bytes.Buffer
	plan.Print(&output)

	want := strings.Join([]string{
		"dotkit 执行计划 · macbook · 6 项操作",
		"├── ghostty",
		"│   ├── Hook · pre_install (1)",
		"│   │   └── [hook-1] 执行 pre_install Hook：echo 1",
		"│   ├── 软件包安装 (1)",
		"│   │   └── [package_install-1] 安装 brew:ghostty",
		"│   ├── 配置部署 (2)",
		"│   │   ├── [deploy-1] 部署 .configs/ghostty/config -> ~/.config/ghostty/config (symlink)",
		"│   │   └── [deploy-2] 部署 .configs/ghostty/themes -> ~/.config/ghostty/themes (symlink)",
		"│   └── Hook · post_deploy (1)",
		"│       └── [hook-2] 执行 post_deploy Hook：echo 2",
		"└── kitty",
		"    └── 配置部署 (1)",
		"        └── [deploy-3] 部署 .configs/kitty -> ~/.config/kitty (symlink)",
		"",
	}, "\n")

	if got := output.String(); got != want {
		t.Fatalf("plan output mismatch\n--- got ---\n%s--- want ---\n%s", got, want)
	}
}

func TestPlanPrintGroupsHostLevelOperations(t *testing.T) {
	plan := &Plan{
		Operations: []Operation{
			{
				ID:          "package_uninstall-1",
				Kind:        PackageUninstall,
				Description: "卸载 dotkit 安装且不再引用的包 brew:fd",
			},
		},
	}

	var output bytes.Buffer
	plan.Print(&output)

	got := output.String()
	if !strings.Contains(got, "└── 主机级") {
		t.Fatalf("host-level app group missing: %q", got)
	}
	if !strings.Contains(got, "    └── 软件包卸载 (1)") {
		t.Fatalf("host-level package group missing: %q", got)
	}
}
