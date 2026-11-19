package app

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
)

// PrepareWorkspaceForWindowOpen ports the original reconstructable Browser
// placeholder upgrade. It preserves pointer identity when nothing changes so the
// controller persists only real upgrades; it does not launch resources itself.
func PrepareWorkspaceForWindowOpen(session *c.WorkspaceSession, updatedAt string) *c.WorkspaceSession {
	var result *c.WorkspaceSession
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
		result.Tabs[index] = &c.BrowserTab{WorkspaceTabBase: identity, WorkspaceID: session.WorkspaceID, URL: "about:blank", ProfileID: "default", Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system"}
	}
	if result == nil {
		return session
	}
	return result
}
