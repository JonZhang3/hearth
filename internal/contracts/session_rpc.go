package contracts

import "encoding/json"

func ParseWorkspaceSessionGetInput(data []byte) (string, error) {
	o := readSchemaObject(data)
	id := o.text("workspaceId", 1, -1)
	return id, o.err
}
func ParseWorkspaceSessionUpdateInput(data []byte) (*WorkspaceSession, error) {
	o := readSchemaObject(data)
	session, err := ParseWorkspaceSession(o.fields["session"])
	o.accept("session", err)
	if o.err != nil {
		return nil, o.err
	}
	return session, nil
}
func ParseApplicationSessionUpdateInput(data []byte) (*ApplicationSession, error) {
	o := readSchemaObject(data)
	session, err := ParseApplicationSession(o.fields["session"])
	o.accept("session", err)
	if o.err != nil {
		return nil, o.err
	}
	return session, nil
}
func ParseEmptySessionInput(data []byte) error { return readSchemaObject(data).err }

// ParseDirtyDraftRefs validates the owner and file identity before close prompts
// use a Runtime result; an invalid response cannot be treated as no dirty drafts.
func ParseDirtyDraftRefs(data []byte) ([]WorkspaceDirtyDraftRef, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"drafts": data}}
	drafts := []WorkspaceDirtyDraftRef{}
	for i, raw := range o.array("drafts", 0, -1) {
		item := readSchemaObject(raw)
		draft := WorkspaceDirtyDraftRef{WorkspaceID: item.text("workspaceId", 1, -1), TabID: item.text("tabId", 1, -1), Owner: item.oneOf("owner", "file", "git-diff"), RelativePath: item.text("relativePath", 1, 4096)}
		if baseline, exists := item.fields["diskBaseline"]; exists {
			value, err := ParseFileDiskBaseline(baseline)
			item.accept("diskBaseline", err)
			draft.DiskBaseline = value
		}
		o.acceptIndex("drafts", i, item.err)
		drafts = append(drafts, draft)
	}
	if o.err != nil {
		return nil, o.err
	}
	return drafts, nil
}
func (s *ApplicationSession) UnmarshalJSON(data []byte) error {
	value, err := ParseApplicationSession(data)
	if err != nil {
		return err
	}
	*s = *value
	return nil
}
