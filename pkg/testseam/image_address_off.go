// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !s1seams

package testseam

// ImageAddress returns the address of an image connection unchanged.
func ImageAddress(_, address string) string { return address }
