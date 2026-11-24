package contracts

import "encoding/json"

type WorktreeUpdateInput struct {
	WorktreeID  string `json:"worktreeId"`
	DisplayName string `json:"displayName"`
}

func ParseWorktreeUpdateInput(data []byte) (WorktreeUpdateInput, error) {
	o := readSchemaObject(data)
	value := WorktreeUpdateInput{WorktreeID: o.text("worktreeId", 1, -1)}
	name := trimSchemaURL(o.text("displayName", 0, -1))
	raw, _ := json.Marshal(name)
	check := &schemaObject{fields: map[string]json.RawMessage{"name": raw}}
	value.DisplayName = check.text("name", 1, 160)
	o.accept("displayName", check.err)
	return value, o.err
}
