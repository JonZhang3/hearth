package contracts

type ProviderMaintenancePrepareInput struct {
	InstanceID string `json:"instanceId"`
	Action     string `json:"action"`
	MethodID   string `json:"methodId"`
}
type ProviderMaintenancePreview struct {
	ResolutionID   string `json:"resolutionId"`
	InstanceID     string `json:"instanceId"`
	Action         string `json:"action"`
	MethodLabel    string `json:"methodLabel"`
	CommandPreview string `json:"commandPreview"`
	ExpiresAt      string `json:"expiresAt"`
}
type ProviderMaintenanceResult struct {
	InstanceID string `json:"instanceId"`
	Action     string `json:"action"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

func ParseProviderMaintenancePrepareInput(data []byte) (*ProviderMaintenancePrepareInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "instanceId" && key != "action" && key != "methodId" {
			o.fail(key, "unknown maintenance input property")
		}
	}
	value := &ProviderMaintenancePrepareInput{InstanceID: o.text("instanceId", 1, -1), Action: o.oneOf("action", "install", "update"), MethodID: o.text("methodId", 1, -1)}
	return value, o.err
}
func ParseProviderMaintenancePreview(data []byte) (*ProviderMaintenancePreview, error) {
	o := readSchemaObject(data)
	value := &ProviderMaintenancePreview{ResolutionID: o.uuid("resolutionId"), InstanceID: o.text("instanceId", 1, -1), Action: o.oneOf("action", "install", "update"), MethodLabel: o.text("methodLabel", 1, -1), CommandPreview: o.text("commandPreview", 1, -1), ExpiresAt: o.dateTime("expiresAt")}
	return value, o.err
}
func ParseProviderMaintenanceResult(data []byte) (*ProviderMaintenanceResult, error) {
	o := readSchemaObject(data)
	value := &ProviderMaintenanceResult{InstanceID: o.text("instanceId", 1, -1), Action: o.oneOf("action", "install", "update"), Stdout: o.text("stdout", 0, -1), Stderr: o.text("stderr", 0, -1)}
	return value, o.err
}
