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
