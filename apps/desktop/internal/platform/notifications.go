package platform

// NotificationPermission keeps OS authorization separate from application policy.
type NotificationPermission struct {
	Authorization, Alert, Sound string
	Authoritative               bool
}

// Presentation includes permission status and notice visibility.
func (p NotificationPermission) Presentation(timing string) string {
	// A system that never tells leaves nothing to check again.
	if timing == "never" || p.Authorization == "unavailable" {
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
