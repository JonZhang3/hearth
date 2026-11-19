package contracts

// SidebarTarget identifies a local navigation shortcut independently of position.
type SidebarTarget struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (t SidebarTarget) Key() string { return t.Kind + ":" + t.ID }

type SidebarPin struct {
	Target SidebarTarget `json:"target"`
}
type SidebarState struct {
	ProjectOrder    []string            `json:"projectOrder"`
	WorkspaceOrders map[string][]string `json:"workspaceOrders"`
	Pins            []SidebarPin        `json:"pins"`
}
type SidebarPinInput struct {
	Target SidebarTarget `json:"target"`
	Pinned bool          `json:"pinned"`
}
type SidebarMoveInput struct {
	Region string         `json:"region"`
	Target SidebarTarget  `json:"target"`
	Before *SidebarTarget `json:"before"`
}

func parseSidebarTarget(data []byte) (SidebarTarget, error) {
	o := readSchemaObject(data)
	t := SidebarTarget{Kind: o.oneOf("kind", "project", "workspace"), ID: o.text("id", 1, -1)}
	return t, o.err
}

// ParseSidebarPinInput rejects malformed shortcut identities before persistence.
func ParseSidebarPinInput(data []byte) (SidebarPinInput, error) {
	o := readSchemaObject(data)
	target, err := parseSidebarTarget(o.fields["target"])
	o.accept("target", err)
	input := SidebarPinInput{Target: target, Pinned: o.boolean("pinned")}
	return input, o.err
}

// ParseSidebarMoveInput requires an explicit null anchor for append operations.
func ParseSidebarMoveInput(data []byte) (SidebarMoveInput, error) {
	o := readSchemaObject(data)
	target, err := parseSidebarTarget(o.fields["target"])
	o.accept("target", err)
	input := SidebarMoveInput{Target: target, Region: o.oneOf("region", "tree", "pins")}
	if !o.isNull("before") {
		before, err := parseSidebarTarget(o.fields["before"])
		o.accept("before", err)
		input.Before = &before
	}
	return input, o.err
}

// ParseSidebarGetInput applies the original empty-object request schema; extra
// object keys are ignored, while missing, null and non-object inputs are rejected.
func ParseSidebarGetInput(data []byte) error { return readSchemaObject(data).err }

// ParseSidebarState validates Runtime results before they replace accepted UI
// preferences. A malformed response must not silently become an empty Sidebar.
func ParseSidebarState(data []byte) (*SidebarState, error) {
	o := readSchemaObject(data)
	state := &SidebarState{ProjectOrder: o.stringArray("projectOrder", -1, 1, -1), WorkspaceOrders: map[string][]string{}, Pins: []SidebarPin{}}
	orders := o.child("workspaceOrders")
	for key := range orders.fields {
		state.WorkspaceOrders[key] = orders.stringArray(key, -1, 1, -1)
	}
	o.accept("workspaceOrders", orders.err)
	for i, raw := range o.array("pins", 0, -1) {
		pin := readSchemaObject(raw)
		target, err := parseSidebarTarget(pin.fields["target"])
		pin.accept("target", err)
		o.acceptIndex("pins", i, pin.err)
		state.Pins = append(state.Pins, SidebarPin{Target: target})
	}
	if o.err != nil {
		return nil, o.err
	}
	return state, nil
}

// UnmarshalJSON is atomic: failed validation leaves the prior snapshot intact.
func (s *SidebarState) UnmarshalJSON(data []byte) error {
	value, err := ParseSidebarState(data)
	if err != nil {
		return err
	}
	*s = *value
	return nil
}
