package contracts

import "encoding/json"

// ParseProviderListRequest preserves the original empty-object request schema:
// unknown object keys are stripped, but null and non-objects are invalid.
func ParseProviderListRequest(data []byte) (struct{}, error) {
	o := readSchemaObject(data)
	return struct{}{}, o.err
}

func ParseProviderSettingsList(data []byte) ([]ProviderSettingsEntry, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"providers": data}}
	entries := []ProviderSettingsEntry{}
	for i, raw := range o.array("providers", 0, -1) {
		entry, err := ParseProviderSettingsEntry(raw)
		o.acceptIndex("providers", i, err)
		if err == nil {
			entries = append(entries, *entry)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return entries, nil
}
