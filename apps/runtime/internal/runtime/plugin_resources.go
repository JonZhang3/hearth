package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Resources advertises only skills enabled for the current desktop owner. File
// execution identities are host-independent; no materialized paths cross RPC.
func (catalog *BundledPluginCatalog) Resources(ctx context.Context, policy *PluginPolicyState) []c.ChatResource {
	resources := []c.ChatResource{}
	for _, entry := range catalog.List(ctx, policy) {
		if !entry.Enabled {
			continue
		}
		for _, component := range entry.Components {
			scope := "builtin"
			resources = append(resources, c.ChatResource{Kind: "skill", Name: component.Invocation, DisplayName: entry.DisplayName, Icon: entry.Icon, Description: entry.Description, Scope: &scope, Execution: "file", Invocation: "hearth-" + entry.Name + ":" + component.Invocation, PluginOwner: &c.PluginOwner{PluginID: entry.ID, ComponentID: component.ID}, QuickAction: component.QuickAction})
		}
	}
	return resources
}
