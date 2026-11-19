package contracts

type ProviderAccountSelectionInput struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	AccountID          *string `json:"accountId"`
}

func ParseProviderAccountSelectionInput(data []byte) (*ProviderAccountSelectionInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "accountId" {
			o.fail(key, "unknown field")
		}
	}
	value := &ProviderAccountSelectionInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1)}
	if !o.isNull("accountId") {
		id := o.uuid("accountId")
		value.AccountID = &id
	}
	return value, o.err
}

// ProviderAccountTargetInput requires an explicit managed identity for removal
// and reauthentication; null is reserved for selection of the system default.
type ProviderAccountTargetInput struct {
	ProviderInstanceID string `json:"providerInstanceId"`
	AccountID          string `json:"accountId"`
}

func ParseProviderAccountTargetInput(data []byte) (*ProviderAccountTargetInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "accountId" {
			o.fail(key, "unknown field")
		}
	}
	result := &ProviderAccountTargetInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), AccountID: o.uuid("accountId")}
	return result, o.err
}
