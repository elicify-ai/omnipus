// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build s1seams

package agent

import "time"

// SetTurnWaitBudget is a test seam (s1seams build only; notifications
// landing-2 test pack, T-46): it sets the D14 per-turn wait budget for turns
// started after the call, in place of providers.MaxWaitBudgetPerTurn. The
// budget keeps its all-or-nothing rule (providers.WaitBudget.Reserve): a
// retry wait it cannot cover in full is skipped, never shortened, so a tiny
// budget makes failing turns end without sleeping through their real waits.
// d <= 0 restores the default.
func (al *AgentLoop) SetTurnWaitBudget(d time.Duration) {
	if al == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	al.turnWaitBudgetOverride.Store(int64(d))
}
