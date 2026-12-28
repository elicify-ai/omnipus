//go:build !linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import "errors"

// awaitChildEnded can't see a child's end here without collecting it.
const devServerChildHeld = false

func awaitChildEnded(int) error { return errors.ErrUnsupported }
