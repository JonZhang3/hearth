package contracts

import "encoding/json"

// ProjectUpdateInput edits presentation without transferring repository ownership.
type ProjectUpdateInput struct {
	ProjectID      string                 `json:"projectId"`
	Name           string                 `json:"name"`
	IconPreference *ProjectIconPreference `json:"iconPreference,omitempty"`
}

func ParseProjectUpdateInput(data []byte) (*ProjectUpdateInput, error) {
	o := readSchemaObject(data)
	value := &ProjectUpdateInput{ProjectID: o.text("projectId", 1, -1), Name: trimSchemaURL(o.text("name", 0, -1))}
	rawName, _ := json.Marshal(value.Name)
	check := &schemaObject{fields: map[string]json.RawMessage{"name": rawName}}
	value.Name = check.text("name", 1, 160)
	o.accept("name", check.err)
	if raw, exists := o.fields["iconPreference"]; exists {
		icon, err := parseProjectIcon(raw)
		o.accept("iconPreference", err)
		value.IconPreference = &icon
	}
	return value, o.err
}
