package contracts

import "fmt"

// ProviderBackgroundActivity is a bounded UI demand lease, not proof of Provider
// readiness. observedAt is diagnostic; Runtime receipt time owns lease expiry.
type ProviderBackgroundActivity struct {
	Visible            bool   `json:"visible"`
	Focused            bool   `json:"focused"`
	RecentlyInteracted bool   `json:"recentlyInteracted"`
	Scope              string `json:"scope"`
	TTLMS              int    `json:"ttlMs"`
	ObservedAt         string `json:"observedAt"`
}
type ProviderHostPowerState struct {
	Suspended    bool   `json:"suspended"`
	Locked       bool   `json:"locked"`
	LowPower     bool   `json:"lowPower"`
	ThermalState string `json:"thermalState"`
}

func ParseProviderBackgroundActivity(data []byte) (*ProviderBackgroundActivity, error) {
	object := readSchemaObject(data)
	value := &ProviderBackgroundActivity{Visible: object.boolean("visible"), Focused: object.boolean("focused"), RecentlyInteracted: object.boolean("recentlyInteracted"), Scope: object.oneOf("scope", "provider-status"), TTLMS: int(object.number("ttlMs", 1000, 120000, true)), ObservedAt: object.dateTime("observedAt")}
	return value, object.err
}
func ParseProviderHostPowerState(data []byte) (*ProviderHostPowerState, error) {
	object := readSchemaObject(data)
	value := &ProviderHostPowerState{Suspended: object.boolean("suspended"), Locked: object.boolean("locked"), LowPower: object.boolean("lowPower"), ThermalState: object.oneOf("thermalState", "unknown", "nominal", "fair", "serious", "critical")}
	return value, object.err
}

// ParseProviderBackgroundRequest validates the original Runtime envelopes. Host
// power reports must originate from the native host, not an untrusted web view.
func ParseProviderBackgroundRequest(method string, data []byte) (any, error) {
	switch method {
	case "provider.backgroundActivity.report":
		return ParseProviderBackgroundActivity(data)
	case "provider.hostPower.update":
		return ParseProviderHostPowerState(data)
	default:
		return nil, fmt.Errorf("unsupported Provider background method: %s", method)
	}
}
