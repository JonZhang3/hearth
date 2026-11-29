package platform

// NotificationPermission keeps OS authorization separate from application policy.
type NotificationPermission struct {
	Authorization, Alert, Sound string
	Authoritative               bool
}

// Presentation matches the source permission notice, including hidden policy.
func (p NotificationPermission) Presentation(timing string) string {
	if timing == "never" {
		return "hidden"
	}
	if p.Authorization == "" {
		return "checking"
	}
	if p.Authorization == "not-determined" {
		return "request"
	}
	if p.Authorization == "denied" || p.Alert == "disabled" {
		return "blocked"
	}
	if p.Authorization == "authorized" {
		return "authorized"
	}
	return "unknown"
}
