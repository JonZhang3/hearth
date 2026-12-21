package contracts

type ProviderMaintenanceMethod struct {
	ID                string   `json:"id"`
	Label             string   `json:"label"`
	PackageManager    string   `json:"packageManager"`
	Actions           []string `json:"actions"`
	Direct            bool     `json:"direct"`
	CommandPreview    *string  `json:"commandPreview,omitempty"`
	UnavailableReason *string  `json:"unavailableReason,omitempty"`
}
type ProviderMaintenanceInfo struct {
	Methods         []ProviderMaintenanceMethod `json:"methods"`
	LatestVersion   *string                     `json:"latestVersion"`
	UpdateAvailable bool                        `json:"updateAvailable"`
	Checking        bool                        `json:"checking"`
}
type ProviderSettingsEntry struct {
	Config             ProviderSettingsConfig  `json:"config"`
	Snapshot           *ProviderSnapshot       `json:"snapshot"`
	TerminalLaunchable bool                    `json:"terminalLaunchable"`
	IsDefault          bool                    `json:"isDefault"`
	Maintenance        ProviderMaintenanceInfo `json:"maintenance"`
	// TerminalAdditions are what Hearth adds to a Terminal launch besides
	// the arguments the user sets, in launch order.
	TerminalAdditions []TerminalLaunchAddition `json:"terminalAdditions,omitempty"`
}

// TerminalLaunchAddition is one piece Hearth adds to a Terminal launch. Text
// shows it with "…" for values that change with each launch or hold secrets.
// Placement is "env" for a variable, "prefix" for arguments before the
// user's, or "arg" for ones after them. Optional pieces are added only while
// there is something to add, such as MCP servers assigned to the Provider.
type TerminalLaunchAddition struct {
	Purpose   string `json:"purpose"`
	Placement string `json:"placement"`
	Text      string `json:"text"`
	Optional  bool   `json:"optional,omitempty"`
}

// TerminalLaunchPurposes are the purposes a TerminalLaunchAddition has.
var TerminalLaunchPurposes = []string{"status", "browser", "mcp", "skills", "standalone", "session", "config"}

func ParseProviderMaintenanceInfo(data []byte) (*ProviderMaintenanceInfo, error) {
	o := readSchemaObject(data)
	value := &ProviderMaintenanceInfo{Methods: []ProviderMaintenanceMethod{}, LatestVersion: o.nullableText("latestVersion", 0, -1), UpdateAvailable: o.boolean("updateAvailable"), Checking: o.boolean("checking")}
	for index, raw := range o.array("methods", 0, -1) {
		child := readSchemaObject(raw)
		method := ProviderMaintenanceMethod{ID: child.text("id", 1, -1), Label: child.text("label", 1, -1), PackageManager: child.oneOf("packageManager", "npm", "bun", "pnpm", "vite-plus", "yarn", "homebrew", "winget", "apt", "dnf", "apk", "scoop", "chocolatey", "standalone", "native", "documentation"), Actions: child.stringArray("actions", -1, 0, -1, "install", "update"), Direct: child.boolean("direct"), CommandPreview: child.optionalText("commandPreview", 1, -1), UnavailableReason: child.optionalText("unavailableReason", 1, -1)}
		if len(method.Actions) == 0 {
			child.fail("actions", "expected at least one action")
		}
		o.acceptIndex("methods", index, child.err)
		value.Methods = append(value.Methods, method)
	}
	return value, o.err
}
func ParseProviderSettingsEntry(data []byte) (*ProviderSettingsEntry, error) {
	o := readSchemaObject(data)
	value := &ProviderSettingsEntry{TerminalLaunchable: o.boolean("terminalLaunchable"), IsDefault: o.boolean("isDefault")}
	config, err := ParseProviderSettingsConfig(o.fields["config"])
	o.accept("config", err)
	if config != nil {
		value.Config = *config
	}
	if !o.isNull("snapshot") {
		snapshot, err := ParseProviderSnapshot(o.fields["snapshot"])
		o.accept("snapshot", err)
		value.Snapshot = snapshot
	}
	maintenance, err := ParseProviderMaintenanceInfo(o.fields["maintenance"])
	o.accept("maintenance", err)
	value.Maintenance = *maintenance
	// A Runtime from before this field lists none.
	if _, ok := o.fields["terminalAdditions"]; ok {
		for _, raw := range o.array("terminalAdditions", 0, 32) {
			child := readSchemaObject(raw)
			addition := TerminalLaunchAddition{Purpose: child.oneOf("purpose", TerminalLaunchPurposes...), Placement: child.oneOf("placement", "env", "prefix", "arg"), Text: child.text("text", 1, 512)}
			if _, ok := child.fields["optional"]; ok {
				addition.Optional = child.boolean("optional")
			}
			value.TerminalAdditions = append(value.TerminalAdditions, addition)
			o.accept("terminalAdditions", child.err)
		}
	}
	return value, o.err
}
