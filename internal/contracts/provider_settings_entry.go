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
}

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
	return value, o.err
}
