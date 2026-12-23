package selector

import (
	"strings"
	"testing"

	"dotkit/internal/config"
)

func TestSelectUnionsMetadataKeysAndDependencies(t *testing.T) {
	apps := []*config.Application{
		{Name: "a", Metadata: map[string]any{"groups": []any{"common"}}, Depends: []string{"d"}},
		{Name: "b", Metadata: map[string]any{"groups": []any{"common"}}},
		{Name: "c", Metadata: map[string]any{"tags": []any{"dev"}}},
		{Name: "d"},
		{Name: "e"},
	}
	host := &config.Host{
		Applications: config.AppSelection{
			Selector: map[string]any{
				"groups": []any{"common"},
				"tags":   []any{"dev"},
			},
			Include: []string{"e"},
			Exclude: []string{"b"},
		},
	}
	selected, err := Select(apps, host)
	if err != nil {
		t.Fatal(err)
	}
	got := applicationNames(selected)
	if got != "a,c,d,e" {
		t.Fatalf("selected = %s, want a,c,d,e", got)
	}
}

func TestSelectRejectsExplicitlyExcludedDependency(t *testing.T) {
	apps := []*config.Application{
		{Name: "a", Metadata: map[string]any{"groups": []any{"common"}}, Depends: []string{"d"}},
		{Name: "d"},
	}
	host := &config.Host{
		Applications: config.AppSelection{
			Selector: map[string]any{"groups": []any{"common"}},
			Exclude:  []string{"d"},
		},
	}
	_, err := Select(apps, host)
	if err == nil || !strings.Contains(err.Error(), "explicitly excluded") {
		t.Fatalf("Select error = %v, want explicitly excluded dependency", err)
	}
}

func TestMatchHostNegationWinsOverPositivePatterns(t *testing.T) {
	host := &config.Host{
		When: map[string]any{
			"os": []any{"linux", "!lin*"},
		},
	}
	matched, err := MatchHost(host, map[string]string{"os": "linux"})
	if err != nil {
		t.Fatal(err)
	}
	if matched {
		t.Fatal("MatchHost matched even though a negative pattern also matched")
	}
}

func TestMatchHostAllowsNegationOnlyField(t *testing.T) {
	host := &config.Host{
		When: map[string]any{
			"hostname": []any{"!macbook-*", "!workstation-*"},
		},
	}
	matched, err := MatchHost(host, map[string]string{"hostname": "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if !matched {
		t.Fatal("negation-only field should match a value that hits no negative pattern")
	}
	matched, err = MatchHost(host, map[string]string{"hostname": "macbook-pro"})
	if err != nil {
		t.Fatal(err)
	}
	if matched {
		t.Fatal("negation-only field matched a forbidden hostname")
	}
}

func applicationNames(apps []*config.Application) string {
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return strings.Join(names, ",")
}
