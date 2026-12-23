package cli

import (
	"fmt"
	"strings"

	"dotkit/internal/config"
	"dotkit/internal/selector"
)

func (a *App) resolveLocalHost(cfg *config.Config, preferred string) (*config.Host, error) {
	hosts, err := config.LoadHosts(cfg)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(preferred) != "" {
		return findLocalHost(hosts, preferred)
	}
	global, err := config.LoadGlobal()
	if err != nil {
		return nil, err
	}
	if global.Host != "" {
		return findLocalHost(hosts, global.Host)
	}
	var matches []*config.Host
	for _, host := range hosts {
		matched, err := selector.MatchHost(host, a.hostFacts())
		if err != nil {
			return nil, err
		}
		if matched {
			matches = append(matches, host)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("没有与当前机器匹配的 host；请运行 dotkit init 写入本机机器配置")
	}
	if len(matches) > 1 {
		names := make([]string, 0, len(matches))
		for _, host := range matches {
			names = append(names, host.Name)
		}
		return nil, fmt.Errorf("当前机器匹配多个 host（%s）；请运行 dotkit init 指定本机 host", strings.Join(names, ", "))
	}
	host := matches[0]
	if err := config.SetGlobalHost(host.Name); err != nil {
		return nil, fmt.Errorf("写入全局 host 名称: %w", err)
	}
	return host, nil
}

func findLocalHost(hosts []*config.Host, name string) (*config.Host, error) {
	var found *config.Host
	for _, host := range hosts {
		if host.Name != name {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("host %q 在仓库中声明了多次", name)
		}
		found = host
	}
	if found == nil {
		return nil, fmt.Errorf("全局配置中的 host %q 在当前仓库中不存在；请运行 dotkit init", name)
	}
	return found, nil
}
