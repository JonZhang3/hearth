package contracts

import "fmt"

import "encoding/json"

func ParseWorktreeSessionGetInput(data []byte) (string, error) {
	id, _, err := ParseWorktreeSessionGetAllInput(data)
	return id, err
}

// ParseWorktreeSessionGetAllInput also reports whether the caller asked for
// every Tab the Worktree's views hold rather than its presented view.
func ParseWorktreeSessionGetAllInput(data []byte) (string, bool, error) {
	o := readSchemaObject(data)
	o.defaultValue("all", `false`)
	id := o.text("worktreeId", 1, -1)
	all := o.boolean("all")
	return id, all, o.err
}
func ParseWorktreeSessionUpdateInput(data []byte) (*WorktreeSession, error) {
	o := readSchemaObject(data)
	session, err := ParseWorktreeSession(o.fields["session"])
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
func ParseDirtyDraftRefs(data []byte) ([]WorktreeDirtyDraftRef, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"drafts": data}}
	drafts := []WorktreeDirtyDraftRef{}
	for i, raw := range o.array("drafts", 0, -1) {
		item := readSchemaObject(raw)
		draft := WorktreeDirtyDraftRef{WorktreeID: item.text("worktreeId", 1, -1), TabID: item.text("tabId", 1, -1), Owner: item.oneOf("owner", "file", "git-diff"), RelativePath: item.text("relativePath", 1, 4096)}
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

// WorktreeSimulatorDeviceInput saves the device a Simulator tab connects to in
// the view that holds the tab, whether or not that view is presented. An empty
// DeviceID forgets the device.
type WorktreeSimulatorDeviceInput struct {
	WorktreeID string `json:"worktreeId"`
	TabID      string `json:"tabId"`
	DeviceID   string `json:"deviceId"`
}

func ParseWorktreeSimulatorDeviceInput(data []byte) (WorktreeSimulatorDeviceInput, error) {
	o := readSchemaObject(data)
	input := WorktreeSimulatorDeviceInput{WorktreeID: o.text("worktreeId", 1, -1), TabID: o.text("tabId", 1, -1), DeviceID: o.text("deviceId", 0, 128)}
	return input, o.err
}

// WorktreeTerminalViewInput opens an agent Terminal session's own view. Tab,
// when set, is a new Terminal the view starts with.
type WorktreeTerminalViewInput struct {
	WorktreeID string       `json:"worktreeId"`
	TabID      string       `json:"tabId"`
	Tab        *TerminalTab `json:"tab,omitempty"`
}

func ParseWorktreeTerminalViewInput(data []byte) (WorktreeTerminalViewInput, error) {
	o := readSchemaObject(data)
	input := WorktreeTerminalViewInput{WorktreeID: o.text("worktreeId", 1, -1), TabID: o.text("tabId", 1, -1)}
	if raw, ok := o.fields["tab"]; ok && string(raw) != "null" {
		tab, err := ParseWorktreeTab(raw)
		terminal, isTerminal := tab.(*TerminalTab)
		if err == nil && (!isTerminal || terminal.ID != input.TabID) {
			err = fmt.Errorf("tab must be the named Terminal")
		}
		o.accept("tab", err)
		input.Tab = terminal
	}
	return input, o.err
}

// WorktreeViewActivateInput presents an existing view, or the Worktree's blank
// new-chat view when ViewID is the Worktree ID.
type WorktreeViewActivateInput struct {
	WorktreeID string `json:"worktreeId"`
	ViewID     string `json:"viewId"`
}

func ParseWorktreeViewActivateInput(data []byte) (WorktreeViewActivateInput, error) {
	o := readSchemaObject(data)
	input := WorktreeViewActivateInput{WorktreeID: o.text("worktreeId", 1, -1), ViewID: o.text("viewId", 1, -1)}
	return input, o.err
}
