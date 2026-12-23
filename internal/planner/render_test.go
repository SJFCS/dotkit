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
	if !strings.Contains(got, "No operations to run") {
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
				Description: "Run pre_install hook: echo 1",
				App:         "ghostty",
				HookPhase:   "pre_install",
			},
			{
				ID:          "package_install-1",
				Kind:        PackageInstall,
				Description: "Install brew:ghostty",
				App:         "ghostty",
			},
			{
				ID:          "deploy-1",
				Kind:        Deploy,
				Description: "Deploy .configs/ghostty/config -> ~/.config/ghostty/config (symlink)",
				App:         "ghostty",
			},
			{
				ID:          "deploy-2",
				Kind:        Deploy,
				Description: "Deploy .configs/ghostty/themes -> ~/.config/ghostty/themes (symlink)",
				App:         "ghostty",
			},
			{
				ID:          "hook-2",
				Kind:        Hook,
				Description: "Run post_deploy hook: echo 2",
				App:         "ghostty",
				HookPhase:   "post_deploy",
			},
			{
				ID:          "deploy-3",
				Kind:        Deploy,
				Description: "Deploy .configs/kitty -> ~/.config/kitty (symlink)",
				App:         "kitty",
			},
		},
	}

	var output bytes.Buffer
	plan.Print(&output)

	want := strings.Join([]string{
		"dotkit plan · macbook · 6 operations",
		"├── ghostty",
		"│   ├── Hook · pre_install (1)",
		"│   │   └── [hook-1] Run pre_install hook: echo 1",
		"│   ├── Package install (1)",
		"│   │   └── [package_install-1] Install brew:ghostty",
		"│   ├── Config deploy (2)",
		"│   │   ├── [deploy-1] Deploy .configs/ghostty/config -> ~/.config/ghostty/config (symlink)",
		"│   │   └── [deploy-2] Deploy .configs/ghostty/themes -> ~/.config/ghostty/themes (symlink)",
		"│   └── Hook · post_deploy (1)",
		"│       └── [hook-2] Run post_deploy hook: echo 2",
		"└── kitty",
		"    └── Config deploy (1)",
		"        └── [deploy-3] Deploy .configs/kitty -> ~/.config/kitty (symlink)",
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
				Description: "Uninstall package brew:fd installed by dotkit and no longer referenced",
			},
		},
	}

	var output bytes.Buffer
	plan.Print(&output)

	got := output.String()
	if !strings.Contains(got, "1 operation\n") {
		t.Fatalf("single-operation header is not singular: %q", got)
	}
	if !strings.Contains(got, "└── Host") {
		t.Fatalf("host-level app group missing: %q", got)
	}
	if !strings.Contains(got, "    └── Package uninstall (1)") {
		t.Fatalf("host-level package group missing: %q", got)
	}
}
