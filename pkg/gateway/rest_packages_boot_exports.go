// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// bootWipeExports removes every export and review run folder a previous run
// left under backups/.exports/ (epic #1094 large files DLJ-2, LJ-11): at
// start-up no export can be running, and each run removes its own folder
// when its response ends, so whatever is there was left by a crash or a
// failed removal. Never fatal: a failure is logged at error level and the
// next start tries again. It never touches .staging/ or .imports/.
func bootWipeExports(home string) {
	if err := omnpkg.WipeExports(home); err != nil {
		slog.Error("packages: start-up removal of export run folders failed; the next start tries again", "error", err)
	}
}
