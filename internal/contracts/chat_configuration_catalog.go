package contracts

import "encoding/json"

// ChatConfigurationProvider is the non-secret selection view used by the native
// Composer. Installation/maintenance settings retain their separate lifecycle.
type ChatConfigurationProvider struct {
	InstanceID  string            `json:"instanceId"`
	Kind        string            `json:"kind"`
	DisplayName string            `json:"displayName"`
	Enabled     bool              `json:"enabled"`
	Snapshot    *ProviderSnapshot `json:"snapshot"`
}

// ParseChatConfigurationCatalog rejects mixed instance/catalog ownership before
// model choices reach a Composer belonging to a different Provider.
func ParseChatConfigurationCatalog(data []byte) ([]ChatConfigurationProvider, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"providers": data}}
	result := []ChatConfigurationProvider{}
	seen := map[string]bool{}
	for i, raw := range o.array("providers", 0, -1) {
		child := readSchemaObject(raw)
		entry := ChatConfigurationProvider{InstanceID: child.text("instanceId", 1, -1), Kind: child.oneOf("kind", "codex", "claude", "opencode", "pi"), DisplayName: child.text("displayName", 1, -1), Enabled: child.boolean("enabled")}
		if !child.isNull("snapshot") {
			var err error
			entry.Snapshot, err = ParseProviderSnapshot(child.fields["snapshot"])
			child.accept("snapshot", err)
			if entry.Snapshot != nil && (entry.Snapshot.InstanceID != entry.InstanceID || entry.Snapshot.Kind != entry.Kind) {
				child.fail("snapshot", "Provider catalog ownership mismatch")
			}
		}
		if seen[entry.InstanceID] {
			child.fail("instanceId", "duplicate Provider instance")
		}
		seen[entry.InstanceID] = true
		o.acceptIndex("providers", i, child.err)
		result = append(result, entry)
	}
	return result, o.err
}
