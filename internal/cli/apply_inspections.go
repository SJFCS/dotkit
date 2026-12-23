package cli

import (
	"sync"

	"dotkit/internal/packages"
)

type packageInspection struct {
	installed packages.InstalledState
}

type configInspection struct {
	satisfied bool
}

type applyInspections struct {
	mu            sync.RWMutex
	packages      map[string]packageInspection
	configs       map[string]configInspection
	cryptoPending map[string]bool
}

func newApplyInspections() *applyInspections {
	return &applyInspections{
		packages:      make(map[string]packageInspection),
		configs:       make(map[string]configInspection),
		cryptoPending: make(map[string]bool),
	}
}

func (i *applyInspections) recordPackage(
	key string,
	installed packages.InstalledState,
	err error,
) {
	if i == nil || err != nil {
		return
	}
	i.mu.Lock()
	if i.packages == nil {
		i.packages = make(map[string]packageInspection)
	}
	i.packages[key] = packageInspection{installed: installed}
	i.mu.Unlock()
}

func (i *applyInspections) recordConfig(
	ruleID string,
	satisfied bool,
	err error,
) {
	if i == nil || err != nil {
		return
	}
	i.mu.Lock()
	if i.configs == nil {
		i.configs = make(map[string]configInspection)
	}
	i.configs[ruleID] = configInspection{satisfied: satisfied}
	i.mu.Unlock()
}

func (i *applyInspections) markConfigNeedsCrypto(ruleID string) {
	if i == nil {
		return
	}
	i.mu.Lock()
	if i.cryptoPending == nil {
		i.cryptoPending = make(map[string]bool)
	}
	i.cryptoPending[ruleID] = true
	i.mu.Unlock()
}

func (i *applyInspections) cryptoPendingRules() []string {
	if i == nil {
		return nil
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	rules := make([]string, 0, len(i.cryptoPending))
	for rule := range i.cryptoPending {
		rules = append(rules, rule)
	}
	return rules
}

func (i *applyInspections) packageState(
	key string,
) (packages.InstalledState, bool) {
	if i == nil {
		return packages.Unknown, false
	}
	i.mu.RLock()
	inspection, ok := i.packages[key]
	i.mu.RUnlock()
	if !ok {
		return packages.Unknown, false
	}
	return inspection.installed, true
}

func (i *applyInspections) configSatisfied(ruleID string) (bool, bool) {
	if i == nil {
		return false, false
	}
	i.mu.RLock()
	inspection, ok := i.configs[ruleID]
	i.mu.RUnlock()
	if !ok {
		return false, false
	}
	return inspection.satisfied, true
}
