// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build s1seams

package testseam

import (
	"net/url"
	"sync/atomic"
)

// ---- image provider address (#2310) ---------------------------------------

type imageAddress struct {
	fn func(provider, address string) string
}

var imageAddressHook atomic.Pointer[imageAddress]

// SetImageAddress registers fn at images.NewCaller. fn gets the provider id
// and the address in use ("" = the provider's own addresses) and returns the
// address whose scheme and host replace them; returning address unchanged
// keeps them. fn never gets a key or a token. Only this computer's own
// address is accepted (host 127.0.0.1 or ::1, scheme http or https): with any
// other answer ImageAddress panics, so that a test can never send to a real
// provider or to a third computer by mistake. restore puts back the previous
// registration; call it in t.Cleanup.
func SetImageAddress(fn func(provider, address string) string) (restore func()) {
	prev := imageAddressHook.Swap(&imageAddress{fn: fn})
	return func() { imageAddressHook.Store(prev) }
}

// ImageAddress returns the address an image connection of provider uses.
func ImageAddress(provider, address string) string {
	h := imageAddressHook.Load()
	if h == nil || h.fn == nil {
		return address
	}
	next := h.fn(provider, address)
	if next == address {
		return address
	}
	if !ownComputer(next) {
		panic("testseam: image address for " + provider + " is not this computer's own address (127.0.0.1 or ::1)")
	}
	return next
}

func ownComputer(address string) bool {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "::1"
}
