package contracts

type ProviderModelCatalog struct {
	InstanceID        string          `json:"instanceId"`
	Kind              string          `json:"kind"`
	ConfigFingerprint string          `json:"configFingerprint"`
	Models            []ProviderModel `json:"models"`
	DiscoveredAt      string          `json:"discoveredAt"`
}
type ProviderSnapshotCache struct {
	InstanceID        string           `json:"instanceId"`
	Kind              string           `json:"kind"`
	ConfigFingerprint string           `json:"configFingerprint"`
	Snapshot          ProviderSnapshot `json:"snapshot"`
	CheckedAt         string           `json:"checkedAt"`
}

func ParseProviderModelCatalog(data []byte) (*ProviderModelCatalog, error) {
	o := readSchemaObject(data)
	value := &ProviderModelCatalog{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", "codex", "claude", "opencode", "pi"), ConfigFingerprint: o.text("configFingerprint", 1, -1), Models: []ProviderModel{}, DiscoveredAt: o.dateTime("discoveredAt")}
	for index, raw := range o.array("models", 1, -1) {
		model, err := ParseProviderModel(raw)
		o.acceptIndex("models", index, err)
		value.Models = append(value.Models, *model)
	}
	return value, o.err
}
func ParseProviderSnapshotCache(data []byte) (*ProviderSnapshotCache, error) {
	o := readSchemaObject(data)
	value := &ProviderSnapshotCache{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", "codex", "claude", "opencode", "pi"), ConfigFingerprint: o.text("configFingerprint", 1, -1), CheckedAt: o.dateTime("checkedAt")}
	snapshot, err := ParseProviderSnapshot(o.fields["snapshot"])
	o.accept("snapshot", err)
	value.Snapshot = *snapshot
	return value, o.err
}
