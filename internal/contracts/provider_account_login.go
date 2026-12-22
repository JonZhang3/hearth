package contracts

// ProviderAccountMutationInput addresses the Provider owning a login task.
type ProviderAccountMutationInput struct {
	ProviderInstanceID string `json:"providerInstanceId"`
}
type ProviderAccountLoginInput struct {
	ProviderInstanceID string `json:"providerInstanceId"`
	Value              string `json:"value"`
}
type ProviderAccountLoginProgress struct {
	Text   string `json:"text"`
	Active bool   `json:"active"`
	// Secret is set when what the person answers must not be shown.
	Secret bool `json:"secret"`
}
type ProviderAccountCancelResult struct {
	Cancelled bool `json:"cancelled"`
}
type ProviderAccountLoginResult struct {
	Status string                `json:"status"`
	State  *ProviderAccountState `json:"state,omitempty"`
}

func ParseProviderAccountMutationInput(data []byte) (*ProviderAccountMutationInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" {
			o.fail(key, "unknown field")
		}
	}
	result := &ProviderAccountMutationInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1)}
	return result, o.err
}
func ParseProviderAccountLoginInput(data []byte) (*ProviderAccountLoginInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "value" {
			o.fail(key, "unknown field")
		}
	}
	result := &ProviderAccountLoginInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), Value: o.text("value", 0, 4096)}
	return result, o.err
}
func ParseProviderAccountLoginProgress(data []byte) (*ProviderAccountLoginProgress, error) {
	o := readSchemaObject(data)
	o.defaultValue("secret", "true")
	result := &ProviderAccountLoginProgress{Text: o.text("text", 0, 32768), Active: o.boolean("active"), Secret: o.boolean("secret")}
	return result, o.err
}
func ParseProviderAccountCancelResult(data []byte) (*ProviderAccountCancelResult, error) {
	o := readSchemaObject(data)
	result := &ProviderAccountCancelResult{Cancelled: o.boolean("cancelled")}
	return result, o.err
}
func ParseProviderAccountLoginResult(data []byte) (*ProviderAccountLoginResult, error) {
	o := readSchemaObject(data)
	result := &ProviderAccountLoginResult{Status: o.oneOf("status", "completed", "cancelled", "timed_out")}
	if result.Status == "completed" {
		state, err := ParseProviderAccountState(o.fields["state"])
		if err != nil {
			o.fail("state", err.Error())
		} else {
			result.State = state
		}
	}
	return result, o.err
}
