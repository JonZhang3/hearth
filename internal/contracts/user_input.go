package contracts

// UserInputQuestion retains native form hints and exact Provider question IDs.
// IsSecret requires masked controls and exclusion from plaintext history.
type UserInputQuestion struct {
	ID       string            `json:"id"`
	Header   string            `json:"header"`
	Question string            `json:"question"`
	IsOther  bool              `json:"isOther"`
	IsSecret bool              `json:"isSecret"`
	Options  []UserInputOption `json:"options"`
}
type UserInputOption struct {
	Label       string `json:"label"`
	Value       string `json:"value,omitempty"`
	Description string `json:"description"`
}
type UserInputAnswer struct {
	Answers []string `json:"answers"`
}
type UserInputResponse struct {
	Answers map[string]UserInputAnswer `json:"answers"`
}

// ChatQuestion is the normalized presentation and validation for a live request.
type ChatQuestion struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description,omitempty"`
	Options     []UserInputOption `json:"options,omitempty"`
	Required    bool              `json:"required"`
	Multiple    bool              `json:"multiple"`
	AllowCustom bool              `json:"allowCustom"`
	Secret      bool              `json:"secret"`
	Multiline   bool              `json:"multiline"`
	ExactText   bool              `json:"exactText,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Prefill     string            `json:"prefill,omitempty"`
}

type ChatQuestionAnswer struct {
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}
