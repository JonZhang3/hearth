package contracts

import "time"

// ProviderUsageWindow is a subscription limit as reported by the Provider.
type ProviderUsageWindow struct {
	UsedPercent   float64    `json:"usedPercent"`
	WindowMinutes int        `json:"windowMinutes"`
	ResetsAt      *time.Time `json:"resetsAt"`
}

// ProviderUsageLowPercent is the used share at which a window counts as close
// to its limit: the UI warns and the Runtime polls the account more often.
const ProviderUsageLowPercent = 80

// Low reports a window close enough to its limit to warn about.
func (window ProviderUsageWindow) Low() bool { return window.UsedPercent > ProviderUsageLowPercent }

type CodexResetCredit struct {
	GrantedAt *time.Time `json:"grantedAt"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

type CodexResetCredits struct {
	AvailableCount   int                `json:"availableCount"`
	NextExpiresAt    *time.Time         `json:"nextExpiresAt"`
	AvailableCredits []CodexResetCredit `json:"availableCredits"`
	OfferRevision    string             `json:"offerRevision"`
}

// ProviderUsageUnread is the status of an account without a current reading,
// such as after its sign-in changed.
const ProviderUsageUnread = "unread"

// ProviderAccountUsage exposes quota data without credentials.
type ProviderAccountUsage struct {
	ProviderInstanceID string               `json:"providerInstanceId"`
	AccountID          *string              `json:"accountId"`
	Provider           string               `json:"provider"`
	Status             string               `json:"status"`
	Session            *ProviderUsageWindow `json:"session"`
	Weekly             *ProviderUsageWindow `json:"weekly"`
	PlanType           *string              `json:"planType"`
	ResetCredits       *CodexResetCredits   `json:"resetCredits"`
	UpdatedAt          time.Time            `json:"updatedAt"`
	Error              *string              `json:"error"`
}

type ProviderUsageRefresh struct {
	ProviderInstanceID *string  `json:"providerInstanceId,omitempty"`
	AccountID          **string `json:"accountId,omitempty"`
	AllAccounts        bool     `json:"allAccounts,omitempty"`
}

type CodexResetCreditInput struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	AccountID          *string `json:"accountId"`
	OfferRevision      string  `json:"offerRevision"`
}

type CodexResetCreditResult struct {
	Status   string                `json:"status"`
	Outcome  string                `json:"outcome,omitempty"`
	Reason   string                `json:"reason,omitempty"`
	Snapshot *ProviderAccountUsage `json:"snapshot"`
}

func ParseProviderUsageRefresh(data []byte) (ProviderUsageRefresh, error) {
	o := readSchemaObject(data)
	var input ProviderUsageRefresh
	for key := range o.fields {
		switch key {
		case "providerInstanceId":
			instance := o.text(key, 1, -1)
			input.ProviderInstanceID = &instance
		case "accountId":
			var account *string
			if !o.isNull(key) {
				id := o.uuid(key)
				account = &id
			}
			input.AccountID = &account
		case "allAccounts":
			input.AllAccounts = o.boolean(key)
		default:
			o.fail(key, "unknown field")
		}
	}
	if input.AccountID != nil && input.ProviderInstanceID == nil {
		o.fail("providerInstanceId", "required when accountId is provided")
	}
	return input, o.err
}

func ParseCodexResetCreditInput(data []byte) (CodexResetCreditInput, error) {
	o := readSchemaObject(data)
	input := CodexResetCreditInput{ProviderInstanceID: o.text("providerInstanceId", 1, -1), OfferRevision: o.text("offerRevision", 1, 128)}
	for key := range o.fields {
		if key != "providerInstanceId" && key != "accountId" && key != "offerRevision" {
			o.fail(key, "unknown field")
		}
	}
	if !o.isNull("accountId") {
		id := o.uuid("accountId")
		input.AccountID = &id
	}
	return input, o.err
}

// ProviderReportsUsage tells whether Hearth can read how much of its limits an
// account of the Provider has used.
func ProviderReportsUsage(kind string) bool {
	return kind == "codex" || kind == "claude" || kind == "antigravity" || kind == "grok"
}
