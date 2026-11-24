package contracts

// ApplicationSession persists navigation independently of resource ownership.
type ApplicationSession struct {
	SchemaVersion        int     `json:"schemaVersion"`
	CurrentProjectID     *string `json:"currentProjectId"`
	CurrentWorktreeID    *string `json:"currentWorktreeId"`
	CurrentView          string  `json:"currentView"`
	StandaloneChatStatus string  `json:"standaloneChatStatus"`
	UpdatedAt            string  `json:"updatedAt"`
}

// ParseApplicationSession applies the original application navigation schema.
func ParseApplicationSession(data []byte) (*ApplicationSession, error) {
	o := readSchemaObject(data)
	s := &ApplicationSession{SchemaVersion: int(o.number("schemaVersion", 1, 1, true)), CurrentProjectID: o.nullableText("currentProjectId", 1, -1), CurrentWorktreeID: o.nullableText("currentWorktreeId", 1, -1), CurrentView: o.oneOf("currentView", "worktree", "standalone-chat"), StandaloneChatStatus: o.oneOf("standaloneChatStatus", "placeholder"), UpdatedAt: o.dateTime("updatedAt")}
	if o.err != nil {
		return nil, o.err
	}
	return s, nil
}

// WorktreeDirtyDraftRef identifies a recoverable editor without transferring
// the potentially large content or granting write ownership to read-only views.
type WorktreeDirtyDraftRef struct {
	WorktreeID   string            `json:"worktreeId"`
	TabID        string            `json:"tabId"`
	Owner        string            `json:"owner"`
	RelativePath string            `json:"relativePath"`
	DiskBaseline *FileDiskBaseline `json:"diskBaseline,omitempty"`
}

// GitRefChange carries a remote ref rename, or removal when To is nil.
type GitRefChange struct {
	From string  `json:"from"`
	To   *string `json:"to"`
}
