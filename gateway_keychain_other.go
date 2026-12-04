//go:build !darwin || !cgo

package main

func platformKeychain() upstreamKeychain { return nil }
