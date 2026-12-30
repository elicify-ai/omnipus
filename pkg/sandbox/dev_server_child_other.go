//go:build !linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import "errors"

// devServerChildHeld: a child's number is not held here after its end.
const devServerChildHeld = false

// awaitChildEnded can't see a child's end here without collecting it.
func awaitChildEnded(int) error { return errors.ErrUnsupported }
