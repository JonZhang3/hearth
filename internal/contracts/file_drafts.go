package contracts

// FileDraftUpdateInput is the native transport form of the source's background
// persistWorkingCopyDrafts action. Metadata and other resources are not writable
// through this action; revision belongs to one live editor owner.
type FileDraftUpdateInput struct {
	WorkspaceID       string            `json:"workspaceId"`
	TabID             string            `json:"tabId"`
	OwnerID           string            `json:"ownerId"`
	Revision          int64             `json:"revision"`
	DirtyDraftContent *string           `json:"dirtyDraftContent,omitempty"`
	DiskBaseline      *FileDiskBaseline `json:"diskBaseline,omitempty"`
}
type FileDraftUpdateResult struct {
	Revision int64 `json:"revision"`
}

func ParseFileDraftUpdateInput(raw []byte) (*FileDraftUpdateInput, error) {
	o := readSchemaObject(raw)
	v := &FileDraftUpdateInput{WorkspaceID: o.text("workspaceId", 1, -1), TabID: o.text("tabId", 1, -1), OwnerID: o.text("ownerId", 1, -1), Revision: int64(o.number("revision", 1, 9007199254740991, true)), DirtyDraftContent: o.optionalText("dirtyDraftContent", 0, -1)}
	if raw, ok := o.fields["diskBaseline"]; ok {
		var err error
		v.DiskBaseline, err = ParseFileDiskBaseline(raw)
		o.accept("diskBaseline", err)
	}
	return v, o.err
}
