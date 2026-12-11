//go:build darwin && cgo

package main

import "testing"

func TestMacKeychainReadsItsOwnItemWithoutPrompt(t *testing.T) {
	k := platformKeychain().(*macKeychain)
	account := "codetest-keychain"
	const secret = "codetest-secret"
	t.Cleanup(func() {
		_ = k.remove(account)
	})
	if err := k.add(account, secret); err != nil {
		t.Fatal(err)
	}
	got, err := k.get(account)
	if err != nil || got != secret {
		t.Fatalf("get = %q, %v", got, err)
	}
	k.mu.Lock()
	delete(k.cache, account)
	k.mu.Unlock()
	silent, status := readKeychain(account, false, false)
	if status != 0 || silent != secret {
		t.Fatalf("silent read = %q, status %d", silent, int32(status))
	}
}
