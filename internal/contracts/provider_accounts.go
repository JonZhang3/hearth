package contracts

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ProviderAccountKinds are the Provider kinds whose instances hold accounts.
var ProviderAccountKinds = []string{"codex", "claude", "pi", "antigravity", "grok"}

// ProviderSupportsAccounts reports a kind whose instances hold accounts.
func ProviderSupportsAccounts(kind string) bool {
	for _, candidate := range ProviderAccountKinds {
		if candidate == kind {
			return true
		}
	}
	return false
}

// ProviderSharesLogin reports a kind whose CLI has one sign-in for the whole
// computer. Its accounts are saved copies of that sign-in: choosing one replaces it
// for everything that runs there, so no Chat or Terminal has an account of its own.
func ProviderSharesLogin(kind string) bool { return kind == "antigravity" }

// ProviderSwitchesAccounts reports a kind that can move to its next account by
// itself when one reaches its limit.
func ProviderSwitchesAccounts(kind string) bool {
	return ProviderSupportsAccounts(kind) && !ProviderSharesLogin(kind)
}

// providerAccountBackend names a model provider an account holds credentials
// for, as Pi names them.
var providerAccountBackend = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidProviderAccountBackend reports a backend name Pi could accept.
func ValidProviderAccountBackend(name string) bool { return providerAccountBackend.MatchString(name) }

// ProviderManagedAccountSummary contains renderer-safe identity only. Credentials
// remain owned by Runtime and never belong in this transport contract. Email is
// empty for a Provider that signs in without one, as Pi; Backends then names
// the model providers the account holds credentials for.
type ProviderManagedAccountSummary struct {
	AccountID           string   `json:"accountId"`
	ProviderInstanceID  string   `json:"providerInstanceId"`
	Provider            string   `json:"provider"`
	Name                *string  `json:"name"`
	Email               string   `json:"email"`
	Backends            []string `json:"backends,omitempty"`
	OrganizationID      *string  `json:"organizationId"`
	OrganizationName    *string  `json:"organizationName"`
	WorkspaceID         *string  `json:"workspaceId"`
	WorkspaceName       *string  `json:"workspaceName"`
	AuthStatus          string   `json:"authStatus"`
	CreatedAt           string   `json:"createdAt"`
	UpdatedAt           string   `json:"updatedAt"`
	LastAuthenticatedAt string   `json:"lastAuthenticatedAt"`
}
type ProviderSystemAccountSummary struct {
	AuthStatus string   `json:"authStatus"`
	Email      *string  `json:"email"`
	Label      *string  `json:"label"`
	Backends   []string `json:"backends,omitempty"`
}

// ProviderAccountRotationEntry is one account in the order the instance moves
// through them; a nil AccountID is the Provider's own sign-in. CooldownUntil
// is when an account that reached its limit can be used again.
type ProviderAccountRotationEntry struct {
	AccountID     *string `json:"accountId"`
	Paused        bool    `json:"paused"`
	CooldownUntil *string `json:"cooldownUntil"`
}

// ProviderAccountState is an instance's accounts. ActiveAccountID is its
// default account, the one new work starts on; Rotation lists every account,
// the Provider's own sign-in included, in the order switching tries them.
type ProviderAccountState struct {
	ProviderInstanceID string                          `json:"providerInstanceId"`
	Provider           string                          `json:"provider"`
	Accounts           []ProviderManagedAccountSummary `json:"accounts"`
	ActiveAccountID    *string                         `json:"activeAccountId"`
	SystemDefault      ProviderSystemAccountSummary    `json:"systemDefault"`
	Rotation           []ProviderAccountRotationEntry  `json:"rotation,omitempty"`
	// Projects are those whose new work starts on an account of their own. A
	// Project that is not listed follows ActiveAccountID.
	Projects []ProviderAccountProject `json:"projects,omitempty"`
}

// ProviderAccountProject is the account new work of a Project starts on, nil
// for the Provider's own sign-in.
type ProviderAccountProject struct {
	ProjectID string  `json:"projectId"`
	AccountID *string `json:"accountId"`
}

// ProjectAccount is the account set for a Project, and whether one is set.
func (s ProviderAccountState) ProjectAccount(project string) (*string, bool) {
	for _, entry := range s.Projects {
		if entry.ProjectID == project {
			return entry.AccountID, true
		}
	}
	return nil, false
}

// NewWorkAccount is the account new work of a Project starts on: the one set
// for the Project, otherwise the instance's default.
func (s ProviderAccountState) NewWorkAccount(project string) *string {
	if account, set := s.ProjectAccount(project); set {
		return account
	}
	return s.ActiveAccountID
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
	result := &ProviderAccountState{ProviderInstanceID: o.text("providerInstanceId", 1, -1), Provider: o.oneOf("provider", ProviderAccountKinds...), Accounts: []ProviderManagedAccountSummary{}, Rotation: []ProviderAccountRotationEntry{}}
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
	result.SystemDefault.Backends = accountBackends(system)
	o.accept("systemDefault", system.err)
	o.defaultValue("rotation", "[]")
	seen := map[string]bool{}
	for i, raw := range o.array("rotation", 0, -1) {
		entry := readSchemaObject(raw)
		value := ProviderAccountRotationEntry{Paused: entry.boolean("paused")}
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
		entry.defaultValue("cooldownUntil", "null")
		if !entry.isNull("cooldownUntil") {
			until := entry.dateTime("cooldownUntil")
			value.CooldownUntil = &until
		}
		o.acceptIndex("rotation", i, entry.err)
		result.Rotation = append(result.Rotation, value)
	}
	o.defaultValue("projects", "[]")
	for i, raw := range o.array("projects", 0, -1) {
		entry := readSchemaObject(raw)
		value := ProviderAccountProject{ProjectID: entry.text("projectId", 1, -1)}
		if !entry.isNull("accountId") {
			id := entry.uuid("accountId")
			value.AccountID = &id
		}
		o.acceptIndex("projects", i, entry.err)
		result.Projects = append(result.Projects, value)
	}
	return result, o.err
}

func accountBackends(o *schemaObject) []string {
	if _, exists := o.fields["backends"]; !exists {
		return nil
	}
	var backends []string
	for i, raw := range o.array("backends", 0, 64) {
		child := &schemaObject{fields: map[string]json.RawMessage{"value": raw}}
		name := child.text("value", 1, 64)
		if !providerAccountBackend.MatchString(name) {
			child.fail("value", "invalid backend name")
		}
		o.acceptIndex("backends", i, child.err)
		backends = append(backends, name)
	}
	return backends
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
	account := ProviderManagedAccountSummary{AccountID: a.uuid("accountId"), ProviderInstanceID: a.text("providerInstanceId", 1, -1), Provider: a.oneOf("provider", ProviderAccountKinds...), Name: accountOptionalLabel(a, "name", 80), Backends: accountBackends(a), OrganizationID: accountOptionalLabel(a, "organizationId", 320), OrganizationName: accountOptionalLabel(a, "organizationName", 160), WorkspaceID: accountOptionalLabel(a, "workspaceId", 320), WorkspaceName: accountOptionalLabel(a, "workspaceName", 160), AuthStatus: accountAuthStatus(a), CreatedAt: a.dateTime("createdAt"), UpdatedAt: a.dateTime("updatedAt"), LastAuthenticatedAt: a.dateTime("lastAuthenticatedAt")}
	// An account that signs in without an email is known by its backends or by
	// its name, as one that signed in with an API key. A shared sign-in may not
	// say whose it is.
	if account.Provider == "pi" || ProviderSharesLogin(account.Provider) || account.Name != nil {
		a.defaultValue("email", `""`)
		if account.Email = a.text("email", 0, 320); account.Email != "" {
			account.Email = accountEmail(a, "email")
		}
		if account.Provider == "pi" && len(account.Backends) == 0 {
			a.fail("backends", "an account without an email names its backends")
		}
	} else {
		account.Email = accountEmail(a, "email")
	}
	return &account, a.err
}

func ParseProviderAccountID(value string) (string, error) {
	raw, _ := json.Marshal(value)
	o := &schemaObject{fields: map[string]json.RawMessage{"accountId": raw}}
	id := o.uuid("accountId")
	return id, o.err
}
