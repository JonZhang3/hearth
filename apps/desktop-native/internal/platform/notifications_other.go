//go:build (!darwin || !cgo) && !windows

package platform

import "errors"

func ReadNotificationPermission(request bool, done func(NotificationPermission)) {
	done(NotificationPermission{Authorization: "unknown", Alert: "unknown", Sound: "unknown"})
}
func OpenNotificationSettings() error {
	return errors.New("notification settings are unavailable on this platform")
}
