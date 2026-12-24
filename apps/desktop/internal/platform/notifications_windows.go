//go:build windows

package platform

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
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
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		script := `$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=New-Object System.Text.UTF8Encoding($false)
try {
 [Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime] > $null
 $notifier=[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('` + notificationAppID + `')
 try {$setting=$notifier.get_Setting()} catch {
  if ($_.Exception.GetBaseException().HResult -ne -2147023728) {throw}
  [Windows.Data.Xml.Dom.XmlDocument,Windows.Data.Xml.Dom.XmlDocument,ContentType=WindowsRuntime] > $null
  [Windows.UI.Notifications.ToastNotification,Windows.UI.Notifications,ContentType=WindowsRuntime] > $null
  $xml=New-Object Windows.Data.Xml.Dom.XmlDocument
  $xml.LoadXml('<toast><visual><binding template="ToastGeneric"><text>Hearth</text></binding></visual><audio silent="true"/></toast>')
  $toast=[Windows.UI.Notifications.ToastNotification]::new($xml)
  $toast.SuppressPopup=$true
  $toast.Tag=[Guid]::NewGuid().ToString('N')
  $toast.Group='permission-check'
  $toast.ExpirationTime=[DateTimeOffset]::Now.AddSeconds(15)
  try {$notifier.Show($toast)} finally {[Windows.UI.Notifications.ToastNotificationManager]::History.Remove($toast.Tag,$toast.Group,'` + notificationAppID + `')}
  $setting=$notifier.get_Setting()
 }
 [Console]::Out.Write($setting.ToString())
} catch {[Console]::Error.Write($_.Exception.Message);exit 1}`
		codepoints := utf16.Encode([]rune(script))
		bytes := make([]byte, len(codepoints)*2)
		for i, codepoint := range codepoints {
			binary.LittleEndian.PutUint16(bytes[i*2:], codepoint)
		}
		command := exec.CommandContext(ctx, filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(bytes))
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if output, err := command.Output(); err == nil {
			switch strings.TrimSpace(string(output)) {
			case "Enabled":
				status.Authorization, status.Alert, status.Authoritative = "authorized", "enabled", true
			case "DisabledForApplication", "DisabledForUser", "DisabledByGroupPolicy", "DisabledByManifest":
				status.Authorization, status.Alert, status.Authoritative = "denied", "disabled", true
			}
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
