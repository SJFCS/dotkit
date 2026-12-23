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
		return nil, fmt.Errorf("no host matches this machine; run dotkit init to write a local machine config")
	}
	if len(matches) > 1 {
		names := make([]string, 0, len(matches))
		for _, host := range matches {
			names = append(names, host.Name)
		}
		return nil, fmt.Errorf("multiple hosts match this machine (%s); run dotkit init to select the local host", strings.Join(names, ", "))
	}
	host := matches[0]
	if err := config.SetGlobalHost(host.Name); err != nil {
		return nil, fmt.Errorf("write global host name: %w", err)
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
			return nil, fmt.Errorf("host %q is declared more than once in the repository", name)
		}
		found = host
	}
	if found == nil {
		return nil, fmt.Errorf("host %q from global config does not exist in this repository; run dotkit init", name)
	}
	return found, nil
}
