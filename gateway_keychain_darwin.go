//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>

static OSStatus write_generic(const char *service, UInt32 serviceLen,
	const char *account, UInt32 accountLen, const void *secret, UInt32 secretLen) {
	return SecKeychainAddGenericPassword(NULL, serviceLen, service, accountLen, account,
		secretLen, secret, NULL);
}

static OSStatus delete_generic(const char *service, UInt32 serviceLen,
	const char *account, UInt32 accountLen, int allowPrompt) {
	SecKeychainSetUserInteractionAllowed(allowPrompt ? true : false);
	SecKeychainItemRef item = NULL;
	OSStatus status = SecKeychainFindGenericPassword(NULL, serviceLen, service,
		accountLen, account, NULL, NULL, &item);
	SecKeychainSetUserInteractionAllowed(true);
	if (status == errSecItemNotFound) return errSecSuccess;
	if (status != errSecSuccess) return status;
	status = SecKeychainItemDelete(item);
	CFRelease(item);
	if (status == errSecItemNotFound) return errSecSuccess;
	return status;
}

// adopt rewrites the item after the user authorizes this binary, keeping a
// second copy until the replacement is readable.
static void adopt_generic(const char *service, UInt32 serviceLen,
	const char *account, UInt32 accountLen, const void *secret, UInt32 secretLen) {
	char *hold = malloc((size_t)accountLen + 6);
	if (!hold) return;
	memcpy(hold, account, accountLen);
	memcpy(hold + accountLen, ".hold", 6);
	OSStatus held = write_generic(service, serviceLen, hold, accountLen + 5, secret, secretLen);
	if (held != errSecSuccess && held != errSecDuplicateItem) {
		free(hold);
		return;
	}
	SecKeychainItemRef item = NULL;
	OSStatus status = SecKeychainFindGenericPassword(NULL, serviceLen, service,
		accountLen, account, NULL, NULL, &item);
	if (status == errSecSuccess) {
		status = SecKeychainItemDelete(item);
		CFRelease(item);
	}
	if (status == errSecSuccess || status == errSecItemNotFound) {
		status = write_generic(service, serviceLen, account, accountLen, secret, secretLen);
		if (status == errSecDuplicateItem) status = errSecSuccess;
		if (status != errSecSuccess) {
			status = write_generic(service, serviceLen, account, accountLen, secret, secretLen);
			if (status == errSecDuplicateItem) status = errSecSuccess;
		}
	}
	if (status == errSecSuccess) {
		delete_generic(service, serviceLen, hold, accountLen + 5, 0);
	}
	free(hold);
}

static OSStatus read_generic(const char *service, UInt32 serviceLen,
	const char *account, UInt32 accountLen, int allowPrompt, int adopt,
	void **out, UInt32 *outLen) {
	SecKeychainSetUserInteractionAllowed(allowPrompt ? true : false);
	UInt32 size = 0;
	void *data = NULL;
	OSStatus status = SecKeychainFindGenericPassword(NULL, serviceLen, service,
		accountLen, account, &size, &data, NULL);
	SecKeychainSetUserInteractionAllowed(true);
	if (status != errSecSuccess) return status;
	if (size == 0 || size > 4096) {
		SecKeychainItemFreeContent(NULL, data);
		return errSecInvalidData;
	}
	void *copy = malloc(size);
	if (!copy) {
		SecKeychainItemFreeContent(NULL, data);
		return errSecAllocate;
	}
	memcpy(copy, data, size);
	SecKeychainItemFreeContent(NULL, data);
	*out = copy;
	*outLen = size;
	if (adopt) adopt_generic(service, serviceLen, account, accountLen, copy, size);
	return errSecSuccess;
}
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

const keychainService = "com.aircat.desktop.mcp-upstream"

// macKeychain stores upstream API keys in the login keychain. That keychain
// grants silent access only to the binary that created each item. The sidecar
// is ad-hoc signed, so a new build is a different binary and every read asks
// for the login password. Reads are cached for the life of this process, and
// a password grant rewrites the item for the running binary.
type macKeychain struct {
	mu    sync.Mutex
	cache map[string]string
}

func platformKeychain() upstreamKeychain {
	return &macKeychain{cache: map[string]string{}}
}

func (k *macKeychain) add(account, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := writeKeychain(account, key); err != nil {
		return err
	}
	k.cache[account] = key
	return nil
}

func (k *macKeychain) get(account string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key, ok := k.cache[account]; ok {
		return key, nil
	}
	key, status := readKeychain(account, false, false)
	if status != C.errSecSuccess {
		if !keychainNeedsPrompt(status) {
			return "", keychainError(status)
		}
		key, status = readKeychain(account, true, true)
		if status != C.errSecSuccess {
			return "", keychainError(status)
		}
	}
	if !validAPIKey(key) {
		return "", errors.New("钥匙串中的 API Key 无效，请重新输入")
	}
	_ = deleteKeychain(account+".hold", false)
	k.cache[account] = key
	return key, nil
}

func (k *macKeychain) remove(account string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.cache, account)
	if err := deleteKeychain(account, true); err != nil {
		return err
	}
	_ = deleteKeychain(account+".hold", false)
	return nil
}

func keychainNeedsPrompt(status C.OSStatus) bool {
	return status == C.errSecAuthFailed || status == C.errSecInteractionNotAllowed
}

func writeKeychain(account, key string) error {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	secret := unsafe.Pointer(unsafe.StringData(key))
	status := C.write_generic(service, C.UInt32(len(keychainService)), name, C.UInt32(len(account)),
		secret, C.UInt32(len(key)))
	if status == C.errSecDuplicateItem {
		if err := deleteKeychain(account, true); err != nil {
			return err
		}
		status = C.write_generic(service, C.UInt32(len(keychainService)), name, C.UInt32(len(account)),
			secret, C.UInt32(len(key)))
	}
	return keychainError(status)
}

func readKeychain(account string, allowPrompt, adopt bool) (string, C.OSStatus) {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	var data unsafe.Pointer
	var size C.UInt32
	prompt, rewrite := C.int(0), C.int(0)
	if allowPrompt {
		prompt = 1
	}
	if adopt {
		rewrite = 1
	}
	status := C.read_generic(service, C.UInt32(len(keychainService)), name, C.UInt32(len(account)),
		prompt, rewrite, &data, &size)
	if data != nil {
		defer C.free(data)
	}
	if status != C.errSecSuccess {
		return "", status
	}
	return C.GoStringN((*C.char)(data), C.int(size)), status
}

func deleteKeychain(account string, allowPrompt bool) error {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	prompt := C.int(0)
	if allowPrompt {
		prompt = 1
	}
	return keychainError(C.delete_generic(service, C.UInt32(len(keychainService)),
		name, C.UInt32(len(account)), prompt))
}

func keychainError(status C.OSStatus) error {
	switch status {
	case C.errSecSuccess:
		return nil
	case C.errSecItemNotFound:
		return errors.New("钥匙串中找不到此上游的 API Key，请重新输入")
	case C.errSecInteractionNotAllowed, C.errSecAuthFailed, C.errSecUserCanceled, C.errSecNoDefaultKeychain:
		return errors.New("无法访问 macOS 钥匙串，请解锁登录钥匙串并允许 AirCat 访问")
	default:
		return errors.New("macOS 钥匙串操作失败")
	}
}
