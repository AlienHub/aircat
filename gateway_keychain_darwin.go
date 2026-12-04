//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"unsafe"
)

const keychainService = "com.aircat.desktop.mcp-upstream"

type macKeychain struct{}

func platformKeychain() upstreamKeychain { return macKeychain{} }

func (macKeychain) add(account, key string) error {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	status := C.SecKeychainAddGenericPassword(0, C.UInt32(len(keychainService)), service,
		C.UInt32(len(account)), name, C.UInt32(len(key)), unsafe.Pointer(unsafe.StringData(key)), nil)
	return keychainError(status)
}

func (macKeychain) get(account string) (string, error) {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	var size C.UInt32
	var data unsafe.Pointer
	status := C.SecKeychainFindGenericPassword(0, C.UInt32(len(keychainService)), service,
		C.UInt32(len(account)), name, &size, &data, nil)
	if err := keychainError(status); err != nil {
		return "", err
	}
	defer C.SecKeychainItemFreeContent(nil, data)
	if size == 0 || size > 4096 {
		return "", errors.New("钥匙串中的 API Key 无效，请重新输入")
	}
	key := C.GoStringN((*C.char)(data), C.int(size))
	if !validAPIKey(key) {
		return "", errors.New("钥匙串中的 API Key 无效，请重新输入")
	}
	return key, nil
}

func (macKeychain) remove(account string) error {
	service := C.CString(keychainService)
	defer C.free(unsafe.Pointer(service))
	name := C.CString(account)
	defer C.free(unsafe.Pointer(name))
	var item C.SecKeychainItemRef
	status := C.SecKeychainFindGenericPassword(0, C.UInt32(len(keychainService)), service,
		C.UInt32(len(account)), name, nil, nil, &item)
	if status == C.errSecItemNotFound {
		return nil
	}
	if err := keychainError(status); err != nil {
		return err
	}
	defer C.CFRelease(C.CFTypeRef(item))
	return keychainError(C.SecKeychainItemDelete(item))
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
