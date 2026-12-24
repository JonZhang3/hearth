package platform

import (
	"errors"
	"syscall"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

var (
	combase                  = windows.NewLazySystemDLL("combase.dll")
	procGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procActivateInstance     = combase.NewProc("RoActivateInstance")
	procCreateString         = combase.NewProc("WindowsCreateString")
	procDeleteString         = combase.NewProc("WindowsDeleteString")

	toastManagerInterface  = windows.GUID{Data1: 0x50AC103F, Data2: 0xD235, Data3: 0x4598, Data4: [8]byte{0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4}}
	toastManager2Interface = windows.GUID{Data1: 0x7AB93C52, Data2: 0x0E48, Data3: 0x4750, Data4: [8]byte{0xBA, 0x9D, 0x1A, 0x41, 0x13, 0x98, 0x18, 0x47}}
	toastFactoryInterface  = windows.GUID{Data1: 0x04124B20, Data2: 0x82C6, Data3: 0x4229, Data4: [8]byte{0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53}}
	toast2Interface        = windows.GUID{Data1: 0x9DFB9FD1, Data2: 0x143A, Data3: 0x490E, Data4: [8]byte{0x90, 0xBF, 0xB9, 0xFB, 0xA7, 0x13, 0x2D, 0xE7}}
	xmlDocumentInterface   = windows.GUID{Data1: 0xF7F3A506, Data2: 0x1E87, Data3: 0x42D6, Data4: [8]byte{0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94}}
	xmlDocumentIOInterface = windows.GUID{Data1: 0x6CD0E74E, Data2: 0xEE65, Data3: 0x4489, Data4: [8]byte{0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37}}
)

// Method positions in windows.ui.notifications.h and windows.data.xml.dom.h.
const (
	toastManagerCreateNotifierWithID = 7
	toastManager2GetHistory          = 6
	toastNotifierShow                = 6
	toastNotifierGetSetting          = 8
	toastFactoryCreate               = 6
	toast2PutTag                     = 6
	toast2PutGroup                   = 8
	toast2PutSuppressPopup           = 10
	toastHistoryRemoveWithID         = 8
	xmlDocumentIOLoadXML             = 6
)

// winrtString is a string of the Windows Runtime. Its owner must free it.
type winrtString uintptr

func newWinRTString(value string) (winrtString, error) {
	units, err := windows.UTF16FromString(value)
	if err != nil {
		return 0, err
	}
	var text winrtString
	result, _, _ := procCreateString.Call(uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)-1), uintptr(unsafe.Pointer(&text)))
	return text, comResult(result)
}

func (s winrtString) free() { _, _, _ = procDeleteString.Call(uintptr(s)) }

func activationFactory(class string, id *windows.GUID) (*comObject, error) {
	name, err := newWinRTString(class)
	if err != nil {
		return nil, err
	}
	defer name.free()
	var factory *comObject
	result, _, _ := procGetActivationFactory.Call(uintptr(name), uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&factory)))
	return factory, comResult(result)
}

const toastManagerClass = "Windows.UI.Notifications.ToastNotificationManager"

// notificationsEnabled reads whether Windows shows the notifications of the
// application appID, as the user, a policy or its own registration decided.
func notificationsEnabled(appID string) (enabled bool, err error) {
	err = withCOM(func() error {
		manager, err := activationFactory(toastManagerClass, &toastManagerInterface)
		if err != nil {
			return err
		}
		defer manager.release()
		id, err := newWinRTString(appID)
		if err != nil {
			return err
		}
		defer id.free()
		var notifier *comObject
		if err := manager.call(toastManagerCreateNotifierWithID, uintptr(id), uintptr(unsafe.Pointer(&notifier))); err != nil {
			return err
		}
		defer notifier.release()
		var setting int32 // NotificationSetting: 0 is Enabled, the others say who disabled it.
		read := func() error {
			return notifier.call(toastNotifierGetSetting, uintptr(unsafe.Pointer(&setting)))
		}
		err = read()
		if err == syscall.Errno(0x80070490) { // ERROR_NOT_FOUND
			// Windows knows an application only once it has sent a notification.
			if err = sendHiddenToast(notifier, id); err == nil {
				err = read()
			}
		}
		enabled = err == nil && setting == 0
		return err
	})
	return enabled, err
}

// sendHiddenToast sends a notification that shows nothing, and takes it back.
func sendHiddenToast(notifier *comObject, appID winrtString) error {
	var texts [4]winrtString
	for i, value := range []string{
		"Windows.Data.Xml.Dom.XmlDocument",
		`<toast><visual><binding template="ToastGeneric"><text>Hearth</text></binding></visual><audio silent="true"/></toast>`,
		uuid.NewString()[:8],
		"permission-check",
	} {
		text, err := newWinRTString(value)
		if err != nil {
			return err
		}
		defer text.free()
		texts[i] = text
	}
	class, content, tag, group := texts[0], texts[1], texts[2], texts[3]
	var instance *comObject
	result, _, _ := procActivateInstance.Call(uintptr(class), uintptr(unsafe.Pointer(&instance)))
	if err := comResult(result); err != nil {
		return err
	}
	defer instance.release()
	loader, err := instance.as(&xmlDocumentIOInterface)
	if err != nil {
		return err
	}
	defer loader.release()
	if err := loader.call(xmlDocumentIOLoadXML, uintptr(content)); err != nil {
		return err
	}
	document, err := instance.as(&xmlDocumentInterface)
	if err != nil {
		return err
	}
	defer document.release()
	factory, err := activationFactory("Windows.UI.Notifications.ToastNotification", &toastFactoryInterface)
	if err != nil {
		return err
	}
	defer factory.release()
	var toast *comObject
	if err := factory.call(toastFactoryCreate, uintptr(unsafe.Pointer(document)), uintptr(unsafe.Pointer(&toast))); err != nil {
		return err
	}
	defer toast.release()
	options, err := toast.as(&toast2Interface)
	if err != nil {
		return err
	}
	defer options.release()
	if err := errors.Join(options.call(toast2PutSuppressPopup, 1), options.call(toast2PutTag, uintptr(tag)), options.call(toast2PutGroup, uintptr(group))); err != nil {
		return err
	}
	manager, err := activationFactory(toastManagerClass, &toastManager2Interface)
	if err != nil {
		return err
	}
	defer manager.release()
	var history *comObject
	if err := manager.call(toastManager2GetHistory, uintptr(unsafe.Pointer(&history))); err != nil {
		return err
	}
	defer history.release()
	err = notifier.call(toastNotifierShow, uintptr(unsafe.Pointer(toast)))
	_ = history.call(toastHistoryRemoveWithID, uintptr(tag), uintptr(group), uintptr(appID))
	return err
}
