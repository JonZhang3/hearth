package contracts

import "encoding/json"

type WorkspaceUpdateInput struct {
	WorkspaceID string `json:"workspaceId"`
	DisplayName string `json:"displayName"`
}

func ParseWorkspaceUpdateInput(data []byte) (WorkspaceUpdateInput, error) {
	o := readSchemaObject(data)
	value := WorkspaceUpdateInput{WorkspaceID: o.text("workspaceId", 1, -1)}
	name := trimSchemaURL(o.text("displayName", 0, -1))
	raw, _ := json.Marshal(name)
	check := &schemaObject{fields: map[string]json.RawMessage{"name": raw}}
	value.DisplayName = check.text("name", 1, 160)
	o.accept("displayName", check.err)
	return value, o.err
}
