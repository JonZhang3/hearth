package contracts

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ProviderManagedAccountSummary contains renderer-safe identity only. Credentials
// remain owned by Runtime and never belong in this transport contract.
type ProviderManagedAccountSummary struct {
	AccountID           string  `json:"accountId"`
	ProviderInstanceID  string  `json:"providerInstanceId"`
	Provider            string  `json:"provider"`
	Email               string  `json:"email"`
	OrganizationID      *string `json:"organizationId"`
	OrganizationName    *string `json:"organizationName"`
	WorkspaceID         *string `json:"workspaceId"`
	WorkspaceName       *string `json:"workspaceName"`
	AuthStatus          string  `json:"authStatus"`
	CreatedAt           string  `json:"createdAt"`
	UpdatedAt           string  `json:"updatedAt"`
	LastAuthenticatedAt string  `json:"lastAuthenticatedAt"`
}
type ProviderSystemAccountSummary struct {
	AuthStatus string  `json:"authStatus"`
	Email      *string `json:"email"`
	Label      *string `json:"label"`
}
type ProviderAccountState struct {
	ProviderInstanceID string                          `json:"providerInstanceId"`
	Provider           string                          `json:"provider"`
	Accounts           []ProviderManagedAccountSummary `json:"accounts"`
	ActiveAccountID    *string                         `json:"activeAccountId"`
	SystemDefault      ProviderSystemAccountSummary    `json:"systemDefault"`
}

var providerAccountEmail = regexp.MustCompile(`^[A-Za-z0-9_'+.\-]*[A-Za-z0-9_+\-]@([A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

func accountEmail(o *schemaObject, key string) string {
	value := o.text(key, 0, 320)
	if strings.HasPrefix(value, ".") || strings.Contains(value, "..") || !providerAccountEmail.MatchString(value) {
		o.fail(key, "expected email")
	}
	return value
}
func accountOptionalLabel(o *schemaObject, key string, max int) *string {
	o.defaultValue(key, "null")
	if o.isNull(key) {
		return nil
	}
	value := trimSchemaURL(o.text(key, 0, -1))
	o.fields[key], _ = json.Marshal(value)
	value = o.text(key, 1, max)
	return &value
}
func accountAuthStatus(o *schemaObject) string {
	return o.oneOf("authStatus", "authenticated", "reauthentication_required", "unavailable", "unknown")
}

// ParseProviderAccountState strips unknown fields as the original Zod schema
// does, preventing accidental credential fields from propagating to UI state.
func ParseProviderAccountState(data []byte) (*ProviderAccountState, error) {
	o := readSchemaObject(data)
	result := &ProviderAccountState{ProviderInstanceID: o.text("providerInstanceId", 1, -1), Provider: o.oneOf("provider", "codex", "claude"), Accounts: []ProviderManagedAccountSummary{}}
	if !o.isNull("activeAccountId") {
		id := o.uuid("activeAccountId")
		result.ActiveAccountID = &id
	}
	for i, raw := range o.array("accounts", 0, -1) {
		account, err := ParseProviderManagedAccountSummary(raw)
		o.acceptIndex("accounts", i, err)
		result.Accounts = append(result.Accounts, *account)
	}
	system := o.child("systemDefault")
	result.SystemDefault.AuthStatus = accountAuthStatus(system)
	system.defaultValue("email", "null")
	if !system.isNull("email") {
		email := accountEmail(system, "email")
		result.SystemDefault.Email = &email
	}
	result.SystemDefault.Label = accountOptionalLabel(system, "label", 160)
	o.accept("systemDefault", system.err)
	return result, o.err
}

// ParseProviderAccountList rejects malformed lists in full; an invalid account
// must not silently disappear and change the user's apparent selection.
func ParseProviderAccountList(data []byte) ([]ProviderAccountState, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"accounts": data}}
	values := []ProviderAccountState{}
	for i, raw := range o.array("accounts", 0, -1) {
		value, err := ParseProviderAccountState(raw)
		o.acceptIndex("accounts", i, err)
		if err == nil {
			values = append(values, *value)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return values, nil
}

// ParseProviderManagedAccountSummary validates the durable and renderer-safe
// portion of a managed account; its owned authentication path is Runtime-only.
func ParseProviderManagedAccountSummary(data []byte) (*ProviderManagedAccountSummary, error) {
	a := readSchemaObject(data)
	account := ProviderManagedAccountSummary{AccountID: a.uuid("accountId"), ProviderInstanceID: a.text("providerInstanceId", 1, -1), Provider: a.oneOf("provider", "codex", "claude"), Email: accountEmail(a, "email"), OrganizationID: accountOptionalLabel(a, "organizationId", 320), OrganizationName: accountOptionalLabel(a, "organizationName", 160), WorkspaceID: accountOptionalLabel(a, "workspaceId", 320), WorkspaceName: accountOptionalLabel(a, "workspaceName", 160), AuthStatus: accountAuthStatus(a), CreatedAt: a.dateTime("createdAt"), UpdatedAt: a.dateTime("updatedAt"), LastAuthenticatedAt: a.dateTime("lastAuthenticatedAt")}
	return &account, a.err
}

func ParseProviderAccountID(value string) (string, error) {
	raw, _ := json.Marshal(value)
	o := &schemaObject{fields: map[string]json.RawMessage{"accountId": raw}}
	id := o.uuid("accountId")
	return id, o.err
}
