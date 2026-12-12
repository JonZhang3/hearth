//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

static OSStatus hearthMcpKey(const char *serviceName, const char *login, void *output, int create) {
	CFStringRef service = CFStringCreateWithCString(NULL, serviceName, kCFStringEncodingUTF8);
	if (service == NULL) return errSecParam;
	SecKeychainRef keychain = NULL;
	CFArrayRef search = NULL;
	if (login != NULL) {
		OSStatus status = SecKeychainOpen(login, &keychain);
		if (status != errSecSuccess) { CFRelease(service); return status; }
		const void *items[] = { keychain };
		search = CFArrayCreate(NULL, items, 1, &kCFTypeArrayCallBacks);
	}
	const void *keys[] = {kSecClass, kSecAttrService, kSecAttrAccount, kSecReturnData, kSecMatchLimit, kSecMatchSearchList};
	const void *values[] = {kSecClassGenericPassword, service, CFSTR("Hearth MCP"), kCFBooleanTrue, kSecMatchLimitOne, search};
	CFDictionaryRef query = CFDictionaryCreate(NULL, keys, values, search == NULL ? 5 : 6, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFTypeRef result = NULL;
	OSStatus status = SecItemCopyMatching(query, &result);
	CFRelease(query);
	if (status == errSecSuccess) {
		CFDataRef data = (CFDataRef)result;
		if (CFDataGetLength(data) == 32) memcpy(output, CFDataGetBytePtr(data), 32);
		else status = errSecDecode;
		CFRelease(data);
	} else if (status == errSecItemNotFound && create) {
		status = SecRandomCopyBytes(kSecRandomDefault, 32, output);
		if (status == errSecSuccess) {
			CFDataRef data = CFDataCreate(NULL, output, 32);
			const void *insertKeys[] = {kSecClass, kSecAttrService, kSecAttrAccount, kSecValueData,kSecUseKeychain};
			const void *insertValues[] = {kSecClassGenericPassword, service, CFSTR("Hearth MCP"), data,keychain};
			CFDictionaryRef item = CFDictionaryCreate(NULL, insertKeys, insertValues, keychain == NULL ? 4 : 5, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
			status = SecItemAdd(item, NULL);
			CFRelease(item);
			CFRelease(data);
		}
	}
	if (search != NULL) CFRelease(search);
	if (keychain != NULL) CFRelease(keychain);
	CFRelease(service);
	return status;
}
*/
import "C"

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"unsafe"
)

func mcpVaultKey(_ string, service string, create bool) ([]byte, error) {
	name := C.CString(service)
	defer C.free(unsafe.Pointer(name))
	var login *C.char
	if path := mcpKeychainPath(); path != "" {
		login = C.CString(path)
		defer C.free(unsafe.Pointer(login))
	}
	value := make([]byte, 32)
	flag := C.int(0)
	if create {
		flag = 1
	}
	status := C.hearthMcpKey(name, login, unsafe.Pointer(&value[0]), flag)
	if status == C.errSecDuplicateItem {
		status = C.hearthMcpKey(name, login, unsafe.Pointer(&value[0]), 0)
	}
	if status != C.errSecSuccess {
		clear(value)
		return nil, fmt.Errorf("MCP Keychain status %d", int(status))
	}
	return value, nil
}

func mcpKeychainPath() string {
	// Keychain belongs to the logged-in user. Finder/automation may provide
	// a different HOME to isolate provider files for this application.
	if account, err := user.Current(); err == nil && account.HomeDir != "" && account.HomeDir != os.Getenv("HOME") {
		path := filepath.Join(account.HomeDir, "Library", "Keychains", "login.keychain-db")
		if _, err = os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func mcpKeyringPresent() error { return nil }
