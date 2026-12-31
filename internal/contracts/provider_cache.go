package contracts

type ProviderSnapshotCache struct {
	InstanceID        string           `json:"instanceId"`
	Kind              string           `json:"kind"`
	ConfigFingerprint string           `json:"configFingerprint"`
	Snapshot          ProviderSnapshot `json:"snapshot"`
	CheckedAt         string           `json:"checkedAt"`
}

func ParseProviderSnapshotCache(data []byte) (*ProviderSnapshotCache, error) {
	o := readSchemaObject(data)
	value := &ProviderSnapshotCache{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", ProviderKinds...), ConfigFingerprint: o.text("configFingerprint", 1, -1), CheckedAt: o.dateTime("checkedAt")}
	snapshot, err := ParseProviderSnapshot(o.fields["snapshot"])
	o.accept("snapshot", err)
	value.Snapshot = *snapshot
	return value, o.err
}
