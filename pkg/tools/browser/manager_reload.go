// manager_reload.go: Whether a running manager can stay when the configuration is loaded again.

package browser

import "github.com/elicify-ai/omnipus/pkg/security"

// addressRules names what a manager's address check was made from: the rules it
// shares with the rest of the program, and the one port of Omnipus itself that
// the browser may open.
type addressRules struct {
	shared      *security.SSRFChecker
	gatewayPort int
}

// SetAddressRules records what the manager's address check was made from. Every
// load of the configuration makes a new check, so the check itself doesn't show
// whether the rules are still the same.
func (m *BrowserManager) SetAddressRules(shared *security.SSRFChecker, gatewayPort int) {
	m.addressRules = addressRules{shared: shared, gatewayPort: gatewayPort}
}

// SameSetup reports whether next was made from the same settings as m, so that
// m can go on running, with its tabs and whoever drives it, in place of next.
func (m *BrowserManager) SameSetup(next *BrowserManager) bool {
	return m.key == next.key && m.pool == next.pool &&
		m.addressRules == next.addressRules && m.cfg.usedByManager() == next.cfg.usedByManager()
}

// usedByManager is c without the settings no manager reads. The pool applies the
// two intervals to running browsers itself (BrowserPool.ApplyRuntimeConfig), and
// a browser that is switched off has no manager at all. A setting that isn't
// named here counts, so a new one is never overlooked.
func (c BrowserConfig) usedByManager() BrowserConfig {
	c.Enabled, c.PersistSession = false, false
	c.IdleCloseTTL, c.CacheTrimInterval = 0, 0
	return c
}
