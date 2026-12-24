//go:build !windows

package platform

// PrepareNotificationIdentity needs no process override outside Windows:
// macOS takes the signed bundle identity and Linux uses the application sender.
func PrepareNotificationIdentity(string) error { return nil }
