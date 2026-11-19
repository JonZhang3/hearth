package contracts

// PluginPolicy is owned by a desktop connection; it must not overwrite shared
// remote preferences. Revision/owner remain attached to forwarded requests.
type PluginPolicy struct {
	Owner    string   `json:"owner"`
	Revision uint64   `json:"revision"`
	Disabled []string `json:"disabled"`
}

func ParsePluginPolicy(data []byte) (*PluginPolicy, error) {
	o := readSchemaObject(data)
	value := &PluginPolicy{Owner: o.text("owner", 1, 128), Revision: uint64(o.number("revision", 0, 9007199254740991, true)), Disabled: []string{}}
	for i, raw := range o.array("disabled", 0, 1000) {
		child := readSchemaObject([]byte(`{"value":` + string(raw) + `}`))
		value.Disabled = append(value.Disabled, child.text("value", 0, -1))
		o.acceptIndex("disabled", i, child.err)
	}
	return value, o.err
}
