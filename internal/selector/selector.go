package selector

import (
	"fmt"
	"path"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"dotkit/internal/config"
)

func MatchHost(host *config.Host, facts map[string]string) (bool, error) {
	for field, raw := range host.When {
		patterns := stringsFromAny(raw)
		if len(patterns) == 0 {
			continue
		}
		value := facts[field]
		if !matchPatternSet(patterns, value) {
			return false, nil
		}
	}
	return true, nil
}

func Select(all []*config.Application, host *config.Host) ([]*config.Application, error) {
	byName := make(map[string]*config.Application, len(all))
	position := make(map[string]int, len(all))
	for i, app := range all {
		byName[app.Name] = app
		position[app.Name] = i
	}
	selected := map[string]bool{}
	excluded := map[string]bool{}
	for _, name := range host.Applications.Exclude {
		excluded[name] = true
	}
	for key, raw := range host.Applications.Selector {
		patterns := stringsFromAny(raw)
		for _, app := range all {
			values := metadataStrings(app.Metadata, key)
			if metadataMatches(patterns, values) {
				selected[app.Name] = true
			}
		}
	}
	for _, name := range host.Applications.Include {
		if _, ok := byName[name]; !ok {
			return nil, fmt.Errorf("included application %q is not defined", name)
		}
		selected[name] = true
	}
	for name := range excluded {
		delete(selected, name)
	}

	queue := make([]string, 0, len(selected))
	for name := range selected {
		queue = append(queue, name)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		app, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("selected application %q is not defined", name)
		}
		for _, dependency := range app.Depends {
			if excluded[dependency] {
				return nil, fmt.Errorf("application %q depends on explicitly excluded application %q", app.Name, dependency)
			}
			dependencyApp, ok := byName[dependency]
			if !ok {
				return nil, fmt.Errorf("application %q depends on undefined application %q", app.Name, dependency)
			}
			if !selected[dependency] {
				selected[dependency] = true
				queue = append(queue, dependencyApp.Name)
			}
		}
	}
	result := make([]*config.Application, 0, len(selected))
	for name := range selected {
		result = append(result, byName[name])
	}
	sort.SliceStable(result, func(i, j int) bool {
		return position[result[i].Name] < position[result[j].Name]
	})
	return result, nil
}

func MatchPlatforms(cfg *config.Config, platform string) []string {
	return append([]string(nil), cfg.PackageManagers.Platforms[platform]...)
}

func CurrentPlatform() string {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return runtime.GOOS
	default:
		return runtime.GOOS
	}
}

func stringsFromAny(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	case []string:
		return append([]string(nil), typed...)
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			result = append(result, fmt.Sprint(item))
		}
		return result
	default:
		rv := reflect.ValueOf(value)
		if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
			result := make([]string, 0, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				result = append(result, fmt.Sprint(rv.Index(i).Interface()))
			}
			return result
		}
		return []string{scalarString(value)}
	}
}

func scalarString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

func metadataStrings(metadata map[string]any, key string) []string {
	if metadata == nil {
		return nil
	}
	parts := strings.Split(key, ".")
	var current any = metadata
	for _, part := range parts {
		asMap, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		next, exists := asMap[part]
		if !exists {
			return nil
		}
		current = next
	}
	return stringsFromAny(current)
}

func metadataMatches(patterns, values []string) bool {
	for _, value := range values {
		if matchPatternSet(patterns, value) {
			return true
		}
	}
	return false
}

func matchPatternSet(patterns []string, value string) bool {
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "!") && matchGlob(strings.TrimPrefix(pattern, "!"), value) {
			return false
		}
	}
	positive := 0
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "!") {
			continue
		}
		positive++
		if matchGlob(pattern, value) {
			return true
		}
	}
	return positive == 0
}

func matchGlob(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	matched, err := path.Match(pattern, value)
	if err == nil && matched {
		return true
	}
	return pattern == value
}
