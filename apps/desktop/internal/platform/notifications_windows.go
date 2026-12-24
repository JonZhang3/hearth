//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var windowsPermissionRead struct {
	sync.Mutex
	running bool
	waiting []func(NotificationPermission)
}

// Set by the desktop packaging command for development builds.
var notificationAppID = "dev.ifhearth"

var notificationIdentity struct {
	once sync.Once
	err  error
}

// PrepareNotificationIdentity associates the OS query and delivery process with
// this application's identity before its windows or notification trays exist.
// name is what notifications and the notification settings call it.
func PrepareNotificationIdentity(name string) error {
	notificationIdentity.once.Do(func() {
		notificationIdentity.err = registerNotificationIdentity(name)
		identifier, _ := syscall.UTF16PtrFromString(notificationAppID)
		result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID").Call(uintptr(unsafe.Pointer(identifier)))
		if int32(uint32(result)) < 0 {
			notificationIdentity.err = errors.Join(notificationIdentity.err, errors.New("cannot configure Windows notification identity"))
		}
	})
	return notificationIdentity.err
}

// registerNotificationIdentity gives the identity its name and icon for this
// user. No installer sets them on a shortcut, and Windows shows the identifier
// itself and no icon without them. The icon is packaged beside the executable.
func registerNotificationIdentity(name string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\AppUserModelId\`+notificationAppID, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("register the Windows notification identity: %w", err)
	}
	defer func() { _ = key.Close() }()
	if err := errors.Join(key.SetStringValue("DisplayName", name), key.SetStringValue("IconUri", filepath.Join(filepath.Dir(executable), "Hearth.png"))); err != nil {
		return fmt.Errorf("register the Windows notification identity: %w", err)
	}
	return nil
}

// ReadNotificationPermission reads WinRT settings for this application's own
// identity. Windows permission requests open no consent dialog; as in the source,
// request and status both query the authoritative OS setting.
func ReadNotificationPermission(request bool, done func(NotificationPermission)) {
	windowsPermissionRead.Lock()
	windowsPermissionRead.waiting = append(windowsPermissionRead.waiting, done)
	if windowsPermissionRead.running {
		windowsPermissionRead.Unlock()
		return
	}
	windowsPermissionRead.running = true
	windowsPermissionRead.Unlock()
	go func() {
		status := NotificationPermission{Authorization: "unknown", Alert: "unknown", Sound: "unknown"}
		if enabled, err := notificationsEnabled(notificationAppID); err == nil && enabled {
			status.Authorization, status.Alert, status.Authoritative = "authorized", "enabled", true
		} else if err == nil {
			status.Authorization, status.Alert, status.Authoritative = "denied", "disabled", true
		}
		completeWindowsPermissionRead(status)
	}()
}

// OpenNotificationSettings delegates the settings URI to the Windows shell.
func OpenNotificationSettings() error {
	operation, _ := syscall.UTF16PtrFromString("open")
	target, _ := syscall.UTF16PtrFromString("ms-settings:notifications")
	shell := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")
	result, _, _ := shell.Call(0, uintptr(unsafe.Pointer(operation)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if result <= 32 {
		return errors.New("cannot open Windows notification settings")
	}
	return nil
}

func completeWindowsPermissionRead(status NotificationPermission) {
	windowsPermissionRead.Lock()
	waiting := windowsPermissionRead.waiting
	windowsPermissionRead.waiting = nil
	windowsPermissionRead.running = false
	windowsPermissionRead.Unlock()
	for _, done := range waiting {
		done(status)
	}
}
