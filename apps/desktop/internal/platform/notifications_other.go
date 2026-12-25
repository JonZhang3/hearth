//go:build (!darwin || !cgo) && !windows

package platform

import "errors"

// ReadNotificationPermission has nothing to read: desktops here let every
// application notify, and offer no way to ask whether the user muted one.
func ReadNotificationPermission(request bool, done func(NotificationPermission)) {
	done(NotificationPermission{Authorization: "unavailable", Alert: "unknown", Sound: "unknown"})
}
func OpenNotificationSettings() error {
	return errors.New("notification settings are unavailable on this platform")
}
