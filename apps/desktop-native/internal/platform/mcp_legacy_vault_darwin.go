//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

static OSStatus hearthReadLegacyMcpSecret(const char *name, const char *login, void *result, UInt32 *length) {
	SecKeychainRef keychain = NULL;
	if (login != NULL) {
		OSStatus status = SecKeychainOpen(login, &keychain);
		if (status != errSecSuccess) return status;
	}
	const char suffix[] = " Safe Storage";
	char service[128];
	size_t size = strlen(name);
	if (size + sizeof(suffix) > sizeof(service)) {
		if (keychain != NULL) CFRelease(keychain);
		return errSecParam;
	}
	memcpy(service, name, size);
	memcpy(service + size, suffix, sizeof(suffix));
	void *data = NULL;
	UInt32 count = 0;
	OSStatus status = SecKeychainFindGenericPassword(keychain, (UInt32)strlen(service), service,
		(UInt32)size, name, &count, &data, NULL);
	if (status == errSecSuccess) {
		if (count > 0 && count <= *length) {
			memcpy(result, data, count);
			*length = count;
		} else status = errSecDecode;
		SecKeychainItemFreeContent(NULL, data);
	}
	if (keychain != NULL) CFRelease(keychain);
	return status;
}
*/
import "C"

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"unsafe"
)

func decryptLegacyMcpVault(value string) (string, error) {
	encrypted, err := base64.StdEncoding.DecodeString(value)
	if err != nil || !bytes.HasPrefix(encrypted, []byte("v10")) || len(encrypted) < 3+aes.BlockSize ||
		(len(encrypted)-3)%aes.BlockSize != 0 {
		return "", errors.New("Unknown MCP encryption envelope")
	}
	login := mcpKeychainPath()
	var path *C.char
	if login != "" {
		path = C.CString(login)
		defer C.free(unsafe.Pointer(path))
	}
	// These are Hearth's Electron service names. Access retains the Keychain's
	// original ACL and uses no unrelated application's Safe Storage key.
	for _, app := range []string{"Hearth", "Hearth Dev"} {
		name := C.CString(app)
		password := make([]byte, 512)
		length := C.UInt32(len(password))
		status := C.hearthReadLegacyMcpSecret(name, path, unsafe.Pointer(&password[0]), &length)
		C.free(unsafe.Pointer(name))
		if status == C.errSecSuccess {
			raw, err := decryptLegacyMcpRecord(encrypted[3:], password[:length])
			clear(password)
			if err == nil {
				return raw, nil
			}
		}
		clear(password)
		if status == C.errSecUserCanceled || status == C.errSecAuthFailed {
			break
		}
	}
	return "", errors.New("Legacy MCP Keychain item could not be read")
}

// Chromium's macOS v10 Safe Storage envelope is decoded only for imported data.
// Native encryption always uses an authenticated envelope with a separate key.
func decryptLegacyMcpRecord(body, password []byte) (string, error) {
	key, err := pbkdf2.Key(sha1.New, string(password), []byte("saltysalt"), 1003, 16)
	if err != nil {
		return "", err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	raw := bytes.Clone(body)
	defer clear(raw)
	cipher.NewCBCDecrypter(block, bytes.Repeat([]byte(" "), aes.BlockSize)).CryptBlocks(raw, raw)
	pad := int(raw[len(raw)-1])
	if pad == 0 || pad > aes.BlockSize || !bytes.Equal(raw[len(raw)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return "", errors.New("Legacy MCP record has invalid padding")
	}
	raw = raw[:len(raw)-pad]
	if !json.Valid(raw) {
		return "", errors.New("Legacy MCP record is invalid")
	}
	return string(raw), nil
}
