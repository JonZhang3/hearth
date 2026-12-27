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

// ProviderAccountProjectInput sets the account new work of a Project starts on:
// nil is the Provider's own sign-in. FollowDefault clears it, so the Project
// uses the instance's default account again.
type ProviderAccountProjectInput struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	ProjectID          string  `json:"projectId"`
	AccountID          *string `json:"accountId"`
	FollowDefault      bool    `json:"followDefault"`
}

func ParseProviderAccountProjectInput(data []byte) (*ProviderAccountProjectInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "projectId" && key != "accountId" && key != "followDefault" {
			o.fail(key, "unknown field")
		}
	}
	value := &ProviderAccountProjectInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), ProjectID: o.text("projectId", 1, -1), FollowDefault: o.boolean("followDefault")}
	if !o.isNull("accountId") {
		id := o.uuid("accountId")
		value.AccountID = &id
		if value.FollowDefault {
			o.fail("accountId", "a Project that follows the default has no account")
		}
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

// ProviderAccountAddInput starts a sign-in. Backend is the model provider a
// Pi account signs in to; APIKey saves a key instead of signing in with an
// account in the browser.
type ProviderAccountAddInput struct {
	ProviderInstanceID string `json:"providerInstanceId"`
	Backend            string `json:"backend,omitempty"`
	APIKey             bool   `json:"apiKey,omitempty"`
}

func ParseProviderAccountAddInput(data []byte) (*ProviderAccountAddInput, error) {
	o := readSchemaObject(data)
	result := &ProviderAccountAddInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1)}
	for key := range o.fields {
		switch key {
		case "providerInstanceId":
		case "backend":
			result.Backend = o.text(key, 1, 64)
			if !providerAccountBackend.MatchString(result.Backend) {
				o.fail(key, "invalid backend name")
			}
		case "apiKey":
			result.APIKey = o.boolean(key)
		default:
			o.fail(key, "unknown field")
		}
	}
	return result, o.err
}

// ProviderAccountRenameInput names an account; a nil Name returns it to the
// name its sign-in gives it.
type ProviderAccountRenameInput struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	AccountID          string  `json:"accountId"`
	Name               *string `json:"name"`
}

func ParseProviderAccountRenameInput(data []byte) (*ProviderAccountRenameInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "accountId" && key != "name" {
			o.fail(key, "unknown field")
		}
	}
	result := &ProviderAccountRenameInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), AccountID: o.uuid("accountId"), Name: accountOptionalLabel(o, "name", 80)}
	return result, o.err
}

// ProviderAccountArrangement is one account's place in the rotation input.
type ProviderAccountArrangement struct {
	AccountID *string `json:"accountId"`
	Paused    bool    `json:"paused"`
}

// ProviderAccountRotationInput replaces an instance's rotation: every account,
// the Provider's own sign-in included, in the order switching tries them.
type ProviderAccountRotationInput struct {
	ProviderInstanceID string                       `json:"providerInstanceId"`
	Entries            []ProviderAccountArrangement `json:"entries"`
}

func ParseProviderAccountRotationInput(data []byte) (*ProviderAccountRotationInput, error) {
	o := readSchemaObject(data)
	for key := range o.fields {
		if key != "providerInstanceId" && key != "entries" {
			o.fail(key, "unknown field")
		}
	}
	result := &ProviderAccountRotationInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), Entries: []ProviderAccountArrangement{}}
	seen := map[string]bool{}
	for i, raw := range o.array("entries", 1, 256) {
		entry := readSchemaObject(raw)
		value := ProviderAccountArrangement{Paused: entry.boolean("paused")}
		entry.defaultValue("accountId", "null")
		key := ""
		if !entry.isNull("accountId") {
			id := entry.uuid("accountId")
			value.AccountID, key = &id, id
		}
		if seen[key] {
			entry.fail("accountId", "duplicate rotation entry")
		}
		seen[key] = true
		o.acceptIndex("entries", i, entry.err)
		result.Entries = append(result.Entries, value)
	}
	return result, o.err
}
