package contracts

import (
	"cmp"
	"slices"
)

const (
	ResourceUsageReady       = "ready"
	ResourceUsageStale       = "stale"
	ResourceUsageUnavailable = "unavailable"
	ResourceUsageUnsupported = "unsupported"
)

// ResourceUsage reports percent of one CPU core and bytes of resident memory.
// A nil metric is unknown, including CPU before a second usable sample.
type ResourceUsage struct {
	CPU    *float64 `json:"cpu"`
	Memory *float64 `json:"memory"`
}

// BrowserRendererUsage identifies one renderer/Workspace association observed
// by the desktop's native CEF frame bridge.
type BrowserRendererUsage struct {
	PID         int    `json:"pid"`
	StartedAtUS int64  `json:"startedAtUs"`
	WorkspaceID string `json:"workspaceId"`
}

// CanonicalBrowserRendererUsage returns a sorted, deduplicated copy of the
// current renderer claims so changes in frame order do not change ownership.
func CanonicalBrowserRendererUsage(claims []BrowserRendererUsage) []BrowserRendererUsage {
	claims = slices.Clone(claims)
	slices.SortFunc(claims, func(a, b BrowserRendererUsage) int {
		return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.StartedAtUS, b.StartedAtUS), cmp.Compare(a.WorkspaceID, b.WorkspaceID))
	})
	return slices.Compact(claims)
}

type ResourceUsageRequest struct {
	BrowserRenderers []BrowserRendererUsage `json:"browserRenderers,omitempty"`
}

// ResourceUsageGroup is one live Workspace source or shared application category.
type ResourceUsageGroup struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
	ResourceUsage
}

type WorkspaceResourceSummary struct {
	WorkspaceID   string               `json:"workspaceId"`
	WorkspaceName string               `json:"workspaceName"`
	ProjectID     string               `json:"projectId"`
	ProjectName   string               `json:"projectName"`
	Sources       []ResourceUsageGroup `json:"sources"`
	ResourceUsage
}

// ResourceUsageSnapshot is the local Runtime's read-only resource summary.
// CollectedAt is Unix milliseconds and remains unchanged on failed refreshes.
type ResourceUsageSnapshot struct {
	RuntimeInstanceID string                     `json:"runtimeInstanceId"`
	MemoryMetric      string                     `json:"memoryMetric"`
	Status            string                     `json:"status"`
	CollectedAt       *int64                     `json:"collectedAt"`
	SharedGroups      []ResourceUsageGroup       `json:"sharedGroups"`
	Shared            ResourceUsage              `json:"shared"`
	Workspaces        []WorkspaceResourceSummary `json:"workspaces"`
	Total             ResourceUsage              `json:"total"`
}
