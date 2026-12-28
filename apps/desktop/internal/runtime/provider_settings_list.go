package runtime

import (
	"cmp"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func isDefaultProviderInstance(id string) bool {
	return id == "codex" || id == "claude" || id == "opencode" || id == "pi" || id == "antigravity" || id == "grok"
}

func providerKindOrder(kind string) int {
	switch kind {
	case "codex":
		return 0
	case "claude":
		return 1
	case "opencode":
		return 2
	case "pi":
		return 3
	case "antigravity":
		return 4
	case "grok":
		return 5
	default:
		return 99
	}
}

// OrderedProviderConfigs returns a stable copy in registry order. Locale is the
// Runtime's collation locale, not the UI language preference. A fresh collator
// per call avoids sharing its mutable comparison buffers across goroutines.
func OrderedProviderConfigs(configs []c.ProviderInstanceConfig, locale string) ([]c.ProviderInstanceConfig, error) {
	ordered := slices.Clone(configs)
	compare, closeCollation, err := newProviderCollation(locale)
	if err != nil {
		return nil, err
	}
	defer closeCollation()
	slices.SortStableFunc(ordered, func(left, right c.ProviderInstanceConfig) int {
		ld, rd := isDefaultProviderInstance(left.InstanceID), isDefaultProviderInstance(right.InstanceID)
		if ld != rd {
			if ld {
				return -1
			}
			return 1
		}
		if order := cmp.Compare(providerKindOrder(left.Kind), providerKindOrder(right.Kind)); order != 0 {
			return order
		}
		return compare(left.DisplayName, right.DisplayName)
	})
	return ordered, nil
}

// ProviderSettingsList projects one consistently captured registry state. The
// caller owns config loading and snapshot capture; callbacks retain adapter and
// maintenance ownership and must not replace absent state with invented data.
func ProviderSettingsList(configs []c.ProviderInstanceConfig, state ProviderSelectionView, locale string, checking func(c.ProviderInstanceConfig) (*c.ProviderSnapshot, error), maintenance func(c.ProviderInstanceConfig, *string) (c.ProviderMaintenanceInfo, error)) ([]c.ProviderSettingsEntry, error) {
	entries := make([]c.ProviderSettingsEntry, 0, len(configs))
	ordered, err := OrderedProviderConfigs(configs, locale)
	if err != nil {
		return nil, err
	}
	for _, config := range ordered {
		current := ProviderSelectionEntry{InstanceID: config.InstanceID, Enabled: config.Enabled}
		if captured := state.find(config.InstanceID); captured != nil {
			current = *captured
		}
		entry, err := ProviderSettingsEntryProjection(config, current, checking, maintenance)
		if err != nil {
			return nil, err
		}
		entries = append(entries, *entry)
	}
	return entries, nil
}
