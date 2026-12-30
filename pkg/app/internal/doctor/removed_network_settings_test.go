// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestDoctor_OmitsLegacyShellProxyHint(t *testing.T) {
	cfg := config.DefaultConfig() // The legacy proxy is off by default.
	cfg.Tools.Exec.Enabled = true
	// A separate diagnostic must still run; don't accept an empty result from a broken doctor.
	cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Enabled: true}}

	foundDMWarning := false
	for _, w := range checkConfig(cfg) {
		if w.code == "WARN-DM-001" && strings.Contains(w.message, "Telegram channel accepts messages from anyone") {
			foundDMWarning = true
		}
		message := strings.ToLower(w.message)
		if w.code == "WARN-EXEC-001" || strings.Contains(message, "tools.exec.enable_proxy") ||
			strings.Contains(message, "http egress proxy") || strings.Contains(message, "exec proxy") {
			t.Errorf("doctor reported a hint about the removed shell proxy: %s: %s", w.code, w.message)
		}
	}
	if !foundDMWarning {
		t.Error("doctor did not report the independent Telegram allow_from warning")
	}
}
