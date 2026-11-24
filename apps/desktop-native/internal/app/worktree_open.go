package app

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
)

// PrepareWorktreeForWindowOpen ports the original reconstructable Browser
// placeholder upgrade. It preserves pointer identity when nothing changes so the
// controller persists only real upgrades; it does not launch resources itself.
func PrepareWorktreeForWindowOpen(session *c.WorktreeSession, updatedAt string) *c.WorktreeSession {
	var result *c.WorktreeSession
	for index, tab := range session.Tabs {
		identity := tab.TabIdentity()
		if identity.Kind != "browser" || identity.Status != "placeholder" {
			continue
		}
		if result == nil {
			copy := *session
			copy.Tabs = slices.Clone(session.Tabs)
			copy.UpdatedAt = updatedAt
			result = &copy
		}
		identity.Status = "ready"
		result.Tabs[index] = &c.BrowserTab{WorktreeTabBase: identity, WorktreeID: session.WorktreeID, URL: "about:blank", ProfileID: "default", Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system"}
	}
	if result == nil {
		return session
	}
	return result
}
